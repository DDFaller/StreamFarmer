// Package profiles coordinates independent Twitch farmers and shared preferences.
package profiles

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"streampoint.farmer/internal/config"
	"streampoint.farmer/internal/farmer"
	"streampoint.farmer/internal/kick"
	"streampoint.farmer/internal/lease"
	"streampoint.farmer/internal/rewards"
	"streampoint.farmer/internal/twitch"
)

var accountID = regexp.MustCompile(`^[0-9]+$`)

// Info deliberately contains no credentials.
type Info struct {
	Platform string `json:"platform"`
	ID       string `json:"id"`
	Login    string `json:"login"`
	Status   string `json:"status"`
	Error    string `json:"error,omitempty"`
}

type profile struct {
	overview *OverviewProfile // guarded by mu; last display snapshot, never tracker state
	op       sync.Mutex       // serializes lifecycle and requests against this farmer
	mu       sync.RWMutex
	info     Info
	cfg      *config.Config
	farmer   *farmer.Farmer
	release  func()
	removed  bool
}

type Manager struct {
	Rewards      *rewards.Store
	rewardMu     sync.Mutex
	rewardBusy   map[string]bool
	aux          sync.WaitGroup
	Kick         *kick.Manager
	Shared       *config.Config
	dir, version string
	mu           sync.RWMutex
	accounts     map[string]*profile
	edits        sync.Mutex
	closing      atomic.Bool
	validate     func(string) (*twitch.TokenInfo, error)
}

func New(dir, version string) (*Manager, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	shared, err := config.Load(filepath.Join(root, "shared.json"))
	if err != nil {
		return nil, err
	}
	if shared.GetTVClientMode() {
		return nil, errors.New("profile mode requires Android browser login, not tv_client_mode")
	}
	m := &Manager{Shared: shared, dir: root, version: version, accounts: make(map[string]*profile), validate: twitch.ValidateToken}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !accountID.MatchString(entry.Name()) {
			continue
		}
		cfg, err := config.Read(filepath.Join(root, entry.Name(), "config.json"))
		if err != nil {
			m.accounts[entry.Name()] = &profile{info: Info{ID: entry.Name(), Login: entry.Name(), Status: "error", Error: fmt.Sprintf("account config cannot be read: %v", err)}}
			continue
		}
		cfg.UseShared(shared)
		login := cfg.GetAccountLogin()
		if login == "" {
			login = entry.Name()
		}
		m.accounts[entry.Name()] = &profile{cfg: cfg, info: Info{ID: entry.Name(), Login: login, Status: "stopped"}}
	}
	return m, nil
}

func (m *Manager) snapshot() []*profile {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*profile, 0, len(m.accounts))
	for _, p := range m.accounts {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].info.ID < out[j].info.ID })
	return out
}

func (m *Manager) List() []Info {
	out := make([]Info, 0)
	for _, p := range m.snapshot() {
		p.mu.RLock()
		info := p.info
		info.Platform = "twitch"
		out = append(out, info)
		p.mu.RUnlock()
	}
	return out
}
func (m *Manager) get(id string) (*profile, error) {
	m.mu.RLock()
	p := m.accounts[id]
	m.mu.RUnlock()
	if p == nil {
		return nil, os.ErrNotExist
	}
	return p, nil
}
func (p *profile) state(status string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.info.Status = status
	p.info.Error = ""
	if err != nil {
		p.info.Error = err.Error()
	}
}

func (m *Manager) identity(input string) (string, *twitch.TokenInfo, error) {
	token := twitch.ExtractAccessToken(input)
	if token == "" {
		return "", nil, errors.New("paste a Twitch login URL or token")
	}
	info, err := m.validate(token)
	if err != nil {
		return "", nil, err
	}
	if !accountID.MatchString(info.UserID) || info.Login == "" {
		return "", nil, errors.New("Twitch returned no account identity")
	}
	// ponytail: Android tokens only; make client identity per-account before supporting mixed clients.
	if info.ClientID != twitch.ClientAndroid.ClientID {
		return "", nil, errors.New("this token cannot farm with the supported client; use the dashboard login link")
	}
	return token, info, nil
}

// Add validates before saving. The Twitch user ID prevents duplicate accounts.
func (m *Manager) Add(input string) (Info, error) {
	token, identity, err := m.identity(input)
	if err != nil {
		return Info{}, err
	}
	m.edits.Lock()
	defer m.edits.Unlock()
	if m.closing.Load() {
		return Info{}, errors.New("application is shutting down")
	}
	if _, err := m.get(identity.UserID); err == nil {
		return Info{}, errors.New("account already exists; use Reconnect")
	}
	dir := filepath.Join(m.dir, identity.UserID)
	if err := os.Mkdir(dir, 0700); err != nil {
		return Info{}, err
	}
	saved := false
	defer func() {
		if !saved {
			_ = os.RemoveAll(dir)
		}
	}()
	cfg, err := config.Load(filepath.Join(dir, "config.json"))
	if err != nil {
		return Info{}, err
	}
	cfg.UseShared(m.Shared)
	cfg.SetAuthToken(token)
	cfg.SetAccountLogin(identity.Login)
	if err := cfg.Save(); err != nil {
		return Info{}, err
	}
	p := &profile{cfg: cfg, info: Info{ID: identity.UserID, Login: identity.Login, Status: "stopped"}}
	m.mu.Lock()
	m.accounts[identity.UserID] = p
	m.mu.Unlock()
	saved = true
	return p.info, nil
}

// Import copies the original config and received-drop history; it never edits them.
func (m *Manager) Import(path string) error {
	m.edits.Lock()
	defer m.edits.Unlock()
	if len(m.List()) != 0 {
		return errors.New("import requires an empty profiles directory")
	}
	source, err := config.Read(path)
	if err != nil {
		return err
	}
	if source.GetTVClientMode() {
		return errors.New("reconnect using Android browser login before importing")
	}
	_, identity, err := m.identity(source.GetAuthToken())
	if err != nil {
		return err
	}
	temp, err := os.MkdirTemp(m.dir, ".import-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	cfg, err := source.Clone(filepath.Join(temp, "config.json"))
	if err != nil {
		return err
	}
	cfg.UseShared(m.Shared)
	cfg.SetAccountLogin(identity.Login)
	if err := cfg.Save(); err != nil {
		return err
	}
	// Legacy default launches put history in ./config even when config.json is in CWD.
	for _, history := range []string{filepath.Join(filepath.Dir(path), "claimed-history.jsonl"), filepath.Join(filepath.Dir(path), "config", "claimed-history.jsonl")} {
		data, err := os.ReadFile(history)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(temp, "claimed-history.jsonl"), data, 0600); err != nil {
			return err
		}
		break
	}
	if err := m.Shared.Update(func(next *config.Config) error {
		if err := next.CopyPreferencesFrom(source); err != nil {
			return err
		}
		next.WebPort = source.GetWebPort()
		next.WebBind = source.GetWebBind()
		return nil
	}); err != nil {
		return err
	}
	dest := filepath.Join(m.dir, identity.UserID)
	if err := os.Rename(temp, dest); err != nil {
		return err
	}
	cfg, err = config.Read(filepath.Join(dest, "config.json"))
	if err != nil {
		return err
	}
	cfg.UseShared(m.Shared)
	m.mu.Lock()
	m.accounts[identity.UserID] = &profile{cfg: cfg, info: Info{ID: identity.UserID, Login: identity.Login, Status: "stopped"}}
	m.mu.Unlock()
	return nil
}

func (m *Manager) Start(id string) error {
	p, err := m.get(id)
	if err != nil {
		return err
	}
	p.op.Lock()
	defer p.op.Unlock()
	if p.removed || m.closing.Load() {
		return errors.New("account is unavailable")
	}
	if p.farmer != nil {
		return nil
	}
	if p.cfg == nil {
		return errors.New("account config cannot be read; repair its config.json or remove and add the account again")
	}
	release, err := lease.Acquire("twitch", id)
	if err != nil {
		p.state("error", err)
		return err
	}
	acquired := true
	defer func() {
		if acquired {
			release()
		}
	}()
	p.state("starting", nil)
	_, identity, err := m.identity(p.cfg.GetAuthToken())
	if err == nil && identity.UserID != id {
		err = errors.New("saved credentials belong to a different Twitch account")
	}
	if err != nil {
		status := "error"
		if errors.Is(err, twitch.ErrInvalidToken) {
			status = "reconnect_required"
		}
		p.state(status, err)
		return err
	}
	if p.cfg.GetAccountLogin() != identity.Login {
		if err := p.cfg.Update(func(next *config.Config) error { next.SetAccountLogin(identity.Login); return nil }); err != nil {
			p.state("error", err)
			return err
		}
	}
	p.mu.Lock()
	p.info.Login = identity.Login
	p.mu.Unlock()
	f := farmer.New(p.cfg, m.version)
	if err := f.Start(); err != nil {
		f.Stop()
		p.state("error", err)
		return err
	}
	if m.closing.Load() {
		f.Stop()
		p.state("stopped", nil)
		return nil
	}
	p.farmer = f
	p.release = release
	acquired = false
	p.state("running", nil)
	return nil
}
func (m *Manager) Stop(id string) error {
	p, err := m.get(id)
	if err != nil {
		return err
	}
	p.op.Lock()
	defer p.op.Unlock()
	if p.farmer != nil {
		p.farmer.Stop()
		p.farmer = nil
		if p.release != nil {
			p.release()
			p.release = nil
		}
	}
	p.state("stopped", nil)
	return nil
}
func (m *Manager) Reconnect(id, input string) error {
	token, identity, err := m.identity(input)
	if err != nil {
		return err
	}
	if identity.UserID != id {
		return errors.New("login belongs to another Twitch account; switch accounts in Twitch and try again")
	}
	p, err := m.get(id)
	if err != nil {
		return err
	}
	p.op.Lock()
	if p.removed {
		p.op.Unlock()
		return os.ErrNotExist
	}
	if p.cfg == nil {
		p.op.Unlock()
		return errors.New("account config cannot be read; repair its config.json or remove and add the account again")
	}
	if err := p.cfg.Update(func(next *config.Config) error {
		next.SetAuthToken(token)
		next.SetAccountLogin(identity.Login)
		return nil
	}); err != nil {
		p.op.Unlock()
		return err
	}
	if p.farmer != nil {
		p.farmer.Stop()
		p.farmer = nil
		if p.release != nil {
			p.release()
			p.release = nil
		}
	}
	p.mu.Lock()
	p.info.Login = identity.Login
	p.mu.Unlock()
	p.op.Unlock()
	return m.Start(id)
}
func (m *Manager) Remove(id string) error {
	if m.Rewards != nil {
		if err := m.Rewards.Disable("twitch", id); err != nil {
			return err
		}
	}
	m.edits.Lock()
	defer m.edits.Unlock()
	p, err := m.get(id)
	if err != nil {
		return err
	}
	p.op.Lock()
	defer p.op.Unlock()
	if p.farmer != nil {
		p.farmer.Stop()
		p.farmer = nil
		if p.release != nil {
			p.release()
			p.release = nil
		}
	}
	p.state("stopped", nil)
	if err := os.RemoveAll(filepath.Join(m.dir, id)); err != nil {
		return err
	}
	p.removed = true
	m.mu.Lock()
	delete(m.accounts, id)
	m.mu.Unlock()
	return nil
}

// WithFarmer keeps lifecycle changes from invalidating an in-flight request.
func (m *Manager) WithFarmer(id string, fn func(*farmer.Farmer)) error {
	p, err := m.get(id)
	if err != nil {
		return err
	}
	p.op.Lock()
	defer p.op.Unlock()
	if p.removed {
		return os.ErrNotExist
	}
	if p.farmer == nil {
		return errors.New("account is stopped; start it or reconnect")
	}
	fn(p.farmer)
	return nil
}

func (m *Manager) ResolveChannel(login string) (*twitch.ChannelInfo, error) {
	var last error = errors.New("add a Twitch account before adding channels")
	for _, p := range m.snapshot() {
		if p.cfg == nil {
			continue
		}
		info, err := twitch.NewGQLClient(p.cfg.GetAuthToken()).GetChannelInfo(strings.ToLower(strings.TrimSpace(login)))
		if err == nil {
			return info, nil
		}
		last = err
	}
	return nil, last
}

// Sync applies committed shared choices independently; failed accounts remain visible.
func (m *Manager) Sync() map[string]string {
	failures := make(map[string]string)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, p := range m.snapshot() {
		wg.Add(1)
		go func(p *profile) {
			defer wg.Done()
			p.op.Lock()
			defer p.op.Unlock()
			if p.farmer == nil || p.removed {
				return
			}
			err := p.farmer.SyncPreferences()
			p.state("running", err)
			if err != nil {
				mu.Lock()
				failures[p.info.ID] = err.Error()
				mu.Unlock()
			}
		}(p)
	}
	wg.Wait()
	return failures
}
func (m *Manager) StartAll() {
	for _, p := range m.snapshot() {
		go func(id string) { _ = m.Start(id) }(p.info.ID)
	}
}
func (m *Manager) Close() {
	m.closing.Store(true)
	var wg sync.WaitGroup
	for _, p := range m.snapshot() {
		wg.Add(1)
		go func(id string) { defer wg.Done(); _ = m.Stop(id) }(p.info.ID)
	}
	wg.Wait()
}

// Monitor detects revoked credentials without turning transient network errors into logouts.
func (m *Manager) Monitor(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, p := range m.snapshot() {
				p.op.Lock()
				if p.farmer != nil {
					_, err := m.validate(p.cfg.GetAuthToken())
					if errors.Is(err, twitch.ErrInvalidToken) {
						p.farmer.Stop()
						p.farmer = nil
						if p.release != nil {
							p.release()
							p.release = nil
						}
						p.state("reconnect_required", errors.New("Twitch login expired or was revoked; reconnect this account"))
					}
				}
				p.op.Unlock()
				if ctx.Err() != nil {
					return
				}
			}
		}
	}
}

func (m *Manager) UpdateShared(change func(*config.Config) error) (map[string]string, error) {
	m.edits.Lock()
	defer m.edits.Unlock()
	if err := m.Shared.Update(change); err != nil {
		return nil, err
	}
	return m.Sync(), nil
}
