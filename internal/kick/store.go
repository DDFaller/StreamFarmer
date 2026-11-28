package kick

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var slug = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)
var numeric = regexp.MustCompile(`^[0-9]+$`)

type Settings struct {
	Channels       []string `json:"channels"`
	PointsInterval int      `json:"pointsInterval"`
	LookupInterval int      `json:"lookupInterval"`
	NoGainSeconds  int      `json:"noGainSeconds"`
}

func defaults() Settings {
	return Settings{Channels: []string{}, PointsInterval: 300, LookupInterval: 300, NoGainSeconds: 1800}
}
func (s Settings) validate() error {
	if len(s.Channels) > 8 || s.PointsInterval < 60 || s.PointsInterval > 3600 || s.LookupInterval < 300 || s.LookupInterval > 86400 || s.NoGainSeconds != 1800 {
		return errors.New("Kick supports up to 8 targets, 60–3600s point checks, 300–86400s lookups, and a 30-minute no-gain limit")
	}
	seen := map[string]bool{}
	for _, channel := range s.Channels {
		if !slug.MatchString(channel) || seen[channel] {
			return errors.New("invalid or duplicate Kick channel")
		}
		seen[channel] = true
	}
	return nil
}

type credentials struct {
	PreferredChannel string `json:"preferred_channel,omitempty"`
	ID               string `json:"id"`
	Login            string `json:"login"`
	Token            string `json:"session_token"`
}

func writeJSON(path string, value any) error {
	bytes, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".save-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(bytes); err != nil {
		file.Close()
		return err
	}
	if err := file.Chmod(0600); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
func cleanToken(input string) (string, error) {
	token := strings.TrimSpace(input)
	// Browser cookie storage may percent-encode the separator. Decode once;
	// PathUnescape preserves literal plus signs in opaque session values.
	if strings.Contains(token, "%") {
		decoded, err := url.PathUnescape(token)
		if err != nil {
			return "", errors.New("invalid encoding in Kick session_token")
		}
		token = decoded
	}
	if len(token) == 0 || len(token) > 8192 || strings.ContainsFunc(token, func(r rune) bool { return r < 32 || r == 127 }) {
		return "", errors.New("paste the Kick session_token value, at most 8192 bytes")
	}
	return token, nil
}
