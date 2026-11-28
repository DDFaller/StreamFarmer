// Package resources samples only this app and its explicitly registered children.
package resources

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"
)

type Snapshot struct {
	CPU       *float64  `json:"cpu_percent"`
	RSS       *uint64   `json:"rss_bytes"`
	SampledAt time.Time `json:"sampled_at"`
	Partial   bool      `json:"partial"`
}
type reading struct{ ticks, start, rss uint64 }

var mu sync.Mutex
var children = map[int]bool{}
var cached Snapshot

func Register(pid int) func() {
	mu.Lock()
	children[pid] = true
	mu.Unlock()
	return func() { mu.Lock(); delete(children, pid); mu.Unlock() }
}
func Current() Snapshot {
	mu.Lock()
	defer mu.Unlock()
	s := cached
	if s.CPU != nil {
		x := *s.CPU
		s.CPU = &x
	}
	if s.RSS != nil {
		x := *s.RSS
		s.RSS = &x
	}
	return s
}
func Run(ctx context.Context) {
	var previous map[int]reading
	var totalBefore uint64
	sample := func() {
		mu.Lock()
		pids := []int{os.Getpid()}
		for pid := range children {
			pids = append(pids, pid)
		}
		mu.Unlock()
		values, total, cores, partial := read(pids)
		s := calculate(previous, values, totalBefore, total, cores)
		s.Partial = partial
		s.SampledAt = time.Now()
		mu.Lock()
		cached = s
		mu.Unlock()
		previous = values
		totalBefore = total
	}
	sample()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sample()
		}
	}
}
func calculate(before, now map[int]reading, oldTotal, total uint64, cores int) Snapshot {
	s := Snapshot{}
	if len(now) == 0 {
		return s
	}
	var rss, delta uint64
	for pid, row := range now {
		rss += row.rss
		if old, ok := before[pid]; ok && old.start == row.start && row.ticks >= old.ticks {
			delta += row.ticks - old.ticks
		}
	}
	s.RSS = &rss
	if before != nil && total > oldTotal && cores > 0 {
		cpu := float64(delta) / float64(total-oldTotal) * float64(cores) * 100
		s.CPU = &cpu
	}
	return s
}

func Label(s Snapshot) string {
	cpu, memory := "—", "—"
	if s.CPU != nil {
		cpu = fmt.Sprintf("%.1f%%", *s.CPU)
	}
	if s.RSS != nil {
		memory = fmt.Sprintf("%.1f MiB", float64(*s.RSS)/(1024*1024))
	}
	label := "CPU " + cpu + " · RAM " + memory
	if s.Partial {
		label += " · partial"
	}
	return label
}
