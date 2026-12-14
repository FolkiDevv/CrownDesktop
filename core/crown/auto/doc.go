// Package auto is the network watcher of the traffic mode «Авто» (design.md D6, traffic-modes «Определение белых
// списков в сети»): it checks the physical network past the tunnel, keeps the Network verdict (Вердикт сети) and
// switches the whitelist rules of the running core through its clash mode, without a rebuild. It ports
// S/regime/NetworkRegimeWatcher.kt and the wanted, sync and applyTo of S/modes/AutoRegime.kt of FolkiDevv/Crown
// (ADR 0003), built from the modules before it: netwatch (the physical network), prober (one check), regime (the
// classifier, the gate, the hold, the recent networks, the retries and the hints), checkconfig (the probe addresses)
// and overlay (the clash modes).
//
// There is one Watcher per core process. A session runs from the moment the client goes to «Подключение», before the
// config is built (FolkiDevv/Crown#143), to the disconnect or a failed start; only a session checks. A check runs:
//   - at once when the session starts;
//   - when the physical network changes;
//   - when the client asks for one (the user chose «Авто», or a configuration for whitelists);
//   - every 15 minutes;
//   - on a hint of the running managed auto-selector, from its events (crownauto.Listen, regime.HintDecide);
//   - 5, 15, 30 and 60 s after a check without a verdict;
//   - 3 s after an inconclusive or partial result, for a second look.
//
// Checks run one at a time, a new one cancels the one in flight, and only the result of the latest check in its own
// network and in the mode it started in is taken (regime.Gate). They run in «Авто», and in any mode while a
// configuration for whitelists is in effect, for the hint outside the whitelist zone; only «Авто» routes by the
// result. After a network change the rules in force hold until the new network has held 2.5 s and has a result of its
// own, at most 10 s (regime.HoldArrival, FolkiDevv/Crown#141).
//
// The result in force (a regime.Record), the verdicts of the recent networks and the hold live in the memory of the
// core process: the core lives while the app runs.
//
// Decisions for the desktop:
//   - Every network counts as possibly mobile: the 15-minute check and the hints that need a mobile network
//     (regime.HintInput.Cellular is true) work in every network. The main case of whitelists on the desktop is a
//     phone sharing its mobile network over Wi-Fi or USB, which cannot be told from a home network. It costs a few
//     HEAD requests every 15 minutes. netwatch.Cellular goes to the journal and the state only.
//   - The screen is always on (regime.HintInput.ScreenOn).
//   - The desktop has no VALIDATED and CAPTIVE_PORTAL signals, so their checks (regime.RecheckTrigger) never start.
//     The retries after a check without a verdict stay.
//   - The client tells the notification outside the whitelist zone from the state (State.Warn); the comparison of the
//     running core with the choice (RunningCore, ReloadGuard of the Kotlin original) is the C++ client's.
//
// Lines of the journal start with "crown auto:".
package auto
