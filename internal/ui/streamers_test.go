package ui

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"streampoint.farmer/internal/kick"
	"strings"
	"testing"
)

func TestTwitchPartnerSuggestionsFilterAndKeepCustomInput(t *testing.T) {
	m := NewModel(nil)
	next, _ := m.handleChannelsKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	m = next.(Model)
	next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("pato")})
	m = next.(Model)
	next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(Model)
	if m.channelCursor != 0 || !strings.Contains(m.renderInput(), "> patopapao") || strings.Contains(m.renderInput(), "patopapao2") {
		t.Fatal(m.renderInput())
	}
	next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("custom")})
	m = next.(Model)
	if m.channelCursor != -1 || m.inputValue != "patocustom" {
		t.Fatal("custom input replaced")
	}
}
func TestKickPartnerSelectionAddsOnlyAfterConfirmation(t *testing.T) {
	m := profileUI(t, false)
	var err error
	m.manager.Kick, err = kick.New(t.TempDir(), "unused-fixture")
	if err != nil {
		t.Fatal(err)
	}
	defer m.manager.Kick.Close()
	m.platform = "kick"
	m.showOverview = false
	m, _ = sendProfileKey(m, "a")
	m, _ = sendProfileKey(m, "pato")
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(ProfilesModel)
	if !strings.Contains(m.View(), "> patopapao2") {
		t.Fatal(m.View())
	}
	if len(m.manager.Kick.Settings().Channels) != 0 {
		t.Fatal("suggestions changed targets")
	}
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(ProfilesModel)
	if cmd == nil {
		t.Fatal("no confirmation command")
	}
	cmd()
	channels := m.manager.Kick.Settings().Channels
	if len(channels) != 1 || channels[0] != "patopapao2" {
		t.Fatal("wrong partner added", channels)
	}
}
func TestPartnerSuggestionsFitNarrowTerminal(t *testing.T) {
	for _, line := range strings.Split(channelSuggestions("kick", "", 12, 35), "\n") {
		if lipgloss.Width(line) > 35 {
			t.Fatal("suggestions overflow", line)
		}
	}
}
