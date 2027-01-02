// Package selector is the model of Crown's own auto-select (ADR 0013, epic FolkiDevv/CrownDesktop#201): a pure state
// machine with no clock, no network and no sing-box. The outbound type crown-auto-selector (#205) drives it; its
// tests run it on the fake clock of package sim.
//
// # Parts
//
// A Machine holds three parts with separate duties:
//   - the health: one record per server (ServerState, latency, the UDP flag, the pause of the checks again), shared by
//     every policy over that server, so a server is checked once for all of them;
//   - the policies (PolicyConfig): one per auto-selector («Авто», «Авто · белые списки», a country), each with its tiers,
//     its preferred tier, its strategy and its selection (State);
//   - the connections: which server's connections close, and when (CloseConns). The driver keeps the connections of
//     each policy by server; the model only says what to close.
//
// # Driving it
//
// Build it with New, send it Tick at once, then pass every Event with its time to Handle and carry out the returned
// Actions in order: Probe (check a server and report ProbeDone within its timeout), Cancel (that check is not wanted),
// Select (send new connections of the policy through another server), CloseConns, Notify (an event for the «Авто»
// watcher and the client), CheckUDP (check a server's UDP and report UDPChecked), CheckDownload (load enough through a
// server whose traffic went silent, and report DownloadChecked), CheckSite (ask a site that went silent, and report
// SiteChecked), MoveUDP (open the UDP flows of a server whose UDP broke again through ForUDP). Send Tick again at Next.
// Handle is not safe for concurrent use: the driver serializes the events. Queries between events: Selected, Fallback
// (the server to retry a failed dial through), ForUDP, Snapshot.
//
// The inputs from the Crown core are explicit events: NetworkLost, NetworkBack and NetworkChanged from netwatch, Woke
// after a sleep, PreferTier from the «Авто» watcher. The model guesses nothing about the network: no connectivity
// check, no quorum of failures.
//
// # Rules
//
// The tables of ADR 0013 «Сервер» and «Автовыбор» are ServerState and State. What the model had to settle beyond them
// is written into the ADR: what counts as a result, the steady server, the take-back of the bad results the network
// loss is reported after, the wake, the waves.
//
// The numbers are Params: starting values, to be tuned by the measurements on the stand (#203, #206).
package selector
