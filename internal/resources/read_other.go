//go:build !linux

package resources

func read([]int) (map[int]reading, uint64, int, bool) { return nil, 0, 0, true }
