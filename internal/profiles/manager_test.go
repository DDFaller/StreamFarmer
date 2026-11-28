package profiles

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"streampoint.farmer/internal/config"
	"streampoint.farmer/internal/farmer"
	"streampoint.farmer/internal/twitch"
)

const tokenA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const tokenB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func testManager(t *testing.T) *Manager {
	t.Helper()
	m, err := New(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	m.validate = func(token string) (*twitch.TokenInfo, error) {
		id, login := "1", "alice"
		if token == tokenB {
			id, login = "2", "bob"
		}
		return &twitch.TokenInfo{UserID: id, Login: login, ClientID: twitch.ClientAndroid.ClientID}, nil
	}
	t.Cleanup(m.Close)
	return m
}

func TestAddDuplicateReconnectAndRemoveIsolation(t *testing.T) {
	m := testManager(t)
	if _, err := m.Add("https://www.twitch.tv/#access_token=" + tokenA); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Add(tokenB); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Add(tokenA); err == nil {
		t.Fatal("duplicate account accepted")
	}
	if err := m.Reconnect("1", tokenB); err == nil {
		t.Fatal("reconnect replaced account identity")
	}
	a, _ := m.get("1")
	b, _ := m.get("2")
	if a.cfg.GetAuthToken() != tokenA {
		t.Fatal("credentials changed on mismatched reconnect")
	}
	a.farmer = farmer.New(a.cfg, "test")
	a.state("running", nil)
	b.farmer = farmer.New(b.cfg, "test")
	b.state("running", nil)
	other := b.farmer
	if err := m.Stop("1"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-other.Done():
		t.Fatal("stopping Alice stopped Bob")
	default:
	}
	if err := m.Remove("1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(m.dir, "1")); !os.IsNotExist(err) {
		t.Fatal("account credentials remain on disk", err)
	}
	if len(m.List()) != 1 || m.List()[0].ID != "2" || m.List()[0].Status != "running" {
		t.Fatal("removing Alice changed Bob")
	}
	if _, err := os.Stat(b.cfg.Path()); err != nil {
		t.Fatal("other account files removed", err)
	}
	if err := m.Remove("../../elsewhere"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid account path was not rejected")
	}
}

func TestImportPreservesOriginalAndHistory(t *testing.T) {
	m := testManager(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "config.json")
	original := []byte(`{"auth_token":"` + tokenA + `","channels":["streamer"],"games_to_watch":["A game"],"claimed_drops":{"drop":"2026-11-22T00:00:00Z"},"completed_campaigns":["completed"]}`)
	if err := os.WriteFile(source, original, 0600); err != nil {
		t.Fatal(err)
	}
	history := []byte("{\"drop_id\":\"drop\"}\n")
	if err := os.WriteFile(filepath.Join(dir, "claimed-history.jsonl"), history, 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.Import(source); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(source)
	if err != nil || !bytes.Equal(after, original) {
		t.Fatal("import modified original", err)
	}
	p, _ := m.get("1")
	if !p.cfg.IsDropClaimed("drop") || !p.cfg.IsCampaignCompleted("completed") || !m.Shared.HasChannel("streamer") {
		t.Fatal("import lost account data or preferences")
	}
	copied, err := os.ReadFile(filepath.Join(m.dir, "1", "claimed-history.jsonl"))
	if err != nil || !bytes.Equal(copied, history) {
		t.Fatal("history not copied", err)
	}
	if err := m.Import(source); err == nil {
		t.Fatal("import overwrote existing accounts")
	}
	if _, err := m.Add(tokenB); err != nil {
		t.Fatal(err)
	}
	b, _ := m.get("2")
	if b.cfg.IsDropClaimed("drop") || b.cfg.IsCampaignCompleted("completed") {
		t.Fatal("new account inherited progress")
	}
	if _, err := m.UpdateShared(func(c *config.Config) error { c.SetGamesToWatch([]string{"Other game"}); return nil }); err != nil {
		t.Fatal(err)
	}
	if p.cfg.GetGamesToWatch()[0] != "Other game" || b.cfg.GetGamesToWatch()[0] != "Other game" {
		t.Fatal("shared change did not reach accounts")
	}
	reloaded, err := New(m.dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Close()
	if len(reloaded.List()) != 2 || reloaded.List()[0].Login != "alice" || reloaded.Shared.GetGamesToWatch()[0] != "Other game" {
		t.Fatal("profiles did not survive restart")
	}
}

func TestStartAllAttemptsEveryAccountAndAuthFailureIsIsolated(t *testing.T) {
	m := testManager(t)
	for _, token := range []string{tokenA, tokenB} {
		if _, err := m.Add(token); err != nil {
			t.Fatal(err)
		}
	}
	attempts := make(chan string, 2)
	m.validate = func(token string) (*twitch.TokenInfo, error) { attempts <- token; return nil, twitch.ErrInvalidToken }
	m.StartAll()
	for range 2 {
		select {
		case <-attempts:
		case <-time.After(time.Second):
			t.Fatal("saved account was not started")
		}
	}
	// Start holds the profile operation lock until its failure status is published.
	for _, p := range m.snapshot() {
		p.op.Lock()
		p.op.Unlock()
	}
	for _, info := range m.List() {
		if info.Status != "reconnect_required" {
			t.Fatal("invalid login was not reported independently", info.Status)
		}
	}
	if err := m.Remove("1"); err != nil {
		t.Fatal(err)
	}
	if len(m.List()) != 1 || m.List()[0].Status != "reconnect_required" {
		t.Fatal("other failed profile disappeared")
	}
}

func TestConcurrentDuplicateCreation(t *testing.T) {
	m := testManager(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	for range 4 {
		wg.Go(func() {
			if _, err := m.Add(tokenA); err == nil {
				mu.Lock()
				success++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if success != 1 || len(m.List()) != 1 {
		t.Fatal("duplicate account was created concurrently")
	}
}

func TestReconnectSavesOnlyMatchingCredentials(t *testing.T) {
	m := testManager(t)
	if _, err := m.Add(tokenA); err != nil {
		t.Fatal(err)
	}
	replacement := strings.Repeat("c", 30)
	calls := 0
	m.validate = func(token string) (*twitch.TokenInfo, error) {
		calls++
		if calls > 1 {
			return nil, twitch.ErrInvalidToken
		}
		return &twitch.TokenInfo{UserID: "1", Login: "alice", ClientID: twitch.ClientAndroid.ClientID}, nil
	}
	if err := m.Reconnect("1", replacement); !errors.Is(err, twitch.ErrInvalidToken) {
		t.Fatal("expected startup auth failure", err)
	}
	cfg, err := config.Read(filepath.Join(m.dir, "1", "config.json"))
	if err != nil || cfg.GetAuthToken() != replacement {
		t.Fatal("replacement was not durably saved", err)
	}
}

func TestImportCopiesLegacyDefaultHistory(t *testing.T) {
	m := testManager(t)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "config"), 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(dir, "config.json")
	if err := os.WriteFile(source, []byte(`{"auth_token":"`+tokenA+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	history := []byte("legacy history\n")
	if err := os.WriteFile(filepath.Join(dir, "config", "claimed-history.jsonl"), history, 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.Import(source); err != nil {
		t.Fatal(err)
	}
	copied, err := os.ReadFile(filepath.Join(m.dir, "1", "claimed-history.jsonl"))
	if err != nil || !bytes.Equal(copied, history) {
		t.Fatal("legacy default history was lost", err)
	}
}

func TestUnreadableAccountDoesNotBlockOtherProfiles(t *testing.T) {
	m := testManager(t)
	if _, err := m.Add(tokenA); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(m.dir, "2")
	if err := os.Mkdir(broken, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broken, "config.json"), []byte("invalid JSON"), 0600); err != nil {
		t.Fatal(err)
	}
	restored, err := New(m.dir, "test")
	if err != nil {
		t.Fatal("one damaged account blocked the dashboard", err)
	}
	defer restored.Close()
	accounts := restored.List()
	if len(accounts) != 2 || accounts[0].Login != "alice" || accounts[1].Status != "error" {
		t.Fatal("healthy or broken account was not reported independently")
	}
	if err := restored.Start("2"); err == nil {
		t.Fatal("invalid account config was started")
	}
	if err := restored.Remove("2"); err != nil {
		t.Fatal(err)
	}
	if len(restored.List()) != 1 || restored.List()[0].ID != "1" {
		t.Fatal("recovery changed the healthy account")
	}
}
