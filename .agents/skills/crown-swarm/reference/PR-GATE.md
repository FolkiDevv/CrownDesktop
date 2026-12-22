# PR gate: from push to merge

How a CrownDesktop PR into `dev` gets merged, and the traps of each step. `bash "$KIT/pr-status.sh" <N>` shows the
whole gate on one screen (`--verdict` adds the bot's last verdict).

## The gate

A PR into `dev` merges, squash, when all of these hold on its head commit:

1. **CI green** (`.github/workflows/ci.yml`): `gofmt`, `go vet`, `go test` of `core/` (also with
   `-tags with_clash_api ./crown/...`), the app built for Windows x64 and Linux x64, and "Release plan". The macOS app
   is skipped on PRs into `dev`; `.github/workflows/macos.yml` builds it on `dev` every night. A PR that changes only
   docs, agent skills or review settings (`script/ci_needs_build.sh`) skips the whole "Build" and is green without it.
2. **Changelog**: a user-visible change has a line under `#### Unreleased` in `CROWN_CHANGELOG.md`; otherwise the
   `no-changelog` label, then re-run the "Release plan" job.
3. **An approval** on that head from the approver the owner named, by default the Scored review workflow.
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

## Scored review

After CI the trusted workflow scores impact and confidence independently.
Read the current head's Scored review commit status, editable summary and
actual approval. A verified regression at impact 7+ and confidence 8+ or
a proven requirement failure blocks. Check unresolved serious risks once.
Give counterevidence for false positives and request a rerun on the same
head. No empty push, advisory-only edits or admin bypass.

Use the review skill's single ledger across local review and PR follow-ups.
Batch confirmed blockers once and recheck affected behavior once. Stop on
any remaining blocker, failed coverage or required owner decision. A new
head needs fresh CI and approval even after the edit budget is exhausted.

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
head, so check its result separately from the PR-triggered workflow. When it finishes, re-run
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
