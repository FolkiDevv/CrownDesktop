// Package repair is the pure model of «Починка» (connection-repair, design.md D8): the checks and their keys, the
// plan with the order, the owners and the dependencies of the checks, and the Вердикт «Починки» over finished
// results. No network, no OS, no clock: the core's handlers, the report and the client's run are built on it.
//
// It ports S/repair/RepairStep.kt and S/repair/RepairVerdict.kt of FolkiDevv/Crown to the desktop. The keys are the
// vocabulary of the «Починка» API contract (crown.proto, issue #84): steps, statuses, skip reasons, findings, fixes
// and causes travel between the core and the client as these snake_case strings.
package repair
