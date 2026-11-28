package resources

import "testing"

func TestCountersWarmupReuseAndAggregation(t *testing.T) {
	now := map[int]reading{1: {ticks: 100, start: 1, rss: 1000}, 2: {ticks: 20, start: 2, rss: 500}}
	if s := calculate(nil, now, 0, 1000, 8); s.CPU != nil || *s.RSS != 1500 {
		t.Fatal(s)
	}
	next := map[int]reading{1: {ticks: 110, start: 1, rss: 1000}, 2: {ticks: 30, start: 2, rss: 500}}
	s := calculate(now, next, 1000, 1800, 8)
	if *s.CPU != 20 || *s.RSS != 1500 {
		t.Fatal(s)
	}
	next[2] = reading{ticks: 900, start: 3, rss: 200}
	s = calculate(now, next, 1000, 1800, 8)
	if *s.CPU != 10 || *s.RSS != 1200 {
		t.Fatal("PID reuse counted", s)
	}
}
