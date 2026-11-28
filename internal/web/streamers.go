package web

import (
	"streampoint.farmer/internal/streamers"
	"net/http"
)

func streamerHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonError(w, "method not allowed", 405)
		return
	}
	platform := r.URL.Query().Get("platform")
	query := r.URL.Query().Get("q")
	if (platform != "twitch" && platform != "kick") || len(query) > 128 {
		jsonError(w, "choose Twitch or Kick and a query up to 128 bytes", 400)
		return
	}
	jsonResponse(w, map[string]any{"source": streamers.Source, "fetched_at": streamers.FetchedAt, "streamers": streamers.List(platform, query)})
}
