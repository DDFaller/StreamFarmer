package web

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStreamerSuggestionsAPI(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		code         int
		login        string
	}{
		{"GET", "/api/streamers?platform=twitch&q=pato", 200, "patopapao"},
		{"GET", "/api/streamers?platform=kick&q=pato", 200, "patopapao2"},
		{"GET", "/api/streamers?platform=other", 400, ""},
		{"GET", "/api/streamers?platform=kick&q=" + strings.Repeat("x", 129), 400, ""},
		{"POST", "/api/streamers?platform=kick", 405, ""},
	} {
		w := httptest.NewRecorder()
		streamerHandler(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.code {
			t.Fatal(tc.path, w.Code)
		}
		if tc.code == 200 {
			var body struct {
				FetchedAt string `json:"fetched_at"`
				Streamers []struct {
					Login string `json:"login"`
				} `json:"streamers"`
			}
			if json.Unmarshal(w.Body.Bytes(), &body) != nil || body.FetchedAt == "" || len(body.Streamers) != 1 || body.Streamers[0].Login != tc.login {
				t.Fatal(w.Body.String())
			}
		}
	}
}
