package web

import (
	"streampoint.farmer/internal/profiles"
	"streampoint.farmer/internal/rewards"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRewardsAPIIsolationAndOrigin(t *testing.T) {
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, "1"), 0700)
	os.WriteFile(filepath.Join(root, "1", "config.json"), []byte(`{"account_login":"fixture"}`), 0600)
	m, err := profiles.New(root, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.Rewards, err = rewards.Open(filepath.Join(t.TempDir(), "state.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer m.Rewards.Close()
	handler := NewProfiles(m).Handler()
	request := func(method, path, body, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	base := "/api/platforms/twitch/profiles/1/rewards"
	if w := request("GET", base, "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatal(w.Code, w.Body.String())
	}
	policy := `{"enabled":true,"preferred_type":"xp","max_cost":200,"daily_limit":600,"reserve":100}`
	if w := request("PUT", base+"/policy", policy, "https://attacker.example"); w.Code != 403 {
		t.Fatal("origin accepted", w.Code)
	}
	if w := request("PUT", base+"/policy", `{"enabled":true}`, ""); w.Code != 400 {
		t.Fatal("incomplete limits accepted", w.Code)
	}
	if w := request("PUT", base+"/policy", policy, ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request("GET", "/api/platforms/kick/profiles/1/rewards", "", ""); w.Code != 404 {
		t.Fatal("cross-platform owner accepted", w.Code)
	}
	if w := request("POST", base+"/operations/unknown/resolve", `{"outcome":"not_sent"}`, ""); w.Code != 400 {
		t.Fatal("unknown operation resolved", w.Code)
	}
	if w := request("GET", base+"/redeem", "", ""); w.Code != 405 {
		t.Fatal("manual redemption accepted GET", w.Code)
	}
	if w := request("POST", base+"/redeem", "{}", "https://attacker.example"); w.Code != 403 {
		t.Fatal("manual redemption accepted cross-origin request", w.Code)
	}
	if w := request("POST", "/api/platforms/kick/profiles/1/rewards/redeem", "{}", ""); w.Code != 404 {
		t.Fatal("manual redemption accepted wrong owner", w.Code)
	}
	if w := request("POST", base+"/redeem", "{}", ""); w.Code != 400 {
		t.Fatal("stopped account accepted manual redemption", w.Code)
	}
	status, err := m.Rewards.Snapshot("twitch", "1")
	if err != nil || len(status.History) != 0 {
		t.Fatal("failed manual trigger changed journal", err)
	}
	if w := request("GET", "/api/resources", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "cpu_percent") {
		t.Fatal("resources unavailable", w.Code)
	}
}
