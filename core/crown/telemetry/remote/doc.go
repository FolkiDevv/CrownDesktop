// Package remote checks an Удалённое изменение (Remote change) the telemetry backend serves in /v1/sync and plans
// how the desktop client applies it (telemetry design D7, spec remote-changes; crown-telemetry contract/vectors). It
// ports RemoteSignature, RemoteBase64, RemoteChangeCheck, RemoteChangePlan and RemoteChangeStore of S/telemetry/ of
// FolkiDevv/Crown (ADR 0003). Pure logic: no network, no RPC, no files. The transport and the API are #100's, the
// applier in the client is #105's.
//
// The check runs in the contract's order, the first failure gives the reason of remote_change_result:
//  1. the Ed25519 signature over "crown-remote-change/v1\n" + the payload bytes (bad_signature), before anything is
//     parsed; the same bytes are parsed then, never re-serialized;
//  2. the strict parse (invalid_value);
//  3. the pair is one of the device's own pairs (identity_mismatch);
//  4. n above last_n of the HWID and an id not in the history (replay);
//  5. exp + 24 h not before the wall clock (expired);
//  6. the value rules: keys outside the closed lists (not_remote), then shapes and values (invalid_value).
//
// The check follows the contract as it is, the same as the phone and the backend: every vector passes. What the
// desktop cannot apply is decided after it, by PlanFor: «Только выбранные приложения» (traffic_mode apps) and the
// split tunnel (split_tunnel) are not carried over to the desktop (GLOSSARY, «Расхождения»), so these parts are
// skipped with not_remote and the rest of the change is applied (partially_skipped); a change with nothing else is
// rejected with not_remote.
//
// The state (last_n per HWID, the history with its leases, the rejections already reported) lives in memory in a
// Store; the core writes no files (PR #63): Save and Load give the bytes the GUI keeps.
package remote
