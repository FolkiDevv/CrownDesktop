# PR gate: from push to merge

How a CrownDesktop PR into `dev` gets merged, and the traps of each step. `bash "$KIT/pr-status.sh" <N>` shows the
whole gate on one screen (`--verdict` adds the bot's last verdict).

## The gate

A PR into `dev` merges, squash, when all of these hold on its head commit:

1. **CI green** (`.github/workflows/ci.yml`): `gofmt`, `go vet`, `go test` of `core/` (also with
   `-tags with_clash_api ./crown/...`), the app built for Windows x64 and Linux x64, and "Release plan". On PRs into
   `dev` the macOS app is skipped.
2. **Changelog**: a user-visible change has a line under `#### Unreleased` in `CROWN_CHANGELOG.md`; otherwise the
   `no-changelog` label, then re-run the "Release plan" job.
3. **An approval** on that head from the approver the owner named, by default the PR-Agent bot.
4. **No open review threads.**
5. **Not `DIRTY`**: no conflict with `dev`.

Merge rights come from the owner's answers in the task. `--admin` is the coordinator's alone, and only if the owner
gave it.

## Waiting without sleeping

Wait on CI with a foreground loop or a Monitor `until` loop over
`gh pr checks <N> --json bucket --jq '[.[] | select(.bucket == "pending")] | length'`, ending at 0. `pr-wait` from
`babysit-pr` does not run on this Windows host, and a delegated thread has no `watch_pull_request`.

In every wait loop also read `gh pr view <N> --json mergeStateStatus`. `dev` moves fast, and a neighbour's merge
turns your PR `DIRTY`: the bot does not approve it and it cannot merge. On `DIRTY`, stop waiting: rebase onto fresh
`origin/dev`, build, push with `--force-with-lease`, wait again.

GitHub sometimes answers 500 on GraphQL or the merge: retry after a minute or two.

## PR-Agent

Workflow "PR review" (`.github/workflows/pr-review.yml`) runs after CI finishes on a PR head. It approves only when
CI is fully green, the diff is at most 3000 changed lines, no file is under its sensitive paths (`.github/**`,
`script/**`, `CMakeLists.txt`, `cmake/**`, `core-patches/**`, `go.mod`/`go.sum`, `crown.properties`, `3rdparty/**`,
`dist/**`, `docker/**`, `*migration*`, ...), and the model sees no risk.

- **Its refusal is not a review object.** It updates its "PR Reviewer Guide" comment and logs
  `Not auto-approving: computed verdict is …` in its run. Find the run in `gh run list --workflow pr-review.yml`
  (runs are listed under `dev`), or use `pr-status.sh <N> --verdict`. Approval shows as `reviewDecision=APPROVED`.
- **Verdict `needs_review` or `changes_required`**: answer every concrete finding (below) and push. After two rounds
  without approval, send the final status to the coordinator.
- **Big UI PRs get `needs_review` regardless.** When CI is green, the live check passed, our review passed, and every
  concrete finding is fixed or refuted with a code reference, stop the rounds and send the final status: merging it
  is the coordinator's call under the owner's answers.
- **A PR touching a sensitive path** is never approved by the bot: the coordinator merges it if the owner allowed.

## Answer every finding in its own thread

Every inline finding, the bot's included, gets a reply **in its own thread**, then the thread is resolved. One
summary comment on the PR is not an answer. Follow the `leaving-pr-comments` skill for the format:

- fixed: «Исправлено в <sha> — <что>»;
- declined: «Не исправляю: <причина со ссылкой на код или правило>».

```
# threads: id, resolved, first comment's databaseId
gh api graphql -F n=<N> -f query='query($n:Int!){repository(owner:"FolkiDevv",name:"CrownDesktop"){pullRequest(number:$n){reviewThreads(first:100){nodes{id isResolved path comments(first:1){nodes{databaseId author{login} body}}}}}}}'
# reply in the thread (body from a file)
gh api repos/FolkiDevv/CrownDesktop/pulls/<N>/comments/<databaseId>/replies -F body=@reply.md
# resolve
gh api graphql -f query='mutation($id:ID!){resolveReviewThread(input:{threadId:$id}){thread{isResolved}}}' -f id=<PRRT_...>
```

Collect all fixes of one round into one push: each push restarts CI and the bot.

## macOS

GitHub's macOS runners often stay unallocated: the job ends `cancelled` after about 15 minutes with no steps
("The job was not acquired by Runner"). Re-run it with `gh run rerun <run id> --failed`. A real macOS build error
blocks the merge; a runner that was never acquired after two re-runs does not, if the PR says so.

To prove a macOS build of a PR (macOS-only code), run `gh workflow run ci.yml --ref <branch>`. That run is on the PR
head, so PR-Agent sees "CI on reviewed head: pending" while it runs and does not approve. When it finishes, re-run
the "PR review" run of that head (`gh run rerun <id>`; find it by time under `dev`).

## Rebase

Rebase onto fresh `origin/dev` before the push, on `DIRTY`, and before the merge if `dev` moved since the last CI
run. Then build again: a rebase without a text conflict can still break the code that relies on `dev`.

**`crown_ru_RU.ts` conflicts.** A regex across `<message>` blocks puts translations on the wrong strings, and
`lupdate`'s "0 unfinished" does not catch it. Resolve like this:

1. Take `dev`'s file (`git checkout --ours res/translations/crown_ru_RU.ts` mid-rebase).
2. Run `crown_lupdate`.
3. Fill your new strings from your branch's own `.ts` (`git show <your commit>:res/translations/crown_ru_RU.ts`),
   message by message, matching context and source.
4. Audit: `node "$KIT/ts-audit.js" <your .ts before the rebase> <dev's .ts> res/translations/crown_ru_RU.ts`. Every
   string not in `dev` must carry your translation, every other string `dev`'s. Add `write` as a fourth argument to
   fix the mismatches, then `crown_lupdate` again.

## Releases

A release is a `dev → main` PR merged with a merge commit (`docs/agents/release.md`). The coordinator opens one only
when the owner asks, after every issue of the epic is closed, never after a single infrastructure PR. Merging it is
the owner's.
