package farmer

import (
	"testing"

	"streampoint.farmer/internal/channels"
	"streampoint.farmer/internal/drops"
	"streampoint.farmer/internal/twitch"
)

func TestActivityUsesActualTrackersAndIncludesTemporaryDrops(t *testing.T) {
	f := New(nil, "test")
	// Non-numeric test identity makes heartbeat workers exit before any HTTP request.
	f.spade = twitch.NewSpadeTracker("test-only", "", "", nil, nil)
	f.dropWatch = drops.NewWatcher(nil, "test-only", nil, nil)
	t.Cleanup(f.Stop)
	for _, entry := range []struct {
		id, login string
		temporary bool
	}{{"1", "points", false}, {"2", "drop", true}, {"3", "stale", false}} {
		ch := channels.NewState(entry.login, entry.login, entry.id)
		ch.SetWatching(true)
		ch.SetIsTemporary(entry.temporary)
		f.channels.Add(ch)
	}
	if !f.spade.StartWatching("1", "points", "broadcast", "game", "1") || !f.spade.StartWatching("2", "drop", "broadcast", "game", "1") {
		t.Fatal("test tracker did not start")
	}
	f.dropWatch.Start("2", "drop", "broadcast", "game", "1")
	activity := f.Activity()
	if len(activity.Streams) != 2 || activity.Earned != 0 {
		t.Fatal("active streams were omitted, duplicated, or inferred from a stale UI flag", activity)
	}
	modes := make(map[string]string)
	for _, stream := range activity.Streams {
		modes[stream.Login] = stream.Mode
	}
	if modes["points"] != "points" || modes["drop"] != "both" {
		t.Fatal("tracker modes were not distinguished", modes)
	}
	f.spade.StopWatching("2")
	modes = make(map[string]string)
	for _, stream := range f.Activity().Streams {
		modes[stream.Login] = stream.Mode
	}
	if modes["drop"] != "drops" {
		t.Fatal("temporary drop-only stream disappeared")
	}
	f.Stop()
	if len(f.Activity().Streams) != 0 {
		t.Fatal("stopped trackers still appear active")
	}
}

func TestActivityReportsSeparateChannelBalancesAndGains(t *testing.T) {
	f := New(nil, "test")
	defer f.Stop()
	unread := channels.NewState("unread", "Unread", "1")
	zero := channels.NewState("zero", "Zero", "2")
	earned := channels.NewState("earned", "Earned", "3")
	zero.SetBalance(0)
	earned.SetBalance(100)
	earned.AddPointsEarned(10, 110)
	for _, channel := range []*channels.State{unread, zero, earned} {
		f.channels.Add(channel)
	}
	rows := map[string]PointsChannel{}
	for _, row := range f.Activity().Channels {
		rows[row.Login] = row
	}
	if rows["unread"].Balance != nil || rows["unread"].VerifiedAt != nil {
		t.Fatal("unread balance reported as zero")
	}
	if rows["zero"].Balance == nil || *rows["zero"].Balance != 0 || rows["zero"].VerifiedAt == nil {
		t.Fatal("verified zero omitted")
	}
	if *rows["earned"].Balance != 110 || *rows["earned"].Gain != 10 || *rows["zero"].Gain != 0 {
		t.Fatal("channel metrics were combined")
	}
}
