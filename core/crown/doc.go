// Package crown holds the Crown logic that the desktop and Android clients share (ADR 0003, the "Go / client"
// boundary): the policies and decisions both platforms must make the same way, built into the one core that both
// ship (ADR 0002).
//
// It is meant for whitelist detection, the clash_mode overlay the core puts on a config at Start, auto-selector
// tuning, config.json with its probes and whitelist keywords, the list of routing services (services.json), the
// "Repair" verdict and report editor, and the telemetry client. The clients keep the UI, the OS integration and the
// generation of the base config.
//
// Code here is written for the desktop first, with tests, and Android moves to it module by module once it matches
// the Kotlin behavior. Throne code reaches it only through hook points, so upstream merges stay conflict-free.
//
// The tests of this package also check that core is built against sing-box with core-patches/ applied.
package crown
