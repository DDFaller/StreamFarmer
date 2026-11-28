package kick

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func helper(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "worker")
	script := `#!/usr/bin/python3
import sys,json
request=json.loads(sys.stdin.readline())
def emit(value): print(json.dumps(value),flush=True)
if request['token']=='bad':
 emit({'type':'error','kind':'unauthorized'});sys.exit(1)
identity=2 if request['token']=='other' else 1
emit({'type':'identity','userId':identity,'login':'fixture'})
if request['action']=='inspect': sys.exit(0)
emit({'type':'state','status':'running','channel':request['channels'][0],'watchEvents':1,'tracking':True})
for line in sys.stdin: pass
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}
func setup(t *testing.T) *Manager {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	m, err := New(t.TempDir(), helper(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}
func TestVerifiedAccountsLifecycleAndLease(t *testing.T) {
	m := setup(t)
	if _, err := m.Add("bad"); err == nil {
		t.Fatal("invalid session accepted")
	}
	info, err := m.Add("secret")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Add("secret"); err == nil {
		t.Fatal("duplicate accepted")
	}
	if err = m.Reconnect(info.ID, "other"); err == nil {
		t.Fatal("changed identity accepted")
	}
	if err = m.Start(info.ID); err != nil {
		t.Fatal(err)
	}
	if m.List()[0].Status != "waiting" {
		t.Fatal("empty targets must wait")
	}
	s := m.Settings()
	s.Channels = []string{"fixture"}
	if err = m.Update(s); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for m.List()[0].Status != "running" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond * 10)
	}
	if m.List()[0].Channel != "fixture" {
		t.Fatal("worker observation missing")
	}
	other, err := New(m.dir, m.binary)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err = other.Start(info.ID); err == nil {
		t.Fatal("duplicate process owner accepted")
	}
	if err = m.Stop(info.ID); err != nil {
		t.Fatal(err)
	}
	if err = other.Start(info.ID); err != nil {
		t.Fatal("lease not released after exit", err)
	}
	if strings.Contains(other.List()[0].Error, "secret") {
		t.Fatal("credential leaked")
	}
	if err = other.Stop(info.ID); err != nil {
		t.Fatal(err)
	}
	if err = m.Remove(info.ID); err != nil {
		t.Fatal(err)
	}
	if len(m.List()) != 0 {
		t.Fatal("account not removed")
	}
}
func TestFreshBalancesAndActualWatchEvents(t *testing.T) {
	m := setup(t)
	a := newAccount(credentials{ID: "1", Login: "fixture"})
	a.wanted = true
	a.generation = 3
	now := time.Now().UnixMilli() - 1000
	observe := func(points int64, at int64) {
		m.observe(a, 3, event{Type: "balance", Channel: "fixture", Points: &points, VerifiedAt: at}, []string{"fixture"})
	}
	observe(100, now)
	observe(110, now+1)
	observe(900, now)
	observe(900, now+1)
	observe(20, now+2)
	observe(25, now+3)
	if a.info.ObservedGain != 15 {
		t.Fatal("incorrect observed gain", a.info)
	}
	m.observe(a, 2, event{Type: "state", Status: "running", Channel: "fixture", WatchEvents: 1, Tracking: true}, []string{"fixture"})
	if a.info.Channel != "" {
		t.Fatal("stale worker changed state")
	}
	m.observe(a, 3, event{Type: "state", Status: "running", Channel: "fixture"}, []string{"fixture"})
	if a.info.Status != "connecting" || a.info.Channel != "" {
		t.Fatal("selection counted as tracking")
	}
	m.observe(a, 3, event{Type: "state", Status: "running", Channel: "fixture", WatchEvents: 1, Tracking: true}, []string{"fixture"})
	if a.info.Status != "running" {
		t.Fatal("tracking not shown")
	}
	m.observe(a, 3, event{Type: "state", Status: "paused"}, nil)
	if a.info.Channel != "" || a.info.Status != "paused" {
		t.Fatal("pause retained active stream")
	}
}
func TestSettingsIsolationAndValidation(t *testing.T) {
	m := setup(t)
	s := m.Settings()
	s.Channels = []string{"one", "one"}
	if m.Update(s) == nil {
		t.Fatal("duplicate target accepted")
	}
	s.Channels = []string{"valid"}
	if err := m.Update(s); err != nil {
		t.Fatal(err)
	}
	s.Channels[0] = "mutated"
	if m.Settings().Channels[0] != "valid" {
		t.Fatal("settings alias caller memory")
	}
}

func TestWorkersRunInParallelAndStopIndependently(t *testing.T) {
	m := setup(t)
	first, err := m.Add("secret")
	if err != nil {
		t.Fatal(err)
	}
	second, err := m.Add("other")
	if err != nil {
		t.Fatal(err)
	}
	settings := m.Settings()
	settings.Channels = []string{"fixture"}
	if err = m.Update(settings); err != nil {
		t.Fatal(err)
	}
	m.StartAll()
	deadline := time.Now().Add(3 * time.Second)
	running := func() int {
		n := 0
		for _, info := range m.List() {
			if info.Status == "running" {
				n++
			}
		}
		return n
	}
	for running() != 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if running() != 2 {
		t.Fatal("accounts did not run in parallel", m.List())
	}
	if err = m.Stop(first.ID); err != nil {
		t.Fatal(err)
	}
	if running() != 1 {
		t.Fatal("stopping one account affected the other")
	}
	for _, info := range m.List() {
		if info.ID == second.ID && info.Channel != "fixture" {
			t.Fatal("second tracker stopped")
		}
	}
}

func TestDisplaySnapshotsUseValidatedObservationsAndStructuredLogs(t *testing.T) {
	m := setup(t)
	settings := m.Settings()
	settings.Channels = []string{"fixture", "unknown"}
	if err := m.Update(settings); err != nil {
		t.Fatal(err)
	}
	a := newAccount(credentials{ID: "1", Login: "fixture"})
	a.wanted = true
	a.generation = 1
	m.accounts["1"] = a
	initial := m.List()[0]
	if initial.Channels[0].IsOnline != nil || initial.Channels[0].Balance != nil {
		t.Fatal("unknown information invented")
	}
	m.observe(a, 1, event{Type: "state", Status: "running", Channel: "fixture", WatchEvents: 1, Tracking: true, Channels: []channelEvent{{Channel: "fixture", Live: true, Eligible: true, Viewers: 123}, {Channel: "unconfigured", Live: true}}}, settings.Channels)
	now := time.Now().UnixMilli() - 10
	for index, points := range []int64{0, 10} {
		value := points
		m.observe(a, 1, event{Type: "balance", Channel: "fixture", Points: &value, VerifiedAt: now + int64(index)}, settings.Channels)
	}
	snapshot := m.List()[0]
	if len(snapshot.Channels) != 2 || snapshot.Channels[1].IsOnline != nil || !snapshot.Channels[0].IsWatching || *snapshot.Channels[0].Balance != 10 {
		t.Fatal("incorrect display snapshot", snapshot)
	}
	entry := snapshot.LogEntries[len(snapshot.LogEntries)-1]
	if entry.Message != "fixture observed gain +10 (balance 10)" || entry.Time.IsZero() {
		t.Fatal("structured log missing", entry)
	}
	*snapshot.Channels[0].IsOnline = false
	*snapshot.Channels[0].Balance = 900
	snapshot.LogEntries[0].Message = "changed"
	fresh := m.List()[0]
	if !*fresh.Channels[0].IsOnline || *fresh.Channels[0].Balance != 10 || fresh.LogEntries[0].Message == "changed" {
		t.Fatal("display snapshot aliases worker state")
	}
	m.observe(a, 0, event{Type: "state", Channels: []channelEvent{{Channel: "fixture", Live: false}}}, settings.Channels)
	if !*m.List()[0].Channels[0].IsOnline {
		t.Fatal("stale worker changed display")
	}
	m.stop(a)
	if m.List()[0].Channels[0].IsOnline != nil || m.List()[0].Channels[0].IsWatching {
		t.Fatal("stopped account retains live tracking")
	}
}

func TestPerStreamerGainAndLastKnownBalances(t *testing.T) {
	m := setup(t)
	s := m.Settings()
	s.Channels = []string{"one", "two"}
	if err := m.Update(s); err != nil {
		t.Fatal(err)
	}
	a := newAccount(credentials{ID: "1", Login: "fixture"})
	a.wanted = true
	a.generation = 1
	m.accounts["1"] = a
	at := time.Now().UnixMilli() - 100
	observe := func(channel string, points int64, timestamp int64) {
		m.observe(a, 1, event{Type: "balance", Channel: channel, Points: &points, VerifiedAt: timestamp}, s.Channels)
	}
	observe("one", 100, at)
	observe("two", 0, at)
	observe("one", 110, at+1)
	observe("two", 5, at+1)
	observe("one", 200, at)
	observe("one", 20, at+2)
	observe("one", 22, at+3)
	rows := m.List()[0].Channels
	if *rows[0].Gain != 12 || *rows[1].Gain != 5 || *rows[0].Balance != 22 || *rows[1].Balance != 5 {
		t.Fatal("streamer gains merged or stale sample counted", rows)
	}
	m.stop(a)
	rows = m.List()[0].Channels
	if !rows[0].LastKnown || *rows[0].Balance != 22 || *rows[0].Gain != 12 {
		t.Fatal("stopping erased last known metrics")
	}
	a.info.Balances = map[string]Balance{}
	a.wanted = true
	a.generation = 1
	observe("one", 100, at+4)
	if *m.List()[0].Channels[0].Gain != 12 {
		t.Fatal("restart counted offline balance movement")
	}
}

func TestSingleConfirmedStreamAndIndependentPause(t *testing.T) {
	m := setup(t)
	settings := m.Settings()
	settings.Channels = []string{"surskity", "yoda", "daniels", "fourth"}
	if err := m.Update(settings); err != nil {
		t.Fatal(err)
	}
	a := newAccount(credentials{ID: "1", Login: "fixture"})
	a.wanted = true
	a.generation = 1
	m.accounts["1"] = a
	observations := []activeChannelEvent{{Channel: "surskity", Tracking: true, WatchEvents: 1}, {Channel: "yoda", Tracking: false, WatchEvents: 10}, {Channel: "daniels", Tracking: true, WatchEvents: 2}}
	m.observe(a, 1, event{Type: "state", Status: "running", ActiveChannels: observations}, settings.Channels)
	if len(m.List()[0].ActiveChannels) != 1 {
		t.Fatal("unconfirmed tracker counted")
	}
	observations[1].Tracking = true
	observations = append(observations, activeChannelEvent{Channel: "fourth", Tracking: true, WatchEvents: 1})
	m.observe(a, 1, event{Type: "state", Status: "running", ActiveChannels: observations}, settings.Channels)
	info := m.List()[0]
	if len(info.ActiveChannels) != 1 {
		t.Fatal("single-stream cap not applied", info)
	}
	watching := 0
	for _, channel := range info.Channels {
		if channel.IsWatching {
			watching++
		}
	}
	if watching != 1 {
		t.Fatal("channel snapshot omitted trackers")
	}
	m.observe(a, 1, event{Type: "state", Status: "running", ActiveChannels: observations[:1], PausedChannels: []string{"yoda"}}, settings.Channels)
	info = m.List()[0]
	if info.Status != "running" || len(info.ActiveChannels) != 1 || !info.Channels[1].Paused {
		t.Fatal("one stalled channel paused healthy account", info)
	}
	m.observe(a, 0, event{Type: "state", Status: "running", ActiveChannels: observations}, settings.Channels)
	if len(m.List()[0].ActiveChannels) != 1 {
		t.Fatal("stale worker restored trackers")
	}
	m.stop(a)
	if len(m.List()[0].ActiveChannels) != 0 {
		t.Fatal("stopped trackers retained")
	}
}

func TestPriorityPersistsAndValidates(t *testing.T) {
	m := setup(t)
	info, err := m.Add("secret")
	if err != nil {
		t.Fatal(err)
	}
	s := m.Settings()
	s.Channels = []string{"axt", "other"}
	if err := m.Update(s); err != nil {
		t.Fatal(err)
	}
	if err := m.SetPriority(info.ID, "unconfigured"); err == nil {
		t.Fatal("unconfigured priority accepted")
	}
	if err := m.SetPriority(info.ID, "axt"); err != nil {
		t.Fatal(err)
	}
	if err := m.Reconnect(info.ID, "secret"); err != nil {
		t.Fatal(err)
	}
	restored, err := New(m.dir, m.binary)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if restored.List()[0].PreferredChannel != "axt" {
		t.Fatal("priority lost after reconnect or reload")
	}
	if err := m.SetPriority(info.ID, ""); err != nil {
		t.Fatal(err)
	}
	if m.List()[0].PreferredChannel != "" {
		t.Fatal("priority not cleared")
	}
}
