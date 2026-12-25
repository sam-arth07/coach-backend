"""Everything around the reviewing agent that must be deterministic.

The agent only reads files and returns JSON. This script prepares what it reads and acts on
what it returns, so the agent itself never holds a tool that can post, push or run code.

Commands: review-context, post-review, start-bot-reviews, learn-context, save-learnings.
Tests: python3 -m unittest discover -s .github/claude-review
"""

import base64
import json
import os
import re
import subprocess
import sys
import urllib.error
import urllib.request
from pathlib import Path

HERE = Path(__file__).parent
CONTEXT = Path("review-context")
MARKER = "<!-- claude-review -->"
BOT = "github-actions[bot]"
TRUSTED = {"OWNER", "MEMBER", "COLLABORATOR"}
# Not in quoted lines: a person who quotes an agent is still a person.
AGENT_FOOTER = re.compile(r"^(?!\s*>).*Generated (?:by|with) \[Claude Code\]", re.M)
BRANCH = "review-learnings"
LEARNINGS = "LEARNINGS.md"
MAX_LEARNINGS = 80
SEVERITY = {"critical": "🔴 Critical", "major": "🟠 Major", "minor": "🟡 Minor"}
BLOCKING = ("critical", "major")
STATUS = "Claude review"


# --- GitHub -----------------------------------------------------------------------------


def api(method, path, body=None, raw=False):
    request = urllib.request.Request(
        f"{os.environ.get('GITHUB_API_URL', 'https://api.github.com')}/{path}",
        method=method,
        data=None if body is None else json.dumps(body).encode(),
        headers={
            "Authorization": f"Bearer {os.environ['GH_TOKEN']}",
            "Accept": "application/vnd.github.raw+json" if raw else "application/vnd.github+json",
            "Content-Type": "application/json",
        },
    )
    with urllib.request.urlopen(request, timeout=60) as response:
        data = response.read().decode()
    return data if raw else json.loads(data or "null")


def api_list(path):
    items, page = [], 1
    while True:
        batch = api("GET", f"{path}?per_page=100&page={page}")
        items += batch
        if len(batch) < 100:
            return items
        page += 1


def repo():
    return os.environ["GITHUB_REPOSITORY"]


def pull(suffix=""):
    return f"repos/{repo()}/pulls/{int(os.environ['PR_NUMBER'])}{suffix}"


def git(*args):
    return subprocess.run(
        ["git", "-C", "pr-head", *args], check=True, capture_output=True, text=True, errors="replace"
    ).stdout


def set_output(name, value):
    with open(os.environ["GITHUB_OUTPUT"], "a") as out:
        out.write(f"{name}={value}\n")


def write(name, content):
    CONTEXT.mkdir(exist_ok=True)
    if not isinstance(content, str):
        content = json.dumps(content, indent=2, ensure_ascii=False)
    (CONTEXT / name).write_text(content)


# --- Discussion -------------------------------------------------------------------------


def is_trusted(item):
    """This repository is public, so anyone can comment. Only people with access to it, and
    this reviewer, may influence a review or the learnings."""
    return item["user"]["login"] == BOT or item["author_association"] in TRUSTED


def written_by(item):
    """Agents also post under the owner's login, so their footer is what tells them apart."""
    login = item["user"]["login"]
    return {"author": login, "by_agent": login == BOT or bool(AGENT_FOOTER.search(item["body"]))}


def discussion():
    reviews = [r for r in api_list(pull("/reviews")) if is_trusted(r) and r["body"]]
    inline = [c for c in api_list(pull("/comments")) if is_trusted(c)]
    general = [
        c
        for c in api_list(f"repos/{repo()}/issues/{int(os.environ['PR_NUMBER'])}/comments")
        if is_trusted(c)
    ]
    return {
        "reviews": [
            {"id": r["id"], **written_by(r), "commit": r["commit_id"], "body": r["body"]}
            for r in reviews
        ],
        "inline_comments": [
            {
                "id": c["id"],
                "reply_to": c.get("in_reply_to_id"),
                **written_by(c),
                "path": c["path"],
                "line": c.get("original_line"),
                "body": c["body"],
                "thumbs_up": c["reactions"]["+1"],
                "thumbs_down": c["reactions"]["-1"],
            }
            for c in inline
        ],
        "general_comments": [{**written_by(c), "body": c["body"]} for c in general],
    }


def reviewed_commits(talk):
    return [r["commit"] for r in talk["reviews"] if r["author"] == BOT and MARKER in r["body"]]


def earlier_blockers(talk):
    """The reviewer's own critical and major findings, which must all be settled before an LGTM.
    Findings outside the diff have no comment of their own, so their whole review is listed."""

    def blocks(body):
        return any(f"**{SEVERITY[name]} ·" in body for name in BLOCKING)

    return [
        {"id": f"comment-{c['id']}", "path": c["path"], "line": c["line"], "body": c["body"]}
        for c in talk["inline_comments"]
        if c["author"] == BOT and not c["reply_to"] and blocks(c["body"])
    ] + [
        {"id": f"review-{r['id']}", "body": r["body"]}
        for r in talk["reviews"]
        if r["author"] == BOT and MARKER in r["body"] and blocks(r["body"])
    ]


def set_status(head, state, description, url=None):
    body = {"state": state, "context": STATUS, "description": description}
    api("POST", f"repos/{repo()}/statuses/{head}", body | ({"target_url": url} if url else {}))


# --- Learnings --------------------------------------------------------------------------


def read_learnings(repository):
    """Returns (text, sha). sha is None while the learnings branch does not exist yet."""
    try:
        found = api("GET", f"repos/{repository}/contents/{LEARNINGS}?ref={BRANCH}")
        return base64.b64decode(found["content"]).decode(), found["sha"]
    except urllib.error.HTTPError as error:
        if error.code != 404:
            raise
    try:
        return api("GET", f"repos/{repository}/contents/.github/claude-review/learnings-seed.md", raw=True), None
    except urllib.error.HTTPError as error:
        if error.code != 404:
            raise
    return "", None


def shared_learnings():
    parts = [f"# From {repo()}\n\n{read_learnings(repo())[0]}"]
    for other in os.environ.get("SHARED_LEARNINGS_REPOS", "").split():
        try:
            parts.append(f"# From {other}\n\n{read_learnings(other)[0]}")
        except urllib.error.URLError as error:
            print(f"::warning::Could not read learnings from {other}: {error}")
    return "\n\n".join(parts)


ENTRY = re.compile(r"^- (?:\*\*L(\d+)\*\* )?(.+)$")


def apply_learnings(text, change, pr_number):
    """Applies the agent's additions, edits and removals. Lines that people wrote by hand are
    kept, and get an id the first time they pass through here."""
    header, entries, next_id = [], [], 1
    for line in text.splitlines():
        match = ENTRY.match(line)
        if match:
            entries.append([int(match[1]) if match[1] else None, match[2]])
            next_id = max(next_id, int(match[1] or 0) + 1)
        elif entries and line.startswith("  "):
            entries[-1][1] += " " + line.strip()
        elif not entries:
            header.append(line)

    def one_line(value):
        return " ".join(value.split())

    def key(value):
        return int(value.lstrip("Ll")) if re.fullmatch(r"[Ll]?\d+", value) else None

    removed = {key(i) for i in change["remove"]} - {None}
    updated = {key(u["id"]): one_line(u["text"]) for u in change["update"] if one_line(u["text"])}
    kept = [[i, updated.get(i, body) if i else body] for i, body in entries if i is None or i not in removed]
    known = {body for _, body in kept}
    for new in map(one_line, change["add"]):
        if new and not any(body == new or body.startswith(f"{new} (PR #") for body in known):
            kept.append([None, f"{new} (PR #{pr_number})"])
            known.add(kept[-1][1])
    if len(kept) > MAX_LEARNINGS:
        print(f"::warning::Learnings are full ({MAX_LEARNINGS}), so the newest were dropped.")
        kept = kept[:MAX_LEARNINGS]
    for entry in kept:
        if entry[0] is None:
            entry[0], next_id = next_id, next_id + 1
    lines = "\n".join(header).rstrip() + "\n\n" + "\n".join(f"- **L{i}** {body}" for i, body in kept)
    return lines.strip() + "\n"


def create_branch(text, message):
    """Starts the branch with no history in common with the code, so it never looks mergeable."""
    base = f"repos/{repo()}/git"
    tree = api(
        "POST",
        f"{base}/trees",
        {"tree": [{"path": LEARNINGS, "mode": "100644", "type": "blob", "content": text}]},
    )
    commit = api("POST", f"{base}/commits", {"message": message, "tree": tree["sha"], "parents": []})
    api("POST", f"{base}/refs", {"ref": f"refs/heads/{BRANCH}", "sha": commit["sha"]})


def save_learnings():
    change, pr_number = json.loads(os.environ["RESULT"]), int(os.environ["PR_NUMBER"])
    message = f"Learnings from pull request {pr_number}"
    for attempt in range(5):
        # Read again on every attempt: another pull request may have closed meanwhile.
        text, sha = read_learnings(repo())
        updated = apply_learnings(text, change, pr_number)
        if updated == text:
            print("Nothing new to remember.")
            return
        try:
            if sha is None:
                create_branch(updated, message)
            else:
                api(
                    "PUT",
                    f"repos/{repo()}/contents/{LEARNINGS}",
                    {
                        "message": message,
                        "branch": BRANCH,
                        "sha": sha,
                        "content": base64.b64encode(updated.encode()).decode(),
                    },
                )
            return
        except urllib.error.HTTPError as error:
            if error.code not in (409, 422) or attempt == 4:
                raise


# --- Review -----------------------------------------------------------------------------


def commentable_lines(diff):
    """Maps each file to the new-side lines GitHub accepts an inline comment on."""
    lines, path, number, old_left, new_left = {}, None, 0, 0, 0
    for row in diff.splitlines():
        if old_left > 0 or new_left > 0:
            if row.startswith("-"):
                old_left -= 1
            elif row.startswith("\\"):
                pass
            else:
                if path:
                    lines[path].add(number)
                number += 1
                new_left -= 1
                old_left -= not row.startswith("+")
        elif row.startswith("+++ "):
            target = row[4:].rstrip("\t")
            path = target[2:] if target.startswith("b/") else None
            if path:
                lines.setdefault(path, set())
        elif hunk := re.match(r"@@ -\d+(?:,(\d+))? \+(\d+)(?:,(\d+))? @@", row):
            old_left, number = int(hunk[1] or 1), int(hunk[2])
            new_left = int(hunk[3] or 1)
    return lines


def quiet(text):
    """Stops things like @Composable outside backticks from notifying the GitHub user of that name."""
    parts = re.split(r"(```.*?```|`[^`\n]*`)", text, flags=re.S)
    return "".join(p if i % 2 else re.sub(r"@(?=\w)", "@\u200b", p) for i, p in enumerate(parts))


def still_open(result, blockers):
    """Earlier blockers that the agent did not clear. One it forgot to mention counts as open."""
    said = {e["id"]: e for e in result["earlier"]}
    notes = []
    for blocker in blockers:
        entry = said.get(blocker["id"], {"state": "open", "note": "The reviewer did not check this one again."})
        if entry["state"] == "open":
            place = f"`{blocker['path']}:{blocker['line']}`" if "path" in blocker else "An earlier review"
            notes.append(f"- {place}: {entry['note']}")
    return notes


def is_lgtm(result, open_notes):
    blocked = open_notes or any(f["severity"] in BLOCKING for f in result["findings"])
    return result["verdict"] == "looks_good" and not blocked


def build_review(result, lines, head, open_notes=()):
    inline, elsewhere = [], []
    for finding in result["findings"]:
        path = finding["path"].removeprefix("pr-head/")
        text = f"**{SEVERITY[finding['severity']]} · {finding['category']}: {finding['title']}**\n\n{finding['body']}"
        if finding["line"] in lines.get(path, ()):
            inline.append({"path": path, "line": finding["line"], "side": "RIGHT", "body": quiet(text)})
        else:
            elsewhere.append(f"`{path}:{finding['line']}`\n\n{text}")
    counts = [
        f"{n} {name}" for name in SEVERITY if (n := sum(f["severity"] == name for f in result["findings"]))
    ]
    body = [
        MARKER,
        f"## {'✅ LGTM' if is_lgtm(result, open_notes) else '⏳ Not yet'} for {head[:7]}",
        result["summary"],
        f"New findings: {', '.join(counts) or 'none'}.",
    ]
    if open_notes:
        body += ["### Still open from earlier reviews", "\n".join(open_notes)]
    if elsewhere:
        body += ["### Outside the changed lines", *elsewhere]
    body.append(
        "---\n_Generated by [Claude Code](https://claude.ai/code). Reply to a comment, or react 👍 or 👎, "
        "and the next reviews learn from it when this pull request closes._"
    )
    return {"commit_id": head, "event": "COMMENT", "body": quiet("\n\n".join(body)), "comments": inline}


def review_context():
    pr, talk = api("GET", pull()), discussion()
    head = git("rev-parse", "HEAD").strip()
    if head in reviewed_commits(talk) and os.environ.get("FORCE") != "true":
        print("This commit already has a review.")
        return
    base = f"origin/{pr['base']['ref']}" if pr["state"] == "open" else pr["base"]["sha"]
    write("diff.patch", git("diff", "--no-ext-diff", "--no-color", f"{base}...HEAD"))
    write("commits.txt", git("log", "--format=%h %s%n%b", f"{base}..HEAD"))
    write("pull-request.json", {"title": pr["title"], "body": pr["body"], "draft": pr["draft"], "head": head})
    write("discussion.json", talk)
    write("earlier-blockers.json", earlier_blockers(talk))
    write("learnings.md", shared_learnings())
    set_status(head, "pending", "Reviewing")
    set_output("head", head)
    set_output("run", "true")


def post_review():
    result = json.loads(os.environ["RESULT"])
    head = json.loads((CONTEXT / "pull-request.json").read_text())["head"]
    open_notes = still_open(result, json.loads((CONTEXT / "earlier-blockers.json").read_text()))
    review = build_review(result, commentable_lines((CONTEXT / "diff.patch").read_text()), head, open_notes)
    try:
        posted = api("POST", pull("/reviews"), review)
    except urllib.error.HTTPError as error:
        if error.code != 422:
            raise
        # One rejected position rejects the whole review, so keep the findings as one comment.
        print(f"::warning::GitHub refused the inline comments: {error.read().decode()}")
        posted = api("POST", pull("/reviews"), build_review(result, {}, head, open_notes))
    if is_lgtm(result, open_notes):
        set_status(head, "success", "LGTM", posted["html_url"])
    else:
        set_status(head, "failure", "Not yet: see the review", posted["html_url"])
    print(posted["html_url"])


def start_bot_reviews():
    for pr in api_list(f"repos/{repo()}/pulls"):
        ours = pr["head"]["repo"] and pr["head"]["repo"]["full_name"] == repo()
        if pr["user"]["type"] != "Bot" or not ours:
            continue
        found = api("GET", f"repos/{repo()}/commits/{pr['head']['sha']}/status?per_page=100")["statuses"]
        if any(status["context"] == STATUS for status in found):
            continue
        print(f"Starting a review of pull request {pr['number']}")
        api(
            "POST",
            f"repos/{repo()}/actions/workflows/claude-review.yml/dispatches",
            {"ref": pr["base"]["repo"]["default_branch"], "inputs": {"pr": str(pr["number"])}},
        )


def learn_context():
    pr, talk = api("GET", pull()), discussion()
    if not talk["inline_comments"] and not talk["reviews"]:
        print("Nobody reviewed this pull request, so there is nothing to learn.")
        return
    files = [f["filename"] for f in api_list(pull("/files"))]
    changes = "The reviewer did not review this pull request."
    if commits := reviewed_commits(talk):
        try:
            changes = git("diff", "--no-ext-diff", "--no-color", commits[0], "HEAD", "--", *files)
        except subprocess.CalledProcessError:
            changes = "Unknown: the reviewed commit was replaced by a force push."
    write("changes-after-review.patch", changes or "Nothing changed after the review.")
    write("pull-request.json", {"title": pr["title"], "body": pr["body"], "merged": pr["merged"]})
    write("discussion.json", talk)
    write("learnings.md", shared_learnings())
    set_output("run", "true")


if __name__ == "__main__":
    {
        "review-context": review_context,
        "post-review": post_review,
        "start-bot-reviews": start_bot_reviews,
        "learn-context": learn_context,
        "save-learnings": save_learnings,
    }[sys.argv[1]]()
