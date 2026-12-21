package mobile

import "ThroneCore/crown/update"

// NextUpdateRoute shares the updater retry policy with the desktop core.
// Android owns permission checks, network binding and cancellation.
func NextUpdateRoute(previous, failure string, status int32, tunnelAvailable, directAllowed, cancelled bool) string {
	return update.NextRoute(previous, failure, status, tunnelAvailable, directAllowed, cancelled)
}
