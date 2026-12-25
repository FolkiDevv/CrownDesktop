//go:build !darwin || ios || (!amd64 && !arm64)

package shortcuts

// RunMain runs the coordinator directly where no main-thread pump is needed.
func RunMain(run func()) { run() }
