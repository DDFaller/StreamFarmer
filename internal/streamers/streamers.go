// Package streamers provides optional PokeIdle partner suggestions, never farming targets.
package streamers

import (
	_ "embed"
	"encoding/json"
	"strings"
)

type Entry struct {
	Login string `json:"login"`
	Name  string `json:"name"`
}

// ponytail: this bundled roster is a snapshot; replace pokeidle.json when partners change.
//
//go:embed pokeidle.json
var snapshot []byte

type roster struct {
	Source    string             `json:"source"`
	FetchedAt string             `json:"fetched_at"`
	Platforms map[string][]Entry `json:"platforms"`
}

var directory = func() roster {
	var d roster
	if err := json.Unmarshal(snapshot, &d); err != nil {
		panic(err)
	}
	return d
}()
var Source = directory.Source
var FetchedAt = directory.FetchedAt

func List(platform, query string) []Entry {
	query = strings.ToLower(strings.TrimSpace(query))
	result := []Entry{}
	for _, entry := range directory.Platforms[platform] {
		if strings.Contains(entry.Login, query) || strings.Contains(strings.ToLower(entry.Name), query) {
			result = append(result, entry)
		}
	}
	return result
}
