package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"streampoint.farmer/internal/config"
	"streampoint.farmer/internal/profiles"
	"streampoint.farmer/internal/twitch"
)

type profileTransport func(*http.Request) (*http.Response, error)

func (f profileTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProfileDashboardAPI(t *testing.T) {
	old := http.DefaultTransport
	http.DefaultTransport = profileTransport(func(r *http.Request) (*http.Response, error) {
		body := ""
		switch r.URL.Host {
		case "id.twitch.tv":
			id, login := "1", "alice"
			if strings.Contains(r.Header.Get("Authorization"), strings.Repeat("b", 30)) {
				id, login = "2", "bob"
			}
			body = fmt.Sprintf(`{"client_id":%q,"user_id":%q,"login":%q}`, twitch.ClientAndroid.ClientID, id, login)
		case "gql.twitch.tv":
			payload, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(payload), "GetChannelInfo") {
				return nil, errors.New("offline test: farmer startup intentionally unavailable")
			}
			body = `{"data":{"user":{"id":"100","login":"streamer","displayName":"Streamer","stream":null}}}`
		default:
			return nil, errors.New("external network disabled in test")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = old })
	root := t.TempDir()
	manager, err := profiles.New(root, "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	handler := NewProfiles(manager).Handler()
	request := func(method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if method == "POST" || method == "PUT" {
			r.Header.Set("Content-Type", "application/json")
		}
		for key, value := range headers {
			r.Header.Set(key, value)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for _, token := range []string{strings.Repeat("a", 30), strings.Repeat("b", 30)} {
		w := request("POST", "/api/profiles", `{"credential":"https://www.twitch.tv/#access_token=`+token+`"}`, nil)
		if w.Code != 201 {
			t.Fatalf("add: %d %s", w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), token) {
			t.Fatal("create response leaked credentials")
		}
	}
	overviewResponse := request("GET", "/api/profiles/overview", "", nil)
	var overview profiles.Overview
	if overviewResponse.Code != 200 || json.Unmarshal(overviewResponse.Body.Bytes(), &overview) != nil || overview.TotalProfiles != 2 {
		t.Fatal("overview endpoint did not include both users", overviewResponse.Code)
	}
	if strings.Contains(overviewResponse.Body.String(), strings.Repeat("a", 30)) {
		t.Fatal("overview leaked credentials")
	}
	if response := request("POST", "/api/profiles/overview", "{}", nil); response.Code != 405 {
		t.Fatal("overview endpoint accepted a mutation")
	}
	list := request("GET", "/api/profiles", "", nil)
	if list.Code != 200 || strings.Contains(list.Body.String(), strings.Repeat("a", 30)) || !strings.Contains(list.Body.String(), "alice") {
		t.Fatal("unsafe account list", list.Code)
	}
	if w := request("POST", "/api/profiles", `{"credential":"`+strings.Repeat("a", 30)+`"}`, nil); w.Code != 400 {
		t.Fatal("duplicate accepted", w.Code)
	}
	if w := request("POST", "/api/profiles/1/reconnect", `{"credential":"`+strings.Repeat("b", 30)+`"}`, nil); w.Code != 409 {
		t.Fatal("reconnect mismatch accepted", w.Code)
	}
	if w := request("PUT", "/api/shared/settings", `{"auto_claim":false}`, map[string]string{"Origin": "https://attacker.example"}); w.Code != 403 {
		t.Fatal("cross-origin mutation accepted", w.Code)
	}
	if w := request("PUT", "/api/shared/settings", `{"auto_claim":false}`, map[string]string{"Content-Type": "text/plain"}); w.Code != 415 {
		t.Fatal("non-JSON mutation accepted", w.Code)
	}
	if !manager.Shared.GetAutoClaim() {
		t.Fatal("rejected requests modified preferences")
	}
	for _, test := range []struct{ method, path, body string }{
		{"PUT", "/api/shared/settings", `{"auto_claim":false,"skip_sub_rewards":true}`},
		{"PUT", "/api/shared/wanted_games", `{"games":["A game","a game",""]}`},
		{"POST", "/api/shared/channels", `{"login":"streamer"}`},
		{"PUT", "/api/shared/channels/streamer/priority", `{"priority":1}`},
		{"PUT", "/api/shared/drops/campaign/toggle", `{"enabled":false}`},
	} {
		w := request(test.method, test.path, test.body, nil)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", test.path, w.Code, w.Body.String())
		}
	}
	if manager.Shared.GetAutoClaim() || !manager.Shared.GetSkipSubRewards() || manager.Shared.GetPriority("streamer") != 1 || !manager.Shared.IsCampaignDisabled("campaign") {
		t.Fatal("shared preferences not saved")
	}
	for _, id := range []string{"1", "2"} {
		cfg, err := config.Read(filepath.Join(root, id, "config.json"))
		if err != nil {
			t.Fatal(err)
		}
		cfg.UseShared(manager.Shared)
		if cfg.GetPriority("streamer") != 1 || len(cfg.GetGamesToWatch()) != 1 {
			t.Fatal("shared preferences not visible to account", id)
		}
		if w := request("POST", "/api/profiles/"+id+"/stop", "{}", nil); w.Code != 200 {
			t.Fatal("stop failed", w.Code)
		}
		if w := request("GET", "/api/profiles/"+id+"/stats", "", nil); w.Code != 409 {
			t.Fatal("stopped account returned stale data", w.Code)
		}
	}
	if w := request("PUT", "/api/profiles/1/settings", `{"auto_claim":true}`, nil); w.Code != 405 {
		t.Fatal("private preference mutation accepted", w.Code)
	}
	if w := request("GET", "/api/profiles/999/stats", "", nil); w.Code != 404 {
		t.Fatal("unknown account returned data", w.Code)
	}
	if w := request("PUT", "/api/shared/channels/streamer/priority", `{"priority":99}`, nil); w.Code != 400 {
		t.Fatal("invalid priority accepted", w.Code)
	}
	if w := request("DELETE", "/api/shared/channels/streamer", "", nil); w.Code != 200 {
		t.Fatal("remove shared channel failed", w.Code)
	}
	if w := request("DELETE", "/api/profiles/1", "", nil); w.Code != 200 {
		t.Fatal("remove account failed", w.Code)
	}
	if _, err := os.Stat(filepath.Join(root, "1")); !os.IsNotExist(err) {
		t.Fatal("removed account credentials remain")
	}
	if len(manager.List()) != 1 || manager.List()[0].ID != "2" {
		t.Fatal("removing account changed another")
	}
	var decoded map[string]interface{}
	if err := json.Unmarshal(request("GET", "/api/shared/settings", "", nil).Body.Bytes(), &decoded); err != nil || decoded["auto_claim"] != false {
		t.Fatal("remove changed shared settings", err)
	}
	// Oversized credential input is rejected before parsing or contacting Twitch.
	if w := request("POST", "/api/profiles", `{"credential":"`+strings.Repeat("x", maxJSONBodyBytes)+`"}`, nil); w.Code != 400 {
		t.Fatal("oversized credential accepted", w.Code)
	}
}
