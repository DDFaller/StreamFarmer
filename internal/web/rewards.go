package web

import (
	"errors"
	"streampoint.farmer/internal/profiles"
	"streampoint.farmer/internal/resources"
	"streampoint.farmer/internal/rewards"
	"net/http"
	"strings"
)

func resourceHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "GET" {
		jsonError(w, "method not allowed", 405)
		return
	}
	jsonResponse(w, resources.Current())
}
func handleRewards(m *profiles.Manager, w http.ResponseWriter, r *http.Request) bool {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 6 || parts[0] != "api" || parts[1] != "platforms" || parts[3] != "profiles" || parts[5] != "rewards" {
		return false
	}
	platform, id := parts[2], parts[4]
	if !m.HasAccount(platform, id) {
		jsonError(w, "account not found", 404)
		return true
	}
	if m.Rewards == nil {
		jsonError(w, rewards.ErrStorage.Error(), 503)
		return true
	}
	var err error
	switch {
	case len(parts) == 6 && r.Method == "GET", len(parts) == 7 && parts[6] == "history" && r.Method == "GET":
	case len(parts) == 7 && parts[6] == "policy" && r.Method == "PUT":
		var p rewards.Policy
		if decodeJSONBody(w, r, &p) != nil {
			jsonError(w, "invalid reward policy", 400)
			return true
		}
		err = m.Rewards.SavePolicy(platform, id, p)
	case len(parts) == 7 && parts[6] == "redeem" && r.Method == "POST":
		err = m.CheckRewards(r.Context(), platform, id, true)
	case len(parts) == 7 && parts[6] == "refresh" && r.Method == "POST":
		err = m.CheckRewards(r.Context(), platform, id, false)
	case len(parts) == 9 && parts[6] == "operations" && parts[8] == "resolve" && r.Method == "POST":
		var req struct {
			Outcome string `json:"outcome"`
		}
		if decodeJSONBody(w, r, &req) != nil {
			jsonError(w, "invalid resolution", 400)
			return true
		}
		err = m.Rewards.Resolve(platform, id, parts[7], req.Outcome)
	default:
		jsonError(w, "method not allowed", 405)
		return true
	}
	if err != nil {
		code := 400
		if errors.Is(err, rewards.ErrStorage) {
			code = 503
		}
		jsonError(w, err.Error(), code)
		return true
	}
	status, err := m.Rewards.Snapshot(platform, id)
	if err != nil {
		jsonError(w, err.Error(), 503)
		return true
	}
	jsonResponse(w, status)
	return true
}
