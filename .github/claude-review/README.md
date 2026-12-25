# Automatic pull request reviews

`.github/workflows/claude-review.yml` starts a new Claude agent for each pull request.

| When | What happens |
|---|---|
| A pull request is opened, reopened, marked ready or pushed to | A new agent runs `/engineering:code-review`, posts one review with inline comments, and sets the `Claude review` status on that commit. A commit that already has a review is skipped. |
| A bot such as Dependabot opens or pushes to a pull request | `claude-review.yml` skips it, and `claude-review-bots.yml` then starts the same review from the default branch. |
| A pull request closes | A second agent looks at which comments were fixed, rejected or missed, and updates the learnings. Those from bots are left out, since version bumps rarely teach anything. |
| You run the workflow by hand with a pull request number | The pull request is reviewed again. |

The learnings are in `LEARNINGS.md` on the `review-learnings` branch, which has no code.
Every reviewer reads that file and the one in the sibling repository
(`SHARED_LEARNINGS_REPOS` in the workflow). You can edit it by hand.

## When to merge

Merge only when the `Claude review` status on the newest commit is green, which means LGTM.
It turns green when the review has no critical or major finding and every earlier one is
fixed, or answered with a reason that the reviewer checked. Minor findings do not hold it
back. A new push needs a new LGTM. After answering a finding without a push, run the
workflow by hand to get a new verdict.

GitHub does not enforce this unless `Claude review` is a required status check. Even then, a
branch in this repository that edits `.github/workflows/` could set the status itself, so
read the workflow changes of such a pull request yourself. This gap is open, not accepted.

Pull requests from forks
are not reviewed by themselves. After looking at one, you can start its review by hand.

## Setup

1. Run `claude setup-token` in a terminal, signed in to your Claude subscription.
2. Add the token as a repository secret named `CLAUDE_CODE_OAUTH_TOKEN`. Until then the
   workflow passes with a warning and reviews nothing.

Do not add the token as a Dependabot secret. Dependabot's pull requests can update the actions
used here, and its runs would then execute the new version with the token before anyone read it.

Reviews count toward that subscription's usage limits. The model is Sonnet unless you set a
repository variable named `CLAUDE_REVIEW_MODEL`.

This folder and the two workflows are the same in `Coach` and `coach-backend`, apart from
`SHARED_LEARNINGS_REPOS` and `learnings-seed.md`. Change both together.
