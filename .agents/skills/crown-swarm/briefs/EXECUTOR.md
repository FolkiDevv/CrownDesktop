# Executor brief

Read `COMMON.md` in this folder first. Then your issue in full (`gh issue view <N> --comments`), the part of epic #1
for its stage, its blockers and neighbours (they set the borders of your work: do not do another issue's part),
and the ADRs and `src/crown/README.md` sections it touches.

You work in your own worktree (the current folder). The task gives: the issue, its kind (`go`, `ui`, `system`), the
base, the shared numbers assigned to you, the owner's answers, the model for your commit trailer, and a time limit.
You take the issue from a branch to a merged PR, following the `full-send` skill within the owner's answers.

Keep `$RUN/issues/<N>/notes.md` current: branch, base, head, build path, live-check result, PR, decisions, what is
left. It is how the coordinator, or you after an outage, picks the work up.

## 1. Branch

```
git fetch origin
git checkout -b <type>/issue-<N>-<slug> <base from the task>      # usually origin/dev
```

Commit as the repository's usual author. The last line of each commit message is `Co-Authored-By:` with the model
the task names. Commit messages are in Russian, in the style of `git log --oneline origin/dev`.

## 2. Scope

Do what the issue's acceptance criteria name. If a criterion needs code outside this repository (the telemetry
backend, Crown for Android) or another issue's part, leave it, and say so in the PR under "Ограничения". If a
blocker is not merged yet, work over a local stub of its API as its issue describes it, and rebase when it lands.

Use the numbers the task assigned (proto fields, ADR number, settings keys). Never take "the next free one":
parallel branches collide on it.

## 3. Code rules

- Shared Go logic in `core/crown/` with unit tests that fail without the change. Changes to Throne's `core/` stay
  minimal. A sing-box change is a patch in `core-patches/`, described in its README.
- C++ in `src/crown/`. Pure decisions move into functions without Qt Widgets, so a `CROWN_TESTS` check can cover
  them when it is cheap. Widgets only from the GUI thread; check `QObject` ownership and lifetimes.
- A new touch point in Throne code: the smallest edit, listed in `src/crown/README.md`.
- New strings through `tr()` in `src/crown/`, then `crown_lupdate` and the Russian translation in
  `crown_ru_RU.ts`. New settings keys of Throne or `crown.json` get a snapshot label (`src/crown/README.md`,
  "Снимок настроек").
- A user-visible change adds a line under `#### Unreleased` in `CROWN_CHANGELOG.md`, in Russian, for the user. A
  change the user does not see takes the `no-changelog` label instead.

## 4. Build and tests

```
bash "$KIT/build-crown.sh" . all          # foreground; core, GUI, deploy. Logs: build-crown/logs/
```

Read `reference/BUILD.md` before the first build. Go, as CI runs it in `core/`: `gofmt -l crown` prints nothing,
`go vet ./... && go test ./...`, and the same two with `-tags with_clash_api ./crown/...`. C++ checks: `-DCROWN_TESTS=ON` and `ctest`, when your code has some.
Fix a red build or test yourself.

## 5. Live check

What proves the issue depends on its kind:

- `go`: the unit tests. A live run only when the issue's criteria describe app behaviour.
- `ui`: the built app in a test VM (`reference/TEST-VM.md`), never on the host (`COMMON.md` rules 5 and 6).
- `system`: the app in a test VM (`reference/TEST-VM.md`). Take the VM lock only for the run itself.

Run it through a subagent on Claude Opus 5.5, effort `medium` (Claude Code: `Agent` with `model: "opus"`,
`effort: "medium"`; on another provider: `delegate_task` with that model), with `LIVE-CHECK.md` from this folder as
its brief, and the `vm-testing` skill for the VM itself. Never start any subagent on Sonnet. Give it the exact steps,
what each step must show, the build path, the stand it needs (`reference/STANDS.md`), where to save evidence (`$CROWN_TMP/<N>/live/`), and a time limit. Its report goes to
`$RUN/issues/<N>/live-check.md`. A failure there is rework for you: find the cause, fix it, rebuild, and run the
failed steps again plus one control run of the main scenario.

If the VMs are not ready (`READY` missing) or stay busy for more than 30 minutes, finish build and unit tests, and
list the exact VM scenarios in the PR under "Не проверено вживую". Never fall back to running the app on the host.

The live check must be on the commit you merge. After it, a commit that changes the app's code, a refactor included,
gets a short control run in a VM on the new head before the merge. A rebase that `git range-diff` shows identical in
`src/`, `core/` and `res/` does not.

## 6. Review

After a green build and live check, run the review skills on your diff against the base: `neon-loop` and
`neon-security-loop`. If they cannot start because the Gemini quota is spent, use `opus-loop` and
`opus-security-loop` instead and say in the PR that the reviewer was Claude Opus. These reviewers are the only
delegation you may start besides the live check. Fix the real findings, decline the rest with a reason, and keep
the ledger in `$RUN/issues/<N>/review.md`. A review fix that changes behaviour gets its live-check step again.

A reviewer silent for over 15 minutes: read its thread (`t3_thread_read`). If its answer is there, use it and
`task_cancel` the task. If not, cancel it and start it again.

## 7. Pull request

Before the push: `git fetch origin`, rebase onto fresh `origin/dev`, build again. Then push your branch and open the
PR into `dev` with the `file-pr` skill:

- title and body in Russian, in the style of FolkiDevv/Crown's PRs (`gh pr view 144 --repo FolkiDevv/Crown`):
  «Проблема», «Что меняется», «Ограничения», «Проверка» (what the live check proved, with numbers; what was not
  verified), «Решения» when you decided forks alone, then `Closes #<N>`;
- no secrets, no local paths, no agent ids, no device details from a dev stack;
- the `no-changelog` label if the change is invisible to the user.

Then follow `reference/PR-GATE.md` to the merge: CI, the PR-Agent verdict, a thread answer for every finding,
`DIRTY` checks while you wait. Merge yourself only as the owner's answers allow. If a merge needs the coordinator
(`--admin`, sensitive paths, only the bot's general verdict left), end the turn with the final status line. Waiting
on CI or the bot is not a reason to end the turn (`COMMON.md` rule 3).

## 8. Rework and rebase

The coordinator sends findings, failed live checks or a rebase request into this thread. For a rebase: rebase onto
`origin/dev`, resolve conflicts (both sides for shared tables and lists; `.ts` files by `reference/PR-GATE.md`),
build again (no text conflict does not mean the code still fits), and run
`git range-diff <old base>..<old head> <new base>..<new head>`. If your code changed, repeat the affected live-check
steps. Push with `--force-with-lease`, your branch only.

## 9. Finish

After the merge: update `notes.md`, give the coordinator the path of your build tree (`$CROWN_BUILD_ROOT/<worktree
name>`) to remove, release any lock you still hold, and end with the status line from `COMMON.md`.
