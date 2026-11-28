package profiles

import (
	"fmt"
	"streampoint.farmer/internal/kick"
	"os"
	"path/filepath"
	"testing"
	"time"

	"streampoint.farmer/internal/config"
	"streampoint.farmer/internal/farmer"
)

func TestOverviewDoesNotBlockOtherProfilesOrInventZeroForBusyAccounts(t *testing.T) {
	m := testManager(t)
	for i := 1; i <= 4; i++ {
		id := fmt.Sprint(i)
		cfg, err := config.Load(filepath.Join(m.dir, id, "config.json"))
		if err != nil {
			t.Fatal(err)
		}
		cfg.UseShared(m.Shared)
		m.accounts[id] = &profile{cfg: cfg, farmer: farmer.New(cfg, "test"), info: Info{ID: id, Login: "user" + id, Status: "running"}}
	}
	busy := m.accounts["2"]
	busy.op.Lock()
	defer busy.op.Unlock()
	broken := m.accounts["4"]
	broken.state("reconnect_required", fmt.Errorf("login expired"))
	done := make(chan Overview, 1)
	go func() { done <- m.Overview() }()
	var snapshot Overview
	select {
	case snapshot = <-done:
	case <-time.After(time.Second):
		t.Fatal("overview waited for a busy profile")
	}
	if snapshot.TotalProfiles != 4 || snapshot.RunningProfiles != 3 || snapshot.UpdatingProfiles != 1 {
		t.Fatal("profile counts are incorrect", snapshot)
	}
	for _, row := range snapshot.Profiles {
		switch row.ID {
		case "2":
			if !row.Updating || row.Earned != nil || row.DataAvailable {
				t.Fatal("busy account was shown as zero or stopped", row)
			}
		case "4":
			if row.Status != "reconnect_required" || row.Error != "login expired" || row.Earned != nil {
				t.Fatal("failed account disappeared or showed fabricated earnings", row)
			}
		default:
			if !row.DataAvailable || row.Earned == nil || *row.Earned != 0 || len(row.Streams) != 0 {
				t.Fatal("healthy account was hidden by another account's state", row)
			}
		}
	}
	if m.TryWithFarmer("2", func(*farmer.Farmer) { t.Fatal("busy account callback ran") }) {
		t.Fatal("terminal redraw blocked or acquired a busy account")
	}
}

func TestOverviewPreservesLastKnownMetricsWithoutStaleTrackers(t *testing.T) {
	m := testManager(t)
	m.Shared.AddChannel("target")
	cfg, err := config.Load(filepath.Join(m.dir, "1", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.UseShared(m.Shared)
	gain, balance, at := int64(10), int64(0), time.Now().UnixMilli()
	earned := 10
	p := &profile{cfg: cfg, info: Info{ID: "1", Login: "fixture", Status: "stopped"}, overview: &OverviewProfile{Channels: []farmer.PointsChannel{{Login: "target", Gain: &gain, Balance: &balance, VerifiedAt: &at}}, Earned: &earned, DataAvailable: true, Streams: []farmer.ActiveStream{{Login: "target"}}}}
	m.accounts["1"] = p
	p.op.Lock()
	row := m.Overview().Profiles[0]
	p.op.Unlock()
	if !row.Updating || !row.LastKnown || len(row.Streams) != 0 || *row.Channels[0].Balance != 0 || !row.Channels[0].LastKnown {
		t.Fatal("busy snapshot lost metrics or retained tracking", row)
	}
	*row.Channels[0].Balance = 999
	*row.Earned = 999
	fresh := m.Overview().Profiles[0]
	if *fresh.Channels[0].Balance != 0 || *fresh.Earned != 10 {
		t.Fatal("caller corrupted cached snapshot")
	}
	p.info.Status = "running"
	p.farmer = farmer.New(cfg, "test")
	defer p.farmer.Stop()
	fresh = m.Overview().Profiles[0]
	if fresh.LastKnown || *fresh.Earned != 0 || fresh.Channels[0].Balance != nil {
		t.Fatal("new worker inherited stale session", fresh)
	}
}

func TestKickOverviewRespectsSingleStreamLimit(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	m := testManager(t)
	dir := filepath.Join(t.TempDir(), "kick")
	if err := os.MkdirAll(filepath.Join(dir, "1"), 0700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "1", "config.json"), []byte(`{"id":"1","login":"fixture","session_token":"fixture-only"}`), 0600)
	helper := filepath.Join(t.TempDir(), "helper")
	os.WriteFile(helper, []byte("#!/bin/sh\nread -r request\nprintf '%s\\n' '{\"type\":\"state\",\"status\":\"running\",\"activeChannels\":[{\"channel\":\"surskity\",\"tracking\":true,\"watchEvents\":1},{\"channel\":\"yoda\",\"tracking\":true,\"watchEvents\":1},{\"channel\":\"daniels\",\"tracking\":true,\"watchEvents\":1}]}'\n/bin/cat >/dev/null\n"), 0700)
	var err error
	m.Kick, err = kick.New(dir, helper)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Kick.Close()
	settings := m.Kick.Settings()
	settings.Channels = []string{"surskity", "yoda", "daniels"}
	if err = m.Kick.Update(settings); err != nil {
		t.Fatal(err)
	}
	if err = m.Kick.Start("1"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for m.Overview().ActiveStreams != 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	snapshot := m.Overview()
	if snapshot.ActiveStreams != 1 || len(snapshot.Profiles[0].Streams) != 1 {
		t.Fatal("overview exceeded Kick stream limit", snapshot)
	}
}
