//go:build !linux && !darwin

package machine

func diskUsage(string) (total, free uint64) { return 0, 0 }
