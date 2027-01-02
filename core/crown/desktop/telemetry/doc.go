// Package telemetry is the desktop client of Crown's telemetry without Qt (FolkiDevv/CrownDesktop#307): what
// src/crown/telemetry (TelemetryClient, RemoteChanges, SnapshotLabels) does, over the Go packages of
// core/crown/telemetry. The contract, the checks of an Удалённое изменение (signature, scope, the closed list of
// actions), last_n and the history stay there; this package keeps them on disk and applies the changes.
//
// For each core process, Run: the stored state (RestoreState) → the device (SetDevice) → the saving of the state
// and the poll of Удалённые изменения. A state file that exists and cannot be read is neither restored nor written
// over; the state of a core that did not restore it is never written.
//
// A change is applied at most once: the core's claim goes to disk before anything is applied, then the ledger
// (LedgerFile) records each step before and after it. A change answered before gets the same answer again; a step
// found begun after a restart is not run again (unavailable). If the core explicitly asks for a missing bundle
// from a completed send_log, the client replaces just that bundle before replaying the answer.
//
// SnapshotSettings filters the Снимок настроек by the labels send/mask/skip of labels_table.go; a key without a
// label is never sent.
//
// Desktop only: core/mobile must not import it.
package telemetry
