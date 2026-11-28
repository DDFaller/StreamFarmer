package ui

import (
	"github.com/charmbracelet/lipgloss"
	"streampoint.farmer/internal/rewards"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRewardPolicyEditingRequiresExplicitLimits(t *testing.T) {
	m := profileUI(t, true)
	store, err := rewards.Open(filepath.Join(t.TempDir(), "state.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	m.manager.Rewards = store
	m.selected = "1"
	m.showRewards = true
	if !strings.Contains(m.rewardsView(), "disabled") {
		t.Fatal("automation enabled by default")
	}
	m.rewardKey(" ")
	status, _ := store.Snapshot("twitch", "1")
	if status.Policy.Enabled {
		t.Fatal("enabled without limits")
	}
	m.rewardKey("t")
	for key, value := range map[string]string{"b": "200", "d": "600", "r": "100"} {
		m.rewardEdit = key
		m.saveRewardInput(value)
	}
	m.rewardEdit = "b"
	m.saveRewardInput("-1")
	status, _ = store.Snapshot("twitch", "1")
	if *status.Policy.MaxCost != 200 {
		t.Fatal("invalid limit saved")
	}
	m.rewardKey(" ")
	status, _ = store.Snapshot("twitch", "1")
	if !status.Policy.Enabled || status.Policy.Type != "xp" {
		t.Fatal("valid policy not enabled")
	}
	other, _ := store.Snapshot("kick", "1")
	if other.Policy.Enabled {
		t.Fatal("platform policies mixed")
	}
}

func TestRewardsBoxesWrapAndScrollInNarrowTerminal(t *testing.T) {
	m := profileUI(t, true)
	store, err := rewards.Open(filepath.Join(t.TempDir(), "state.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	m.manager.Rewards = store
	m.selected = "1"
	m.showRewards = true
	m.width = 40
	m.height = 200
	q := rewards.Quote{Channel: "streamer", ChannelID: "99", Balance: 1000, VerifiedAt: time.Now().Add(-time.Hour).UnixMilli(), Rewards: []rewards.Reward{{Title: strings.Repeat("LongRewardTitle", 5), Cost: 200, Minutes: 60, Available: true}}}
	if err := store.Catalogue("twitch", "1", q); err != nil {
		t.Fatal(err)
	}
	view := m.rewardsView()
	for _, title := range []string{"Reward policy", "Available boosts", "Redemption history", "stale", "Unverified (cached)"} {
		if !strings.Contains(view, title) {
			t.Fatal("section or stale state missing", title, view)
		}
	}
	if strings.Count(view, "╭") != 3 {
		t.Fatal("three boxes missing", view)
	}
	for _, line := range strings.Split(view, "\n") {
		if lipgloss.Width(line) > m.width {
			t.Fatal("narrow rewards overflow", line)
		}
	}
	m.height = 18
	m.rewardScroll = 10000
	if view = m.rewardsView(); !strings.Contains(view, "No redemptions yet.") {
		t.Fatal("cannot scroll to history", view)
	}
}
