//go:build !windows && (!linux || android || (!amd64 && !arm64)) && (!darwin || ios || (!amd64 && !arm64))

package shortcuts

// Supported checks backend availability without registering a key.
func Supported() bool { return false }

func openBackend() (backend, error) { return nil, ErrUnsupported }
