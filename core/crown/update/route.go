package update

// NextRoute selects one attempt for a release file. Callers must check the
// current network policy again after a failure, before supplying directAllowed.
// An empty result ends the transfer. Unknown failures fail closed.
func NextRoute(previous, failure string, status int32, tunnelAvailable, directAllowed, cancelled bool) string {
	if cancelled {
		return ""
	}
	switch previous {
	case "":
		if tunnelAvailable {
			return "tunnel"
		}
	case "tunnel":
		switch failure {
		case "network":
		case "http":
			switch status {
			case 408, 429, 500, 502, 503, 504:
			default:
				return ""
			}
		default:
			return ""
		}
	default:
		return ""
	}
	if directAllowed {
		return "direct"
	}
	return ""
}
