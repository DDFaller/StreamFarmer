package web

import (
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"strings"

	"streampoint.farmer/internal/config"
	"streampoint.farmer/internal/farmer"
	"streampoint.farmer/internal/kick"
	"streampoint.farmer/internal/profiles"
	"streampoint.farmer/internal/twitch"
)

// NewProfiles serves all accounts on one listener. Credentials are write-only.
func NewProfiles(m *profiles.Manager) *Server {
	s := &Server{bind: m.Shared.GetWebBind(), port: m.Shared.GetWebPort(), mux: http.NewServeMux()}
	s.mux.HandleFunc("/api/resources", resourceHandler)
	s.mux.HandleFunc("/api/streamers", streamerHandler)
	s.mux.HandleFunc("/api/mode", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, map[string]interface{}{"profiles": true, "version": Version, "watch_limits": map[string]int{"twitch": twitch.MaxWatchedChannels, "kick": kick.MaxWatchedChannels}})
	})
	handler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet {
			if origin := r.Header.Get("Origin"); origin != "" {
				u, err := url.Parse(origin)
				if err != nil || u.Host != r.Host || (u.Scheme != "http" && u.Scheme != "https") {
					jsonError(w, "cross-origin request rejected", 403)
					return
				}
			}
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				jsonError(w, "cross-origin request rejected", 403)
				return
			}
			if r.Method == http.MethodPost || r.Method == http.MethodPut {
				if strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/json" {
					jsonError(w, "application/json required", 415)
					return
				}
			}
		}

		if handleRewards(m, w, r) {
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/platforms/kick/") {
			handleKick(m.Kick, w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/platforms/twitch/") {
			request := r.Clone(r.Context())
			u := *r.URL
			u.Path = "/api/" + strings.TrimPrefix(r.URL.Path, "/api/platforms/twitch/")
			request.URL = &u
			r = request
		} else if strings.HasPrefix(r.URL.Path, "/api/platforms/") {
			jsonError(w, "unknown platform", 404)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/shared/") {
			handleShared(m, w, r)
			return
		}
		handleProfiles(m, w, r)
	}
	s.mux.HandleFunc("/api/platforms/", handler)
	s.mux.HandleFunc("/api/profiles", handler)
	s.mux.HandleFunc("/api/profiles/", handler)
	s.mux.HandleFunc("/api/shared/", handler)
	staticFS, _ := fs.Sub(staticFiles, "static")
	s.mux.Handle("/", http.FileServer(http.FS(staticFS)))
	return s
}

func (s *Server) Handler() http.Handler { return s.mux }

func handleProfiles(m *profiles.Manager, w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/profiles")
	if path == "/overview" {
		if r.Method != http.MethodGet {
			jsonError(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		jsonResponse(w, m.Overview())
		return
	}
	if path == "" {
		switch r.Method {
		case http.MethodGet:
			loginURL := twitch.BrowserLoginURL(twitch.ClientAndroid.ClientID) + "&force_verify=true"
			jsonResponse(w, map[string]interface{}{"profiles": m.List(), "login_url": loginURL})
		case http.MethodPost:
			var req struct {
				Credential string `json:"credential"`
			}
			if err := decodeJSONBody(w, r, &req); err != nil {
				jsonError(w, "invalid request body", 400)
				return
			}
			info, err := m.Add(req.Credential)
			if err != nil {
				jsonError(w, err.Error(), 400)
				return
			}
			go func() { _ = m.Start(info.ID) }()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			jsonResponse(w, info)
		default:
			jsonError(w, "method not allowed", 405)
		}
		return
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	id := parts[0]
	if len(parts) == 1 && r.Method == http.MethodDelete {
		if err := m.Remove(id); err != nil {
			profileError(w, err)
			return
		}
		jsonResponse(w, map[string]bool{"removed": true})
		return
	}
	if len(parts) < 2 {
		jsonError(w, "method not allowed", 405)
		return
	}
	action := strings.Join(parts[1:], "/")
	if len(parts) == 2 && r.Method == http.MethodPost {
		var err error
		switch action {
		case "start":
			err = m.Start(id)
		case "stop":
			err = m.Stop(id)
		case "reconnect":
			var req struct {
				Credential string `json:"credential"`
			}
			if e := decodeJSONBody(w, r, &req); e != nil {
				jsonError(w, "invalid request body", 400)
				return
			}
			err = m.Reconnect(id, req.Credential)
		default:
			jsonError(w, "unknown account action", 404)
			return
		}
		if err != nil {
			profileError(w, err)
			return
		}
		jsonResponse(w, map[string]bool{"ok": true})
		return
	}
	if r.Method != http.MethodGet {
		jsonError(w, "use shared preference endpoints", 405)
		return
	}
	err := m.WithFarmer(id, func(f *farmer.Farmer) {
		accountServer := New(f, 0)
		request := r.Clone(r.Context())
		u := *r.URL
		u.Path = "/api/" + action
		request.URL = &u
		accountServer.mux.ServeHTTP(w, request)
	})
	if err != nil {
		profileError(w, err)
	}
}
func profileError(w http.ResponseWriter, err error) {
	code := http.StatusConflict
	if errors.Is(err, os.ErrNotExist) {
		code = 404
	}
	jsonError(w, err.Error(), code)
}

func settings(cfg *config.Config) SettingsResponse {
	return SettingsResponse{AutoClaim: cfg.GetAutoClaim(), SkipBadgeEmote: cfg.GetSkipBadgeEmote(), BadgeEmoteLast: cfg.GetBadgeEmoteLast(), SkipSubRewards: cfg.GetSkipSubRewards()}
}
func applySettings(cfg *config.Config, req settingsPatch) {
	if req.AutoClaim != nil {
		cfg.SetAutoClaim(*req.AutoClaim)
	}
	if req.SkipBadgeEmote != nil {
		cfg.SetSkipBadgeEmote(*req.SkipBadgeEmote)
	}
	if req.BadgeEmoteLast != nil {
		cfg.SetBadgeEmoteLast(*req.BadgeEmoteLast)
	}
	if req.SkipSubRewards != nil {
		cfg.SetSkipSubRewards(*req.SkipSubRewards)
	}
}
func handleShared(m *profiles.Manager, w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/shared/")
	cfg := m.Shared
	if r.Method == http.MethodGet {
		switch path {
		case "settings":
			jsonResponse(w, settings(cfg))
		case "wanted_games":
			jsonResponse(w, map[string]interface{}{"games": cfg.GetGamesToWatch(), "suggestions": []string{}})
		case "channels":
			jsonResponse(w, cfg.GetChannelEntries())
		default:
			jsonError(w, "not found", 404)
		}
		return
	}
	var change func(*config.Config) error
	switch {
	case path == "settings" && r.Method == http.MethodPut:
		var req settingsPatch
		if err := decodeJSONBody(w, r, &req); err != nil {
			jsonError(w, "invalid request body", 400)
			return
		}
		change = func(next *config.Config) error { applySettings(next, req); return nil }
	case path == "wanted_games" && r.Method == http.MethodPut:
		var req struct {
			Games []string `json:"games"`
		}
		if err := decodeJSONBody(w, r, &req); err != nil {
			jsonError(w, "invalid request body", 400)
			return
		}
		change = func(next *config.Config) error { next.SetGamesToWatch(req.Games); return nil }
	case path == "channels" && r.Method == http.MethodPost:
		var req struct {
			Login string `json:"login"`
		}
		if err := decodeJSONBody(w, r, &req); err != nil || strings.TrimSpace(req.Login) == "" {
			jsonError(w, "channel login is required", 400)
			return
		}
		info, err := m.ResolveChannel(req.Login)
		if err != nil {
			jsonError(w, err.Error(), 400)
			return
		}
		change = func(next *config.Config) error {
			next.AddChannel(info.Login)
			next.SetChannelID(info.Login, info.ID)
			return nil
		}
	case strings.HasPrefix(path, "channels/"):
		parts := strings.Split(path, "/")
		login := strings.ToLower(parts[1])
		if len(parts) == 2 && r.Method == http.MethodDelete {
			change = func(next *config.Config) error {
				if !next.RemoveChannel(login) {
					return errors.New("channel is not in the shared list")
				}
				return nil
			}
		} else if len(parts) == 3 && parts[2] == "priority" && r.Method == http.MethodPut {
			var req struct {
				Priority int `json:"priority"`
			}
			if err := decodeJSONBody(w, r, &req); err != nil || (req.Priority != 1 && req.Priority != 2) {
				jsonError(w, "priority must be 1 or 2", 400)
				return
			}
			change = func(next *config.Config) error {
				if !next.SetPriority(login, req.Priority) {
					return errors.New("channel not found")
				}
				return nil
			}
		}
	case strings.HasPrefix(path, "drops/") && r.Method == http.MethodPut:
		parts := strings.Split(path, "/")
		if len(parts) == 3 && parts[1] != "" && parts[2] == "toggle" {
			var req struct {
				Enabled *bool `json:"enabled"`
			}
			if err := decodeJSONBody(w, r, &req); err != nil || req.Enabled == nil {
				jsonError(w, "enabled is required", 400)
				return
			}
			change = func(next *config.Config) error { next.SetCampaignEnabled(parts[1], *req.Enabled); return nil }
		}
	}
	if change == nil {
		jsonError(w, "method or shared preference not supported", 405)
		return
	}
	failures, err := m.UpdateShared(change)
	if err != nil {
		jsonError(w, err.Error(), 400)
		return
	}
	// Preserve the existing settings and wanted-games response shapes.
	response := map[string]interface{}{"ok": true, "sync_errors": failures}
	if path == "settings" {
		s := settings(cfg)
		response["auto_claim"] = s.AutoClaim
		response["skip_badge_emote"] = s.SkipBadgeEmote
		response["badge_emote_last"] = s.BadgeEmoteLast
		response["skip_sub_rewards"] = s.SkipSubRewards
	}
	if path == "wanted_games" {
		response["games"] = cfg.GetGamesToWatch()
	}
	jsonResponse(w, response)
}
