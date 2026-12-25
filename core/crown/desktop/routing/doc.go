// Package routing is the desktop client's service for the server choice, the managed auto-selectors, «Режим трафика»
// and the routing of «Умный» (FolkiDevv/CrownDesktop#305). It moves the decisions of the Qt client
// (src/crown/servers/ServerChoice, src/crown/managed, src/crown/modes, src/crown/routing, src/crown/autoselector at
// 4cf0cbad) to Go and keeps their semantics. It builds on the shared packages and never copies their algorithms:
//
//   - core/crown/subscription gives the servers with IDs that its Reconcile keeps across updates;
//   - core/crown/keywords and core/crown/checkconfig tell the servers for whitelists apart;
//   - core/crown/routing gives «Сервисы маршрутизации» and the rule sets that may be optional (ADR 0012);
//   - core/crown/selector, core/crown/auto and core/crown/selector/experience choose the server, watch the network
//     and learn: this package only hands them their inputs and keeps what they return.
//
// The package has no UI, no IPC and no database: the coordinator gives it a StateStore and the catalog, and sends the
// Snapshot to the UI. core/mobile does not import it.
package routing
