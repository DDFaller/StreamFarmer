package ui

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"streampoint.farmer/internal/kick"
	"streampoint.farmer/internal/profiles"
	"path/filepath"
	"strings"
	"testing"
)

func TestTerminalKickPlatformAndMaskedLogin(t *testing.T) {
	root := t.TempDir()
	manager, err := profiles.New(filepath.Join(root, "twitch"), "test")
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	manager.Kick, err = kick.New(filepath.Join(root, "kick"), "missing")
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Kick.Close()
	model := NewProfilesModel(manager)
	next, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("P")})
	model = next.(ProfilesModel)
	if model.platform != "kick" || !strings.Contains(model.View(), "Kick") {
		t.Fatal(model.View())
	}
	next, _ = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("U")})
	model = next.(ProfilesModel)
	next, _ = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("private-session")})
	model = next.(ProfilesModel)
	if strings.Contains(model.View(), "private-session") || !strings.Contains(model.View(), "session_token") {
		t.Fatal("Kick credential display unsafe")
	}
}

func TestKickUsesOriginalLayoutAndFitsTerminal(t *testing.T) {
	root := t.TempDir()
	manager, err := profiles.New(filepath.Join(root, "twitch"), "test")
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	manager.Kick, err = kick.New(filepath.Join(root, "kick"), "missing")
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Kick.Close()
	settings := manager.Kick.Settings()
	settings.Channels = []string{"surskity", "daniels"}
	if err = manager.Kick.Update(settings); err != nil {
		t.Fatal(err)
	}
	model := NewProfilesModel(manager)
	model.platform = "kick"
	model.showOverview = false
	model.refresh(nil)
	view := model.View()
	for _, label := range []string{"streampoint.farmer", "Channels", "Streams", "surskity", "daniels", "Gain", "Event Log"} {
		if !strings.Contains(view, label) {
			t.Fatalf("missing %s in %s", label, view)
		}
	}
	if strings.Count(view, "streampoint.farmer") != 1 {
		t.Fatal("duplicate application header")
	}
	for _, size := range [][2]int{{120, 40}, {80, 24}, {40, 12}, {8, 6}} {
		model.width, model.height = size[0], size[1]
		model.refresh(nil)
		view = model.View()
		if len(strings.Split(view, "\n")) > size[1] {
			t.Fatal("terminal height overflow")
		}
		for _, line := range strings.Split(view, "\n") {
			if lipgloss.Width(line) > size[0] {
				t.Fatal("terminal width overflow")
			}
		}
	}
}

func TestKickTargetPromptKeepsIntervalSettings(t *testing.T) {
	root := t.TempDir()
	manager, err := profiles.New(filepath.Join(root, "twitch"), "test")
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	manager.Kick, err = kick.New(filepath.Join(root, "kick"), "missing")
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Kick.Close()
	settings := manager.Kick.Settings()
	settings.PointsInterval = 600
	settings.LookupInterval = 900
	settings.Channels = []string{"surskity"}
	manager.Kick.Update(settings)
	model := NewProfilesModel(manager)
	model.platform = "kick"
	model.showOverview = false
	model.refresh(nil)
	next, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	model = next.(ProfilesModel)
	next, _ = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("daniels")})
	model = next.(ProfilesModel)
	_, command := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if command == nil {
		t.Fatal("missing target edit")
	}
	result := command().(profileResult)
	if result.err != nil {
		t.Fatal(result.err)
	}
	saved := manager.Kick.Settings()
	if strings.Join(saved.Channels, ",") != "surskity,daniels" || saved.PointsInterval != 600 || saved.LookupInterval != 900 {
		t.Fatal("target edit changed unrelated settings", saved)
	}
}
