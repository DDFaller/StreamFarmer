package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMigrationPreservesOriginalAndDoesNotOverwrite(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	old := filepath.Join(root, "twitchpoint", "profiles")
	os.MkdirAll(filepath.Join(old, "1"), 0700)
	os.WriteFile(filepath.Join(old, "shared.json"), []byte(`{"channels":[]}`), 0600)
	os.WriteFile(filepath.Join(old, "1", "config.json"), []byte(`{"account_login":"fixture"}`), 0600)
	destination := filepath.Join(root, "streampoint.farmer", "profiles")
	if err := migrateProfiles(destination); err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(destination, "twitch", "1", "config.json")
	original, _ := os.ReadFile(filepath.Join(old, "1", "config.json"))
	data, _ := os.ReadFile(copied)
	if string(data) != string(original) {
		t.Fatal("copy differs")
	}
	os.WriteFile(copied, []byte(`{}`), 0600)
	if err := migrateProfiles(destination); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(copied)
	if string(data) != "{}" {
		t.Fatal("destination overwritten")
	}
}
func TestMigrationRejectsInvalidJSON(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "shared.json"), []byte(`invalid`), 0600)
	if migrateProfiles(root) == nil {
		t.Fatal("invalid store accepted")
	}
	if _, err := os.Stat(filepath.Join(root, "twitch")); !os.IsNotExist(err) {
		t.Fatal("partial store published")
	}
}
