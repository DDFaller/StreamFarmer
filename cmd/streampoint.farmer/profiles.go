package main

import (
	"context"
	"fmt"
	"streampoint.farmer/internal/kick"
	"streampoint.farmer/internal/rewards"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/charmbracelet/x/term"
	"streampoint.farmer/internal/config"
	"streampoint.farmer/internal/profiles"
	"streampoint.farmer/internal/ui"
	"streampoint.farmer/internal/web"
)

func runProfiles(dir, importConfig, sourceConfig string, headless, autoImport bool) error {
	if err := migrateProfiles(dir); err != nil {
		return err
	}
	manager, err := profiles.New(filepath.Join(dir, "twitch"), appVersion)
	if err != nil {
		return err
	}
	defer manager.Close()
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	manager.Kick, err = kick.New(filepath.Join(dir, "kick"), filepath.Join(filepath.Dir(executable), "streampoint-kick"))
	if err != nil {
		return err
	}
	defer manager.Kick.Close()
	if importConfig != "" {
		if err := manager.Import(importConfig); err != nil {
			return fmt.Errorf("import: %w", err)
		}
	}
	if autoImport && importConfig == "" {
		if err := importExistingUser(manager, sourceConfig); err != nil {
			return err
		}
	}

	dashboard := web.NewProfiles(manager)
	listener, err := net.Listen("tcp", dashboard.Addr())
	if err != nil {
		return fmt.Errorf("dashboard address is unavailable; stop the existing instance first: %w", err)
	}
	manager.Rewards, err = rewards.Open(filepath.Join(dir, "state.sqlite3"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Rewards storage unavailable; spending disabled:", err)
	}
	defer manager.Rewards.Close()
	manager.Kick.Rewards = manager.Rewards

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	server := &http.Server{Handler: dashboard.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	fmt.Printf("streampoint.farmer v%s · Twitch + Kick\nDashboard: http://%s\nAll saved accounts start automatically. Press Ctrl+C to stop.\n", appVersion, listener.Addr())
	manager.StartAll()
	manager.Kick.StartAll()
	go manager.Monitor(ctx)
	manager.StartAux(ctx)
	interactive := !headless && term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd())
	if interactive {
		log.SetOutput(io.Discard)
		err = ui.RunProfiles(manager)
	} else {
		select {
		case <-ctx.Done():
		case err = <-done:
		}
	}
	cancel()
	manager.WaitAux()
	shutdownCtx, stop := context.WithTimeout(context.Background(), 15*time.Second)
	defer stop()
	if shutdownErr := server.Shutdown(shutdownCtx); shutdownErr != nil {
		_ = server.Close()
	}
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

// Import once; subsequent launches use the saved users and shared preferences.
func importExistingUser(manager *profiles.Manager, sourceConfig string) error {
	if len(manager.List()) != 0 {
		return nil
	}
	source, err := config.Read(sourceConfig)
	if sourceConfig == "" && runtime.GOOS == "windows" && (os.IsNotExist(err) || (err == nil && source.GetAuthToken() == "")) {
		if dir, dirErr := os.UserConfigDir(); dirErr == nil {
			source, err = config.Read(filepath.Join(dir, "twitchpoint", "config.json"))
		}
	}
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("existing config: %w", err)
	}
	if source.GetAuthToken() == "" {
		return nil
	}
	if err := manager.Import(source.Path()); err != nil {
		return fmt.Errorf("existing user import: %w", err)
	}
	return nil
}
