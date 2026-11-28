//go:build linux

package resources

import (
	"os"
	"strconv"
	"strings"
)

func read(pids []int) (map[int]reading, uint64, int, bool) {
	result := map[int]reading{}
	partial := false
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return result, 0, 0, true
	}
	lines := strings.Split(string(data), "\n")
	fields := strings.Fields(lines[0])
	var total uint64
	for i := 1; i < len(fields) && i <= 8; i++ {
		n, e := strconv.ParseUint(fields[i], 10, 64)
		if e != nil {
			return result, 0, 0, true
		}
		total += n
	}
	cores := 0
	for _, line := range lines {
		if len(line) > 3 && strings.HasPrefix(line, "cpu") && line[3] >= '0' && line[3] <= '9' {
			cores++
		}
	}
	for _, pid := range pids {
		data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			partial = true
			continue
		}
		row, ok := parseStat(string(data))
		if !ok {
			partial = true
			continue
		}
		result[pid] = row
	}
	return result, total, cores, partial
}
func parseStat(data string) (reading, bool) {
	end := strings.LastIndex(data, ")")
	if end < 0 {
		return reading{}, false
	}
	f := strings.Fields(data[end+1:])
	if len(f) < 22 {
		return reading{}, false
	}
	values := make([]uint64, 4)
	for i, index := range []int{11, 12, 19, 21} {
		n, err := strconv.ParseUint(f[index], 10, 64)
		if err != nil {
			return reading{}, false
		}
		values[i] = n
	}
	return reading{ticks: values[0] + values[1], start: values[2], rss: values[3] * uint64(os.Getpagesize())}, true
}
