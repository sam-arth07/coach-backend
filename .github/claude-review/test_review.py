import io
import json
import os
import unittest
import urllib.error
from unittest import mock

import review

DIFF = """\
diff --git a/a.kt b/a.kt
--- a/a.kt
+++ b/a.kt
@@ -1,3 +1,4 @@
 one
-two
+TWO
+++ looks like a header
 three
@@ -20 +21 @@ fun x()
-old
+new
\\ No newline at end of file
diff --git a/gone.kt b/gone.kt
--- a/gone.kt
+++ /dev/null
@@ -1 +0,0 @@
-bye
"""


def finding(**changes):
    return {
        "path": "a.kt", "line": 2, "severity": "major", "category": "correctness",
        "title": "Breaks", "body": "Because.", **changes,
    }


def result(*findings):
    return {"summary": "Adds x.", "verdict": "needs_changes", "findings": list(findings)}


def http_error(code):
    return urllib.error.HTTPError("url", code, "refused", {}, io.BytesIO(b"{}"))


class ReviewTest(unittest.TestCase):
    def test_commentable_lines(self):
        self.assertEqual(review.commentable_lines(DIFF), {"a.kt": {1, 2, 3, 4, 21}})

    def test_findings_outside_the_diff_move_to_the_body(self):
        built = review.build_review(
            result(finding(), finding(path="pr-head/a.kt", line=21), finding(line=10, title="Far away")),
            review.commentable_lines(DIFF),
            "abc",
        )
        self.assertEqual([(c["path"], c["line"]) for c in built["comments"]], [("a.kt", 2), ("a.kt", 21)])
        self.assertIn("Far away", built["body"])
        self.assertIn("3 major", built["body"])
        self.assertTrue(built["body"].startswith(review.MARKER))

    def test_mentions_are_defused_only_outside_code(self):
        self.assertEqual(review.quiet("@Composable and `@Composable`"), "@\u200bComposable and `@Composable`")

    def test_strangers_are_ignored(self):
        def item(login, association):
            return {"user": {"login": login}, "author_association": association}

        self.assertTrue(review.is_trusted(item("sam", "OWNER")))
        self.assertTrue(review.is_trusted(item(review.BOT, "NONE")))
        self.assertFalse(review.is_trusted(item("stranger", "CONTRIBUTOR")))

    def test_rejected_positions_fall_back_to_one_comment(self):
        calls = []

        def api(method, path, body=None):
            calls.append(body)
            if len(calls) == 1:
                raise http_error(422)
            return {"html_url": "url"}

        with mock.patch.object(review, "api", api), mock.patch.object(
            review.Path, "read_text", lambda self: DIFF if self.name == "diff.patch" else '{"head": "abc"}'
        ), mock.patch.dict(
            os.environ, RESULT=json.dumps(result(finding())), GITHUB_REPOSITORY="o/r", PR_NUMBER="7"
        ):
            review.post_review()
        self.assertEqual(calls[1]["comments"], [])
        self.assertIn("Breaks", calls[1]["body"])


class LearningsTest(unittest.TestCase):
    TEXT = "# Review learnings\n\nIntro.\n\n- **L1** Keep.\n- **L2** Old\n  wrapped.\n- By hand.\n"

    def apply(self, text=TEXT, **change):
        return review.apply_learnings(text, {"add": [], "update": [], "remove": [], **change}, 9)

    def test_add_update_remove(self):
        self.assertEqual(
            self.apply(add=["New\nrule."], update=[{"id": "L1", "text": "Changed."}], remove=["L2"]),
            "# Review learnings\n\nIntro.\n\n- **L1** Changed.\n- **L3** By hand.\n- **L4** New rule. (PR #9)\n",
        )

    def test_no_change_is_stable(self):
        once = self.apply()
        self.assertEqual(self.apply(once), once)

    def test_same_learning_is_added_once(self):
        once = self.apply(add=["New."])
        self.assertEqual(self.apply(once, add=["New."]), once)

    def test_starts_from_an_empty_seed(self):
        self.assertEqual(self.apply("# T\n", add=["A."]), "# T\n\n- **L1** A. (PR #9)\n")

    def test_unknown_ids_are_ignored(self):
        self.assertEqual(self.apply(remove=["L99", "junk"]), self.apply())

    def test_two_pull_requests_closing_together_both_keep_their_learnings(self):
        store, puts = {"text": "# T\n\n- **L1** A.\n", "sha": "1"}, []

        def api(method, path, body=None):
            puts.append(body)
            if len(puts) == 1:
                store.update(text="# T\n\n- **L1** A.\n- **L2** Theirs.\n", sha="2")
                raise http_error(409)

        change = {"add": ["Ours."], "update": [], "remove": []}
        with mock.patch.object(review, "api", api), mock.patch.object(
            review, "read_learnings", lambda _: (store["text"], store["sha"])
        ), mock.patch.dict(os.environ, RESULT=json.dumps(change), GITHUB_REPOSITORY="o/r", PR_NUMBER="9"):
            review.save_learnings()
        saved = review.base64.b64decode(puts[-1]["content"]).decode()
        self.assertEqual(saved, "# T\n\n- **L1** A.\n- **L2** Theirs.\n- **L3** Ours. (PR #9)\n")


if __name__ == "__main__":
    unittest.main()
