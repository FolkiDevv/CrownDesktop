//go:build !windows && (!linux || android || (!amd64 && !arm64)) && (!darwin || ios || (!amd64 && !arm64))

package shortcuts

func openBackend() (backend, error) { return nil, ErrUnsupported }
