# Review learnings

What past pull requests taught the reviewer. Every review reads this list, and it is
updated when a pull request closes. You can edit, add or delete lines by hand.

- **L1** API writes (PUT handlers and upsert queries): when a change starts overwriting a column the endpoint used to leave alone, such as one that controls whether a coach is listed, an omitted JSON key must keep the stored value and only an explicit `null` or `""` clears it, so that a client unaware of the field cannot erase it. Fields that were already full-replace are meant to stay that way. (PR #1)
- **L2** Request validation: treat a blank optional value, including an enum such as `deliveryMode`, like `null` before validating it, because the app sends unset fields as `null` or `""` (`encodeDefaults = true`) and a 422 on one of them rejects the whole save. (PR #1)
- **L3** CI workflows (`.github/workflows/`): do not let a bot pull request's own `pull_request` run use secrets or a write token (for example by adding a Dependabot secret or dropping a bot exclusion), because Dependabot can bump the actions the run executes before anyone has read them. Start privileged work on such pull requests from the default branch and only read their code, never run it; a `pull_request_target` job is fine for starting it if, like `claude-review-bots.yml`, it checks nothing out, holds no secret and only dispatches the workflow on the default branch.
