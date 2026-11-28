package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"streampoint.farmer/internal/farmer"
	"streampoint.farmer/internal/profiles"
)

func fourProfileOverview() profiles.Overview {
	snapshot := profiles.Overview{TotalProfiles: 4, RunningProfiles: 4, ActiveStreams: 8}
	for i := 1; i <= 4; i++ {
		earned := i * 10
		snapshot.Profiles = append(snapshot.Profiles, profiles.OverviewProfile{
			Info:   profiles.Info{ID: fmt.Sprint(i), Login: fmt.Sprintf("user%d", i), Status: "running"},
			Earned: &earned, DataAvailable: true,
			Streams: []farmer.ActiveStream{{Login: "kennzy", Mode: "points"}, {Login: "rodil", Mode: "both"}},
		})
	}
	return snapshot
}
func TestOverviewShowsAllProfilesAndStreamsAcrossDetailTabs(t *testing.T) {
	m := profileUI(t, false)
	m.overview = fourProfileOverview()
	m.selected = "2"
	for _, tab := range []tabID{tabChannels, tabDrops, tabHelp} {
		m.current.activeTab = tab
		view := m.View()
		if !strings.Contains(view, "4/4 profiles running · 8 active streams") || !strings.Contains(view, "[user2]") {
			t.Fatal("overview or selection disappeared", view)
		}
		for i := 1; i <= 4; i++ {
			if !strings.Contains(view, fmt.Sprintf("user%d", i)) {
				t.Fatal("profile missing from overview")
			}
		}
		if strings.Count(view, "kennzy") != 4 || strings.Count(view, "rodil") != 4 {
			t.Fatal("streams from separate users were deduplicated")
		}
		if !strings.Contains(view, "Points + Drops") {
			t.Fatal("combined stream mode missing")
		}
	}
}
func TestOverviewNarrowTerminalAndIndependentScrolling(t *testing.T) {
	m := profileUI(t, false)
	m.overview = fourProfileOverview()
	m.selected = "1"
	m.width = 40
	m.height = 12
	initial := m.overviewView()
	if !strings.Contains(initial, "PgUp/PgDn") {
		t.Fatal("short terminal hides rows without a scroll hint", initial)
	}
	for _, line := range strings.Split(initial, "\n") {
		if lipgloss.Width(line) > m.width {
			t.Fatal("overview overflows terminal width", line)
		}
	}
	m.current.inputMode = inputNone
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	m = next.(ProfilesModel)
	if m.overviewScroll == 0 || m.selected != "1" {
		t.Fatal("overview scroll changed the selected user or did not move")
	}
	// Scroll all the way down and verify the last profile remains reachable.
	for range 20 {
		next, _ = m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
		m = next.(ProfilesModel)
	}
	m.moveOverviewSelection(3)
	if !strings.Contains(m.overviewView(), "user4") {
		t.Fatal("last profile is unreachable in short terminal")
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyPgUp})
	m = next.(ProfilesModel)
	if m.overviewScroll >= len(m.overviewRows()) {
		t.Fatal("overview scroll escaped its bounds")
	}
}
func TestOverviewDoesNotMislabelBusyProfileAsEmpty(t *testing.T) {
	m := profileUI(t, false)
	m.overview = fourProfileOverview()
	m.selected = "1"
	m.overview.Profiles[0].Updating = true
	m.overview.Profiles[0].DataAvailable = false
	m.overview.Profiles[0].Earned = nil
	m.overview.UpdatingProfiles = 1
	if !strings.Contains(m.View(), "updating") || !strings.Contains(m.View(), "known active streams") {
		t.Fatal("incomplete snapshot appears complete")
	}
}

func TestOverviewIsSeparateAndPointCellsAreNumeric(t *testing.T) {
	m := profileUI(t, true)
	m.overview = fourProfileOverview()
	gain, balance, at := int64(42), int64(0), time.Now().UnixMilli()
	m.overview.Profiles[0].Platform = "kick"
	m.overview.Profiles[0].Channels = []farmer.PointsChannel{{Login: "target", Gain: &gain, Balance: &balance, VerifiedAt: &at}}
	view := m.View()
	if !m.showOverview || !strings.Contains(view, "BALANCE") || !strings.Contains(view, "42") || !strings.Contains(view, "target") || strings.Contains(view, " obs") {
		t.Fatal("overview or numeric point cells missing", view)
	}
	m, command := sendProfileKey(m, "1")
	if command != nil {
		command()
	}
	if m.showOverview || strings.Contains(m.View(), "LAST VERIFIED") {
		t.Fatal("overview remained in account view")
	}
	m, _ = sendProfileKey(m, "0")
	if !m.showOverview {
		t.Fatal("Overview shortcut did not return")
	}
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(ProfilesModel)
	if m.showOverview {
		t.Fatal("Enter did not open selected account")
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = next.(ProfilesModel)
	if m.showOverview {
		t.Fatal("tab order skipped account views")
	}
}
