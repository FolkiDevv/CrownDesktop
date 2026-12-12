//go:build !unix

package update

// privileged is not checked where the installation step does not run (Windows has its installer).
func privileged() bool { return false }

func isReadOnlyFS(error) bool { return false }
