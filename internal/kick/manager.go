package kick

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"streampoint.farmer/internal/lease"
	"streampoint.farmer/internal/rewards"
)

const MaxWatchedChannels = 1

type LogEntry struct {
	Time    time.Time `json:"time"`
	Message string    `json:"message"`
}
type Channel struct {
	ChannelID  string  `json:"channel_id"`
	Paused     bool    `json:"paused"`
	Gain       *int64  `json:"gain"`
	LastKnown  bool    `json:"last_known"`
	Login      string  `json:"login"`
	IsOnline   *bool   `json:"is_online"`
	Eligible   *bool   `json:"eligible"`
	Viewers    *uint64 `json:"viewer_count"`
	IsWatching bool    `json:"is_watching"`
	Balance    *int64  `json:"balance"`
	VerifiedAt *int64  `json:"verified_at"`
}
type Info struct {
	ActiveChannels   []string           `json:"active_channels"`
	PausedChannels   []string           `json:"paused_channels"`
	Channels         []Channel          `json:"channels"`
	LogEntries       []LogEntry         `json:"log_entries"`
	ID               string             `json:"id"`
	Login            string             `json:"login"`
	Platform         string             `json:"platform"`
	PreferredChannel string             `json:"preferred_channel,omitempty"`
	Status           string             `json:"status"`
	Error            string             `json:"error,omitempty"`
	Channel          string             `json:"channel"`
	ObservedGain     int64              `json:"observed_gain"`
	Balances         map[string]Balance `json:"balances"`
	Logs             []string           `json:"logs"`
}
type Balance struct {
	Points     int64 `json:"points"`
	VerifiedAt int64 `json:"verifiedAt"`
}
type account struct {
	op           sync.Mutex
	mu           sync.Mutex
	credentials  credentials
	info         Info
	worker       *process
	removed      bool
	wanted       bool
	gains        map[string]int64
	lastBalances map[string]Balance
	channelIDs   map[string]string
	observations map[string]channelEvent
	generation   uint64
}
type Manager struct {
	Rewards     *rewards.Store
	closing     atomic.Bool
	mu          sync.Mutex
	dir, binary string
	settings    Settings
	accounts    map[string]*account
}

func New(dir, binary string) (*Manager, error) {
	m := &Manager{dir: dir, binary: binary, settings: defaults(), accounts: map[string]*account{}}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "shared.json"))
	if err == nil {
		if err = json.Unmarshal(data, &m.settings); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if err = m.settings.validate(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !numeric.MatchString(entry.Name()) {
			continue
		}
		var c credentials
		data, err := os.ReadFile(filepath.Join(dir, entry.Name(), "config.json"))
		if err != nil {
			return nil, err
		}
		if json.Unmarshal(data, &c) != nil || c.ID != entry.Name() || c.Login == "" {
			return nil, errors.New("invalid Kick account store")
		}
		if c.Token, err = cleanToken(c.Token); err != nil {
			return nil, err
		}
		m.accounts[c.ID] = newAccount(c)
	}
	return m, nil
}
func newAccount(c credentials) *account {
	return &account{credentials: c, info: Info{ID: c.ID, Login: c.Login, Platform: "kick", Status: "stopped", Balances: map[string]Balance{}}}
}
func (m *Manager) get(id string) (*account, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.accounts[id]
	if a == nil {
		return nil, os.ErrNotExist
	}
	return a, nil
}
func (m *Manager) Settings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.settings
	s.Channels = append([]string{}, s.Channels...)
	return s
}
func (m *Manager) List() []Info {
	m.mu.Lock()
	as := make([]*account, 0, len(m.accounts))
	for _, a := range m.accounts {
		as = append(as, a)
	}
	m.mu.Unlock()
	targets := m.Settings().Channels
	out := make([]Info, 0, len(as))
	for _, a := range as {
		a.mu.Lock()
		i := a.info
		i.PreferredChannel = a.credentials.PreferredChannel
		i.ActiveChannels = append([]string{}, a.info.ActiveChannels...)
		i.PausedChannels = append([]string{}, a.info.PausedChannels...)
		i.LogEntries = append([]LogEntry{}, a.info.LogEntries...)
		i.Channels = make([]Channel, 0, len(targets))
		for _, login := range targets {
			row := Channel{Login: login, ChannelID: a.channelIDs[login]}
			for _, active := range a.info.ActiveChannels {
				if active == login && a.info.Status == "running" {
					row.IsWatching = true
				}
			}
			for _, paused := range a.info.PausedChannels {
				if paused == login {
					row.Paused = true
				}
			}
			if observation, known := a.observations[login]; known {
				live, eligible, viewers := observation.Live, observation.Eligible, observation.Viewers
				row.IsOnline = &live
				row.Eligible = &eligible
				row.Viewers = &viewers
			}
			if gain, known := a.gains[login]; known {
				row.Gain = &gain
			}
			balance, known := a.info.Balances[login]
			if !known {
				balance, known = a.lastBalances[login]
				row.LastKnown = known
			}
			if known {
				row.LastKnown = row.LastKnown || a.info.Status == "stopped" || a.info.Status == "error" || a.info.Status == "reconnect_required"
				row.Balance = &balance.Points
				row.VerifiedAt = &balance.VerifiedAt
			}
			i.Channels = append(i.Channels, row)
		}
		i.Logs = append([]string{}, a.info.Logs...)
		i.Balances = map[string]Balance{}
		for k, v := range a.info.Balances {
			i.Balances[k] = v
		}
		a.mu.Unlock()
		out = append(out, i)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
func (m *Manager) inspect(token string) (credentials, error) {
	token, err := cleanToken(token)
	if err != nil {
		return credentials{}, err
	}
	var mu sync.Mutex
	var identity event
	failed := false
	p, err := launch(m.binary, map[string]any{"action": "inspect", "token": token}, func(e event) {
		mu.Lock()
		defer mu.Unlock()
		if e.Type == "identity" {
			identity = e
		}
		if e.Type == "error" {
			failed = true
		}
	}, func(error) {})
	if err != nil {
		return credentials{}, err
	}
	select {
	case <-p.done:
	case <-time.After(30 * time.Second):
		p.stop()
		return credentials{}, errors.New("Kick verification timed out")
	}
	mu.Lock()
	defer mu.Unlock()
	identity.Login = strings.ToLower(identity.Login)
	if p.err != nil || failed || identity.UserID == 0 || !slug.MatchString(identity.Login) {
		return credentials{}, errors.New("Kick session verification failed; paste a fresh session_token")
	}
	return credentials{ID: strconv.FormatUint(identity.UserID, 10), Login: identity.Login, Token: token}, nil
}
func (m *Manager) Add(token string) (Info, error) {
	c, err := m.inspect(token)
	if err != nil {
		return Info{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closing.Load() {
		return Info{}, errors.New("application closing")
	}
	if m.accounts[c.ID] != nil {
		return Info{}, errors.New("Kick account already exists; reconnect it instead")
	}
	if err = writeJSON(filepath.Join(m.dir, c.ID, "config.json"), c); err != nil {
		return Info{}, err
	}
	a := newAccount(c)
	m.accounts[c.ID] = a
	return a.info, nil
}
func (m *Manager) Reconnect(id, token string) error {
	c, err := m.inspect(token)
	if err != nil {
		return err
	}
	if c.ID != id {
		return errors.New("session belongs to a different Kick account")
	}
	a, err := m.get(id)
	if err != nil {
		return err
	}
	a.op.Lock()
	defer a.op.Unlock()
	if a.removed || m.closing.Load() {
		return os.ErrNotExist
	}
	c.PreferredChannel = a.credentials.PreferredChannel
	if err = writeJSON(filepath.Join(m.dir, id, "config.json"), c); err != nil {
		return err
	}
	m.stop(a)
	a.mu.Lock()
	a.credentials = c
	a.mu.Unlock()
	return m.start(a)
}

// SetPriority prefers a configured stream without changing other accounts or fallbacks.
func (m *Manager) SetPriority(id, channel string) error {
	if channel != "" && !slug.MatchString(channel) {
		return errors.New("invalid Kick channel")
	}
	found := channel == ""
	for _, target := range m.Settings().Channels {
		if target == channel {
			found = true
		}
	}
	if !found {
		return errors.New("priority must be a configured Kick channel")
	}
	a, err := m.get(id)
	if err != nil {
		return err
	}
	a.op.Lock()
	defer a.op.Unlock()
	if a.removed || m.closing.Load() {
		return os.ErrNotExist
	}
	c := a.credentials
	c.PreferredChannel = channel
	if err := writeJSON(filepath.Join(m.dir, id, "config.json"), c); err != nil {
		return err
	}
	a.mu.Lock()
	a.credentials = c
	wanted := a.wanted
	a.mu.Unlock()
	if wanted {
		m.stop(a)
		return m.start(a)
	}
	return nil
}
func (m *Manager) Start(id string) error {
	a, err := m.get(id)
	if err != nil {
		return err
	}
	a.op.Lock()
	defer a.op.Unlock()
	m.stop(a)
	return m.start(a)
}
func (m *Manager) start(a *account) error {
	if m.closing.Load() || a.removed {
		return errors.New("account unavailable")
	}
	s := m.Settings()
	a.mu.Lock()
	a.info.Balances = map[string]Balance{}
	a.observations = map[string]channelEvent{}
	a.info.PausedChannels = nil
	a.wanted = true
	a.info.Error = ""
	a.info.Status = "waiting"
	a.info.Channel = ""
	a.info.ActiveChannels = nil
	a.generation++
	generation := a.generation
	a.mu.Unlock()
	if len(s.Channels) == 0 {
		return nil
	}
	unlock, err := lease.Acquire("kick", a.credentials.ID)
	if err != nil {
		a.mu.Lock()
		a.info.Status = "error"
		a.info.Error = "Kick account is already owned by another streampoint.farmer process"
		a.mu.Unlock()
		return err
	}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(unlock) }
	preferred := ""
	for _, target := range s.Channels {
		if target == a.credentials.PreferredChannel {
			preferred = target
		}
	}
	input := map[string]any{"action": "start", "token": a.credentials.Token, "login": a.credentials.Login, "userId": mustID(a.credentials.ID), "channels": s.Channels, "preferredChannel": preferred, "pointsInterval": s.PointsInterval, "lookupInterval": s.LookupInterval, "noGainSeconds": s.NoGainSeconds}
	a.mu.Lock()
	a.info.Status = "connecting"
	a.mu.Unlock()
	p, err := launch(m.binary, input, func(e event) { m.observe(a, generation, e, s.Channels) }, func(err error) {
		release()
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.generation == generation && a.wanted && a.info.Status != "reconnect_required" && a.info.Status != "error" {
			a.info.Channel = ""
			a.info.ActiveChannels = nil
			a.info.Status = "error"
			a.info.Error = "Kick worker exited; reconnect or start to retry"
		}
	})
	if err != nil {
		release()
		a.mu.Lock()
		a.info.Status = "error"
		a.info.Error = err.Error()
		a.mu.Unlock()
		return err
	}
	a.worker = p
	return nil
}
func mustID(id string) uint64 { n, _ := strconv.ParseUint(id, 10, 64); return n }
func (m *Manager) observe(a *account, generation uint64, e event, targets []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.generation != generation || !a.wanted {
		return
	}
	allowed := false
	for _, target := range targets {
		if e.Channel == target {
			allowed = true
		}
	}
	switch e.Type {
	case "balance":
		if e.ChannelID != nil && *e.ChannelID > 0 {
			if a.channelIDs == nil {
				a.channelIDs = map[string]string{}
			}
			a.channelIDs[e.Channel] = strconv.FormatUint(*e.ChannelID, 10)
		}
		if !allowed || e.Points == nil || *e.Points < 0 || e.VerifiedAt <= 0 || e.VerifiedAt > time.Now().Add(time.Minute).UnixMilli() {
			return
		}
		prior, known := a.info.Balances[e.Channel]
		if known && e.VerifiedAt <= prior.VerifiedAt {
			return
		}
		if a.gains == nil {
			a.gains = map[string]int64{}
		}
		if _, exists := a.gains[e.Channel]; !exists {
			a.gains[e.Channel] = 0
		}
		if known && *e.Points > prior.Points {
			a.gains[e.Channel] += *e.Points - prior.Points
			a.info.ObservedGain += *e.Points - prior.Points
			m.log(a, fmt.Sprintf("%s observed gain +%d (balance %d)", e.Channel, *e.Points-prior.Points, *e.Points))
		}
		a.info.Balances[e.Channel] = Balance{*e.Points, e.VerifiedAt}
		if a.lastBalances == nil {
			a.lastBalances = map[string]Balance{}
		}
		a.lastBalances[e.Channel] = a.info.Balances[e.Channel]
	case "state":
		if a.observations == nil {
			a.observations = map[string]channelEvent{}
		}
		for _, row := range e.Channels {
			for _, target := range targets {
				if row.Channel == target {
					a.observations[target] = row
					if row.ChannelID != nil && *row.ChannelID > 0 {
						if a.channelIDs == nil {
							a.channelIDs = map[string]string{}
						}
						a.channelIDs[target] = strconv.FormatUint(*row.ChannelID, 10)
					}
					break
				}
			}
		}
		oldStatus, oldChannels := a.info.Status, strings.Join(a.info.ActiveChannels, ",")
		a.info.ActiveChannels = []string{}
		observations := e.ActiveChannels
		if observations == nil && e.Channel != "" {
			observations = []activeChannelEvent{{Channel: e.Channel, Tracking: e.Tracking, WatchEvents: e.WatchEvents}}
		}
		seen := map[string]bool{}
		for _, channel := range observations {
			for _, target := range targets {
				if channel.Channel == target && channel.Tracking && channel.WatchEvents > 0 && !seen[target] && len(a.info.ActiveChannels) < MaxWatchedChannels {
					a.info.ActiveChannels = append(a.info.ActiveChannels, target)
					seen[target] = true
				}
			}
		}
		sort.Strings(a.info.ActiveChannels)
		previousPaused := map[string]bool{}
		for _, channel := range a.info.PausedChannels {
			previousPaused[channel] = true
		}
		a.info.PausedChannels = []string{}
		for _, channel := range e.PausedChannels {
			for _, target := range targets {
				if channel == target {
					a.info.PausedChannels = append(a.info.PausedChannels, channel)
					if !previousPaused[channel] {
						m.log(a, "paused "+channel+" (no confirmed gain for 30 minutes)")
					}
					break
				}
			}
		}
		a.info.Channel = ""
		switch e.Status {
		case "paused", "waiting":
			a.info.Status = e.Status
			a.info.ActiveChannels = nil
		case "running":
			a.info.Status = "connecting"
			if len(a.info.ActiveChannels) > 0 {
				a.info.Status = "running"
				a.info.Channel = a.info.ActiveChannels[0]
			}
		}
		if oldStatus != a.info.Status || oldChannels != strings.Join(a.info.ActiveChannels, ",") {
			m.log(a, a.info.Status+" "+strings.Join(a.info.ActiveChannels, ", "))
		}

	case "error":
		a.info.Status = "error"
		if e.Kind == "unauthorized" {
			a.info.Status = "reconnect_required"
		}
		a.info.Error = "Kick worker reported " + safeKind(e.Kind)
		m.log(a, a.info.Error)
		a.info.Channel = ""
		a.info.ActiveChannels = nil
	}
}
func safeKind(kind string) string {
	switch kind {
	case "unauthorized", "connection", "http", "platform-response", "identity-or-input":
		return kind
	default:
		return "an error"
	}
}
func (m *Manager) stop(a *account) {
	a.mu.Lock()
	a.wanted = false
	a.generation++
	a.info.Status = "stopped"
	a.observations = nil
	a.info.Channel = ""
	a.info.ActiveChannels = nil
	a.mu.Unlock()
	if a.worker != nil {
		a.worker.stop()
		a.worker = nil
	}
}
func (m *Manager) Stop(id string) error {
	a, err := m.get(id)
	if err != nil {
		return err
	}
	a.op.Lock()
	defer a.op.Unlock()
	m.stop(a)
	return nil
}
func (m *Manager) Remove(id string) error {
	if m.Rewards != nil {
		if err := m.Rewards.Disable("kick", id); err != nil {
			return err
		}
	}
	a, err := m.get(id)
	if err != nil {
		return err
	}
	a.op.Lock()
	defer a.op.Unlock()
	m.stop(a)
	if err = os.RemoveAll(filepath.Join(m.dir, id)); err != nil {
		return err
	}
	m.mu.Lock()
	a.removed = true
	delete(m.accounts, id)
	m.mu.Unlock()
	return nil
}
func (m *Manager) Update(s Settings) error {
	if err := s.validate(); err != nil {
		return err
	}
	m.mu.Lock()
	if err := writeJSON(filepath.Join(m.dir, "shared.json"), s); err != nil {
		m.mu.Unlock()
		return err
	}
	s.Channels = append([]string{}, s.Channels...)
	m.settings = s
	ids := []string{}
	for id := range m.accounts {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	for _, id := range ids {
		a, err := m.get(id)
		if err != nil {
			continue
		}
		a.op.Lock()
		a.mu.Lock()
		wanted := a.wanted
		a.mu.Unlock()
		if wanted {
			m.stop(a)
			err = m.start(a)
		}
		a.op.Unlock()
		if err != nil {
			return fmt.Errorf("settings saved; account %s: %w", id, err)
		}
	}
	return nil
}
func (m *Manager) StartAll() {
	for _, a := range m.List() {
		id := a.ID
		go func() { _ = m.Start(id) }()
	}
}
func (m *Manager) Close() {
	m.closing.Store(true)
	for _, a := range m.List() {
		_ = m.Stop(a.ID)
	}
}

// Called with the account data lock held; write only validated observations.
func (m *Manager) log(a *account, message string) {
	now := time.Now().UTC()
	line := now.Format(time.RFC3339) + " " + message
	a.info.LogEntries = append(a.info.LogEntries, LogEntry{Time: now, Message: message})
	if len(a.info.LogEntries) > 50 {
		a.info.LogEntries = a.info.LogEntries[len(a.info.LogEntries)-50:]
	}
	a.info.Logs = append(a.info.Logs, line)
	if len(a.info.Logs) > 50 {
		a.info.Logs = a.info.Logs[len(a.info.Logs)-50:]
	}
	directory := filepath.Join(m.dir, a.info.ID, "logs")
	if os.MkdirAll(directory, 0700) != nil {
		return
	}
	file, err := os.OpenFile(filepath.Join(directory, time.Now().UTC().Format("2006-01-02")+".log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return
	}
	defer file.Close()
	_, _ = fmt.Fprintln(file, line)
}
