package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"streampoint.farmer/internal/profiles"
)

func profileUI(t *testing.T, users bool) ProfilesModel {
	t.Helper()
	dir := t.TempDir()
	if users {
		for _, user := range []struct{ id, login string }{{"1", "alice"}, {"2", "bob"}} {
			path := filepath.Join(dir, user.id)
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(path, "config.json"), []byte(`{"auth_token":"","account_login":"`+user.login+`"}`), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	manager, err := profiles.New(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	return NewProfilesModel(manager)
}
func sendProfileKey(m ProfilesModel, key string) (ProfilesModel, tea.Cmd) {
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
	return next.(ProfilesModel), cmd
}
func TestTerminalAddUserMasksAndClearsCredentials(t *testing.T) {
	m := profileUI(t, false)
	if !strings.Contains(m.View(), "U Add user") {
		t.Fatal("Add user action is not discoverable")
	}
	m, _ = sendProfileKey(m, "U")
	if !m.login || !strings.Contains(m.View(), "oauth2/authorize") {
		t.Fatal("Add user did not display Twitch authorization")
	}
	const pasted = "https://www.twitch.tv/#access_token=privatecredential1234567890"
	m, _ = sendProfileKey(m, pasted)
	if strings.Contains(m.View(), "privatecredential") || !strings.Contains(m.View(), "hidden") {
		t.Fatal("terminal echoed the login token")
	}
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(ProfilesModel)
	if m.login || len(m.credential) != 0 {
		t.Fatal("cancel retained credentials")
	}
	m, _ = sendProfileKey(m, "U")
	m, _ = sendProfileKey(m, "bad")
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(ProfilesModel)
	if !m.busy || len(m.credential) != 0 || cmd == nil {
		t.Fatal("login was not submitted securely")
	}
	next, _ = m.Update(cmd())
	m = next.(ProfilesModel)
	if m.busy || !m.login || !strings.Contains(m.notice, "paste a Twitch") {
		t.Fatal("failed login cannot be retried", m.notice)
	}
	if len(m.manager.List()) != 0 {
		t.Fatal("invalid login created a user")
	}
}
func TestTerminalSwitchesUsersWithoutStartingThem(t *testing.T) {
	m := profileUI(t, true)
	if m.selected != "1" {
		t.Fatal("first user was not selected")
	}
	m, _ = sendProfileKey(m, "]")
	if m.selected != "2" || !strings.Contains(m.View(), "[bob]") {
		t.Fatal("next user was not selected")
	}
	m, _ = sendProfileKey(m, "[")
	if m.selected != "1" {
		t.Fatal("previous user was not selected")
	}
	m, _ = sendProfileKey(m, "R")
	if !m.login || m.reconnect != "1" {
		t.Fatal("reconnect was not bound to the selected user")
	}
	for _, account := range m.manager.List() {
		if account.Status != "stopped" {
			t.Fatal("switching users changed farming state")
		}
	}
}
func TestTerminalQuitAndPendingLogin(t *testing.T) {
	m := profileUI(t, false)
	m, _ = sendProfileKey(m, "U")
	m.busy = true
	next, _ := m.Update(profileResult{err: nil})
	m = next.(ProfilesModel)
	if !m.busy {
		t.Fatal("unrelated shared update unlocked a pending login")
	}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd == nil {
		t.Fatal("Ctrl+C cannot exit during login")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("Ctrl+C did not quit")
	}
}

func TestTerminalRemoveRequiresExplicitConfirmation(t *testing.T) {
	model := profileUI(t, true)
	id := model.selected
	model, _ = sendProfileKey(model, "X")
	if !model.removeAccount || !strings.Contains(model.View(), "Type REMOVE") {
		t.Fatal("removal confirmation missing")
	}
	model, _ = sendProfileKey(model, "wrong")
	next, command := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	model = next.(ProfilesModel)
	if command != nil || len(model.manager.List()) != 2 {
		t.Fatal("removed account without confirmation")
	}
	next, _ = model.Update(tea.KeyMsg{Type: tea.KeyEsc})
	model = next.(ProfilesModel)
	if model.removeAccount || model.login {
		t.Fatal("removal did not cancel")
	}
	model, _ = sendProfileKey(model, "X")
	model, _ = sendProfileKey(model, "REMOVE")
	_, command = model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if command == nil {
		t.Fatal("confirmed removal missing")
	}
	result := command().(profileResult)
	if result.err != nil {
		t.Fatal(result.err)
	}
	for _, account := range model.manager.List() {
		if account.ID == id {
			t.Fatal("confirmed account retained")
		}
	}
}
