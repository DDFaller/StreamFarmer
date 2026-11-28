package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"streampoint.farmer/internal/profiles"
	"streampoint.farmer/internal/twitch"
)

type loginTransport func(*http.Request) (*http.Response, error)

func (f loginTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestDefaultStartupImportsExistingUserOnlyOnce(t *testing.T) {
	originalTransport := http.DefaultTransport
	calls := 0
	http.DefaultTransport = loginTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "id.twitch.tv" {
			return nil, fmt.Errorf("unexpected network request")
		}
		body := fmt.Sprintf(`{"client_id":%q,"user_id":"1","login":"alice"}`, twitch.ClientAndroid.ClientID)
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	defer func() { http.DefaultTransport = originalTransport }()
	root := t.TempDir()
	source := filepath.Join(root, "original.json")
	original := []byte(`{"auth_token":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","channel_configs":[{"login":"streamer","priority":1}]}`)
	if err := os.WriteFile(source, original, 0600); err != nil {
		t.Fatal(err)
	}
	manager, err := profiles.New(filepath.Join(root, "users"), "test")
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	if err := importExistingUser(manager, source); err != nil {
		t.Fatal(err)
	}
	if len(manager.List()) != 1 || manager.List()[0].Login != "alice" || manager.Shared.GetPriority("streamer") != 1 {
		t.Fatal("default startup lost the existing user or preferences")
	}
	after, err := os.ReadFile(source)
	if err != nil || !bytes.Equal(after, original) {
		t.Fatal("default startup modified original config")
	}
	if err := importExistingUser(manager, filepath.Join(root, "missing.json")); err != nil {
		t.Fatal("subsequent startup attempted another import", err)
	}
	if calls != 1 {
		t.Fatal("existing user was unnecessarily authenticated again", calls)
	}
}
func TestDefaultStartupWithoutExistingLogin(t *testing.T) {
	root := t.TempDir()
	manager, err := profiles.New(filepath.Join(root, "users"), "test")
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	if err := importExistingUser(manager, filepath.Join(root, "missing.json")); err != nil {
		t.Fatal("fresh startup cannot reach Add user", err)
	}
	if len(manager.List()) != 0 {
		t.Fatal("fresh startup invented a user")
	}
}
