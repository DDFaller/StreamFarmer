package web

import (
	"streampoint.farmer/internal/kick"
	"net/http"
	"strings"
)

func handleKick(m *kick.Manager, w http.ResponseWriter, r *http.Request) {
	if m == nil {
		jsonError(w, "Kick unavailable", 503)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/platforms/kick/")
	if path == "shared/settings" {
		switch r.Method {
		case http.MethodGet:
			jsonResponse(w, m.Settings())
		case http.MethodPut:
			var s kick.Settings
			if decodeJSONBody(w, r, &s) != nil {
				jsonError(w, "invalid settings", 400)
				return
			}
			if err := m.Update(s); err != nil {
				jsonError(w, err.Error(), 400)
				return
			}
			jsonResponse(w, m.Settings())
		default:
			jsonError(w, "method not allowed", 405)
		}
		return
	}
	if path == "profiles" {
		switch r.Method {
		case http.MethodGet:
			jsonResponse(w, map[string]any{"profiles": m.List()})
		case http.MethodPost:
			var req struct {
				Credential string `json:"credential"`
			}
			if decodeJSONBody(w, r, &req) != nil {
				jsonError(w, "invalid request", 400)
				return
			}
			info, err := m.Add(req.Credential)
			if err != nil {
				jsonError(w, err.Error(), 400)
				return
			}
			go func() { _ = m.Start(info.ID) }()
			w.WriteHeader(http.StatusCreated)
			jsonResponse(w, info)
		default:
			jsonError(w, "method not allowed", 405)
		}
		return
	}
	parts := strings.Split(path, "/")
	if len(parts) < 2 || parts[0] != "profiles" {
		jsonError(w, "not found", 404)
		return
	}
	id := parts[1]
	var err error
	switch {
	case len(parts) == 3 && parts[2] == "priority" && r.Method == http.MethodPut:
		var req struct {
			Channel string `json:"channel"`
		}
		if decodeJSONBody(w, r, &req) != nil {
			jsonError(w, "invalid priority", 400)
			return
		}
		err = m.SetPriority(id, req.Channel)
	case len(parts) == 2 && r.Method == http.MethodDelete:
		err = m.Remove(id)
	case len(parts) == 3 && r.Method == http.MethodPost:
		switch parts[2] {
		case "start":
			err = m.Start(id)
		case "stop":
			err = m.Stop(id)
		case "reconnect":
			var req struct {
				Credential string `json:"credential"`
			}
			if decodeJSONBody(w, r, &req) != nil {
				jsonError(w, "invalid request", 400)
				return
			}
			err = m.Reconnect(id, req.Credential)
		default:
			jsonError(w, "not found", 404)
			return
		}
	case len(parts) == 2 && r.Method == http.MethodGet:
		for _, info := range m.List() {
			if info.ID == id {
				jsonResponse(w, info)
				return
			}
		}
		jsonError(w, "not found", 404)
		return
	default:
		jsonError(w, "method not allowed", 405)
		return
	}
	if err != nil {
		profileError(w, err)
		return
	}
	jsonResponse(w, map[string]bool{"ok": true})
}
