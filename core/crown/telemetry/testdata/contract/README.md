A copy of the telemetry contract from FolkiDevv/crown-telemetry, `contract/` at a02663b (version 1.3.0), with the delta
of 1.4.0 written here first: `/v1/runner`, `RunnerRequest`, `RunnerBoard` and the `runner.*` fixtures
(FolkiDevv/CrownDesktop#240; the backend side is FolkiDevv/crown-telemetry#26). Do not edit them otherwise; copy
them again when the contract changes, and once crown-telemetry has 1.4.0, check this delta against it.

The batch this package builds is `../batch.desktop.json`, kept apart from the copy: `contract_test.go` checks it against
the copied schema and against what `Header`, `Emit` and `Record` produce.
