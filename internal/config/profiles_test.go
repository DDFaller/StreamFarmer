package config

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestProfilesSharePreferencesButNotAccountState(t *testing.T) {
	dir := t.TempDir()
	shared, err := Load(filepath.Join(dir, "shared.json"))
	if err != nil {
		t.Fatal(err)
	}
	a, err := Load(filepath.Join(dir, "1", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Load(filepath.Join(dir, "2", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	a.UseShared(shared)
	b.UseShared(shared)
	a.SetAuthToken("account-one")
	b.SetAuthToken("account-two")
	a.MarkCampaignCompleted("campaign")
	a.RecordClaimedDrops([]string{"drop"})
	if err := shared.Update(func(c *Config) error {
		c.AddChannel("streamer")
		c.SetPriority("streamer", 1)
		c.SetGamesToWatch([]string{"A game"})
		c.SetAutoClaim(false)
		c.SetCampaignEnabled("disabled", false)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if b.GetPriority("streamer") != 1 || !b.HasChannel("streamer") || len(b.GetGamesToWatch()) != 1 || b.GetAutoClaim() || !b.IsCampaignDisabled("disabled") {
		t.Fatal("shared settings did not propagate")
	}
	if b.IsCampaignCompleted("campaign") || b.IsDropClaimed("drop") || b.GetAuthToken() == a.GetAuthToken() {
		t.Fatal("account state leaked")
	}
	if err := a.Save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(a.Path())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("streamer")) || bytes.Contains(data, []byte("games_to_watch")) {
		t.Fatal("account file duplicates shared preferences")
	}
	stat, err := os.Stat(a.Path())
	if err != nil || stat.Mode().Perm() != 0600 {
		t.Fatal("credentials must be private", err)
	}
	reloaded, err := Read(a.Path())
	if err != nil {
		t.Fatal(err)
	}
	reloaded.UseShared(shared)
	if !reloaded.IsDropClaimed("drop") || !reloaded.IsCampaignCompleted("campaign") {
		t.Fatal("progress was not preserved")
	}
	// Removing the last item must clear slices rather than retain omitted JSON fields.
	if err := shared.Update(func(c *Config) error {
		c.RemoveChannel("streamer")
		c.SetGamesToWatch(nil)
		c.SetCampaignEnabled("disabled", true)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if a.HasChannel("streamer") || len(b.GetGamesToWatch()) != 0 || a.IsCampaignDisabled("disabled") {
		t.Fatal("empty preferences were not published")
	}
	if err := a.Update(func(c *Config) error { c.SetAuthToken("replacement"); return nil }); err != nil {
		t.Fatal(err)
	}
	reloaded, err = Read(a.Path())
	if err != nil || reloaded.GetAuthToken() != "replacement" {
		t.Fatal("reconnect credentials were not persisted", err)
	}
}

func TestFailedPreferenceCommitLeavesMemoryUnchanged(t *testing.T) {
	dir := t.TempDir()
	cfg, err := Load(filepath.Join(dir, "shared.json"))
	if err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg.path = filepath.Join(blocker, "config.json")
	if err := cfg.Update(func(next *Config) error { next.SetAutoClaim(false); return nil }); err == nil {
		t.Fatal("expected save failure")
	}
	if !cfg.GetAutoClaim() {
		t.Fatal("failed change became visible")
	}
}

func TestReadDoesNotMigrateSourceOnDisk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.json")
	original := []byte(`{"auth_token":"secret","channels":["STREAMER"]}`)
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.HasChannel("streamer") {
		t.Fatal("legacy channel was not read")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, original) {
		t.Fatal("read modified source", err)
	}
}

func TestConcurrentSharedPreferenceAndProgressSaves(t *testing.T) {
	dir := t.TempDir()
	shared, err := Load(filepath.Join(dir, "shared.json"))
	if err != nil {
		t.Fatal(err)
	}
	a, err := Load(filepath.Join(dir, "a.json"))
	if err != nil {
		t.Fatal(err)
	}
	a.UseShared(shared)
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := 0; i < 15; i++ {
			if err := shared.Update(func(c *Config) error { c.SetAutoClaim(i%2 == 0); return nil }); err != nil {
				t.Error(err)
			}
		}
	})
	wg.Go(func() {
		for i := 0; i < 15; i++ {
			a.RecordClaimedDrops([]string{"drop"})
			if err := a.Save(); err != nil {
				t.Error(err)
			}
		}
	})
	wg.Wait()
	cfg, err := Read(a.Path())
	if err != nil || !cfg.IsDropClaimed("drop") {
		t.Fatal("concurrent progress save was lost", err)
	}
}
