package regime

// NoInternetTrustMs is how long a «no internet» finding rules rebuilds of an exhausted auto-selector out: the
// longest rebuild pause, so one episode at most. Ports ExhaustedPool.NO_INTERNET_TRUST_MS of
// S/autoselector/ExhaustedPool.kt.
const NoInternetTrustMs int64 = 10 * 60_000

// NetworkUnusable reports whether the watcher's finding for the physical network now (nil = none) rules a rebuild of
// an exhausted auto-selector out: no internet there, so no server can answer. Whitelists or a normal network do not,
// nor no finding. The finding comes from probes the network itself answers, and nothing re-checks a Wi-Fi network
// once the retries end, so it only counts for NoInternetTrustMs after its check (ageMs). Ports
// ExhaustedPool.networkUnusable (FolkiDevv/Crown#138, п. 4).
func NetworkUnusable(finding *Regime, ageMs int64) bool {
	return finding != nil && *finding == NoInternet && ageMs >= 0 && ageMs < NoInternetTrustMs
}
