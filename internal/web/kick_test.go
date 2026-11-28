package web

import (
	"encoding/json"
	"streampoint.farmer/internal/kick"
	"streampoint.farmer/internal/profiles"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlatformRoutesSeparateSettingsAndProtectCredentials(t *testing.T) {
	root := t.TempDir()
	m, err := profiles.New(filepath.Join(root, "twitch"), "test")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	dir := filepath.Join(root, "kick")
	os.MkdirAll(filepath.Join(dir, "1"), 0700)
	os.WriteFile(filepath.Join(dir, "1", "config.json"), []byte(`{"id":"1","login":"same","session_token":"private-session"}`), 0600)
	m.Kick, err = kick.New(dir, "missing")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Kick.Close()
	server := NewProfiles(m)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, r)
		return w
	}
	w := request("GET", "/api/platforms/kick/profiles", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "private-session") || strings.Contains(w.Body.String(), "session_token") {
		t.Fatal(w.Code, w.Body.String())
	}
	w = request("PUT", "/api/platforms/kick/shared/settings", `{"channels":["kickonly"],"pointsInterval":300,"lookupInterval":300,"noGainSeconds":1800}`)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if len(m.Shared.GetChannelEntries()) != 0 {
		t.Fatal("Kick changed Twitch targets")
	}
	w = request("GET", "/api/profiles/overview", "")
	var overview profiles.Overview
	if json.Unmarshal(w.Body.Bytes(), &overview) != nil || len(overview.Profiles) != 1 || overview.Profiles[0].Platform != "kick" {
		t.Fatal(w.Body.String())
	}
	w = request("GET", "/api/platforms/twitch/profiles", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "same") {
		t.Fatal("Twitch leaked Kick profile", w.Body.String())
	}
	r := httptest.NewRequest(http.MethodPut, "/api/platforms/kick/shared/settings", strings.NewReader(`{}`))
	r.Header.Set("Origin", "https://other.invalid")
	r.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	server.Handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("cross-origin update accepted")
	}
}
