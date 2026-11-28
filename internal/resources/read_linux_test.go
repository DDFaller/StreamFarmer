//go:build linux

package resources

import (
	"os"
	"strings"
	"testing"
)

func TestProcStatHandlesParenthesesAndMalformedInput(t *testing.T) {
	fields := strings.Fields("R 0 0 0 0 0 0 0 0 0 0 12 8 0 0 0 0 0 0 99 0 3")
	row, ok := parseStat("1 (worker (test)) " + strings.Join(fields, " "))
	if !ok || row.ticks != 20 || row.start != 99 || row.rss != 3*uint64(os.Getpagesize()) {
		t.Fatal(row, ok)
	}
	for _, input := range []string{"", "1 (truncated) R", "1 (bad) " + strings.Repeat("invalid ", 22)} {
		if _, ok := parseStat(input); ok {
			t.Fatal("invalid /proc accepted")
		}
	}
}
