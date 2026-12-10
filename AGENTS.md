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
