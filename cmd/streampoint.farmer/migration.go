package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Copy into a private staging directory; publish only after every file validates.
// Original stores remain usable by the previous executable.
func migrateProfiles(destination string) error {
	if _, err := os.Stat(filepath.Join(destination, "twitch")); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	source := destination
	if _, err := os.Stat(filepath.Join(source, "shared.json")); os.IsNotExist(err) {
		configDir, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		if destination != filepath.Join(configDir, "streampoint.farmer", "profiles") {
			return nil
		}
		source = filepath.Join(configDir, "twitchpoint", "profiles")
		if _, err = os.Stat(source); os.IsNotExist(err) {
			return nil
		} else if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if err := os.MkdirAll(destination, 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(destination, ".migration-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	err = filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if relative != "." && (strings.HasPrefix(entry.Name(), ".") || relative == "twitch" || relative == "kick") {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(stage, relative), 0700)
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("migration rejects symlink %s", relative)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.HasSuffix(relative, ".json") && !json.Valid(data) {
			return fmt.Errorf("invalid JSON in legacy store: %s", relative)
		}
		return os.WriteFile(filepath.Join(stage, relative), data, 0600)
	})
	if err != nil {
		return err
	}
	return os.Rename(stage, filepath.Join(destination, "twitch"))
}
