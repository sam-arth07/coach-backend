# Automatic pull request reviews

`.github/workflows/claude-review.yml` starts a new Claude agent for each pull request.

| When | What happens |
|---|---|
| A pull request is opened, reopened or marked ready | The agent runs `/engineering:code-review` and posts one review with inline comments. A commit that already has a review is skipped. |
| A pull request closes | A second agent looks at which comments were fixed, rejected or missed, and updates the learnings. |
| You run the workflow by hand with a pull request number | The pull request is reviewed again. |

The learnings are in `LEARNINGS.md` on the `review-learnings` branch, which has no code.
Every reviewer reads that file and the one in the sibling repository
(`SHARED_LEARNINGS_REPOS` in the workflow). You can edit it by hand.

Reviews are comments only. They never approve or block a merge. Pull requests from forks
and bots are not reviewed: GitHub does not give those runs the secret.

## Setup

1. Run `claude setup-token` in a terminal, signed in to your Claude subscription.
2. Add the token as a repository secret named `CLAUDE_CODE_OAUTH_TOKEN`. Until then the
   workflow passes with a warning and reviews nothing.

Reviews count toward that subscription's usage limits. The model is Sonnet unless you set a
repository variable named `CLAUDE_REVIEW_MODEL`.

This folder and the workflow are the same in `Coach` and `coach-backend`, apart from
`SHARED_LEARNINGS_REPOS` and `learnings-seed.md`. Change both together.
