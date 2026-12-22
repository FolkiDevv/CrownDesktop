# CrownDesktop

## Agent skills

### Issue tracker

Issues live in GitHub Issues for FolkiDevv/CrownDesktop, managed with the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

Default vocabulary: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: one `GLOSSARY.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.

### Upstream sync

Throne (`throneproj/Throne`, branch `dev`) is merged into `dev` with a merge commit via a `chore/upstream-sync-<date>` PR, never rebased or squashed. See `docs/agents/upstream-sync.md`.

### CI and changelog

`.github/workflows/ci.yml` checks every PR: Go vet and tests of `core/`, the app built on Windows and Linux (on macOS too for a PR into `main`), and the release plan. A PR into `dev` with only docs, agent skills or review settings skips the build (`script/ci_needs_build.sh`). `.github/workflows/macos.yml` builds the macOS app on `dev` every night. A PR into `dev` that changes the app (`src/`, `core/`, `core-patches/`, `res/`, build and deploy scripts) adds a line for the user under `#### Unreleased` in `CROWN_CHANGELOG.md`, in Russian; a change the user does not see takes the `no-changelog` label. The version and channel of the next release live in `crown.properties`.

### Releases

A release is a `dev → main` PR merged with a merge commit; `.github/workflows/release.yml` then publishes it. Asset names are a contract for the updater. See `docs/agents/release.md`.

### Local build, live checks, merge gate

Before a local build, a live check of the app, or merging a PR, read the matching file in `.agents/skills/crown-swarm/reference/`: `BUILD.md` (toolchain, `build-crown.sh`), `TEST-VM.md` (the app never runs on the host: every live check, UI included, runs in a test VM), `STANDS.md` (local test servers and subscriptions), `PR-GATE.md` (CI, Scored review, review threads, rebase). The `vm-testing` skill runs a VM session: lock, reset, deploy, evidence, release. The `crown-swarm` skill runs several issues with a swarm of agents.

### Skills

The skills live in `.agents/skills/<name>/` for every agent. `.claude/skills/<name>/SKILL.md` only points Claude Code there: edit the skill in `.agents/skills/`, and keep the stub's `name` and `description` equal to it.
