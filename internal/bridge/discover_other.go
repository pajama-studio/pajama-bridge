//go:build !darwin && !windows

package bridge

func localApplications(string) []string { return nil }
func appRunning(string) (bool, error)   { return false, code("unsupported_platform") }
