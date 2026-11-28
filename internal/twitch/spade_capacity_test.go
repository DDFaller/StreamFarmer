package twitch

import (
	"fmt"
	"testing"
)

func TestTwoWatchSlots(t *testing.T) {
	tracker := NewSpadeTracker("test-only", "", "", nil, nil)
	defer tracker.Stop()
	if tracker.ActiveSlots() != 2 {
		t.Fatal("expected two initial slots")
	}
	for id := 1; id <= 2; id++ {
		if !tracker.StartWatching(fmt.Sprint(id), "fixture", "broadcast", "game", "1") {
			t.Fatal("second watch slot rejected")
		}
	}
	if tracker.StartWatching("3", "third", "broadcast", "game", "1") {
		t.Fatal("third watch slot accepted")
	}
	tracker.StopWatching("2")
	if !tracker.StartWatching("3", "third", "broadcast", "game", "1") {
		t.Fatal("released slot unavailable")
	}
}
