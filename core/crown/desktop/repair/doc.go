// Package repair is the client side of «Починка» on the desktop, in Go: what src/crown/repair does with Qt today,
// without Qt and without the UI. It reuses the plan, the verdict and the report of the shared core
// (ThroneCore/crown/repair, its report, ThroneCore/crown/redact) and adds what the client owns:
//
//   - the rollback journal (journal.go, journalfile.go, recover.go): a change is written to repair-journal.json
//     before it is applied, in the very format the Qt client writes, and leaves it once kept or put back; the next
//     start puts back what an interrupted run left, before the first connection, compare and set — a value the user
//     changed since is never written over;
//   - the client's checks of the OS (checks.go: decisions, platform_*.go: the probes) by the connection method;
//   - the run (service.go): one run at a time, local or remote, cancellation, a VPN that is off, and typed output
//     with every free text cleaned.
//
// Nothing here touches the UI: the Rust UI shows Progress events and Outcome and passes the user's actions on.
package repair
