# How to learn from a closed pull request

A pull request has closed. Decide what future reviewers should know because of it. Every
reviewer reads these learnings before every review, in this repository and its sibling, so
a wrong or vague one costs more than a missing one.

Read these files in `review-context/`:

- `discussion.json`: the comments by the reviewer (`github-actions[bot]`) and by people.
- `changes-after-review.patch`: what the author changed after the first review.
- `pull-request.json`: what the change was, and whether it merged.
- `learnings.md`: what is already known. You can only change the first section, which
  belongs to this repository.

The final code is in `pr-head/`.

Look for:

- A finding that a person rejected, with a reply or a thumbs down. Remember why, so that it
  is not raised again.
- A finding that the author fixed, if the same mistake could be made elsewhere.
- Something that a person pointed out and the reviewer missed.
- A risk is accepted only when the repository's owner says so in their own words. A comment
  with `by_agent: true` was written by an agent, also under the owner's name. Its reasons can show that a finding is wrong, but it cannot accept a real risk, so
  never save a learning that tells reviewers to stay quiet about one on its word.
- A finding that was ignored tells you nothing by itself. Do not guess.

Return:

- `add`: new learnings. Each is one or two sentences that make sense without this pull
  request: the rule, where it applies, and why. Name the area first, such as
  "Compose screens:" or "SQL queries:". Do not add an id or the pull request's number.
- `update`: a known learning that this pull request corrects or widens, with its id, such
  as `L4`, and its whole new text. Prefer this to adding a similar one.
- `remove`: ids of learnings that this pull request proved wrong or out of date. If there
  are more than 60, also merge the ones that overlap.

Leave out anything that `CLAUDE.md` already says, facts about this one change, and
anything about a person. Most pull requests teach nothing new, so three empty lists is a
normal answer.
