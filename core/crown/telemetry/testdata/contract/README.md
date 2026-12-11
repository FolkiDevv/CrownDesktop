A copy of the telemetry contract from FolkiDevv/crown-telemetry, `contract/` at 4d5c928 (version 1.2.0):
`openapi.yaml` and `fixtures/` as they are there. Do not edit them; copy them again when the contract changes.

`fixtures/http/events.request.desktop.json` is the only file added here: a desktop batch under the delta 1.3.0 of
CrownDesktop#96 (`platform`, `os_version`, no `sdk`, `manufacturer` or `boot` in the header, `process: core`). Until
crown-telemetry publishes 1.3.0, `contract_test.go` applies the delta to the copied schema itself.
