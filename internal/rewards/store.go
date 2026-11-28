// Package rewards keeps spending policy and a durable, conservative transaction journal.
package rewards

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var ErrStorage = errors.New("rewards storage unavailable; spending paused")

type Policy struct {
	Enabled    bool   `json:"enabled"`
	Type       string `json:"preferred_type"`
	MaxCost    *int64 `json:"max_cost"`
	DailyLimit *int64 `json:"daily_limit"`
	Reserve    *int64 `json:"reserve"`
	Revision   int64  `json:"revision"`
}

func (p Policy) Validate() error {
	if p.Type != "" && p.Type != "xp" && p.Type != "capture" && p.Type != "shiny" {
		return errors.New("choose XP, Catch or Shiny")
	}
	for _, v := range []*int64{p.MaxCost, p.DailyLimit, p.Reserve} {
		if v != nil && (*v < 0 || *v > 1_000_000_000) {
			return errors.New("point limits must be whole numbers between 0 and 1000000000")
		}
	}
	if p.Enabled && (p.Type == "" || p.MaxCost == nil || *p.MaxCost == 0 || p.DailyLimit == nil || *p.DailyLimit == 0 || p.Reserve == nil) {
		return errors.New("choose a boost, both spending limits and a reserve before enabling")
	}
	return nil
}

type Reward struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Cost        int64  `json:"cost"`
	Minutes     int    `json:"minutes"`
	Available   bool   `json:"available"`
	Reason      string `json:"reason,omitempty"`
}
type Quote struct {
	Reserve    int64    `json:"reserve"`
	Channel    string   `json:"channel"`
	ChannelID  string   `json:"channel_id"`
	UserID     string   `json:"user_id"`
	Balance    int64    `json:"balance"`
	VerifiedAt int64    `json:"verified_at"`
	Rewards    []Reward `json:"rewards"`
	Reward     Reward   `json:"reward"`
}
type Result struct {
	State   string `json:"state"`
	Reason  string `json:"reason"`
	Receipt string `json:"receipt,omitempty"`
}
type Client interface {
	Read(context.Context, string) (Quote, error)
	Redeem(context.Context, Quote, string, func(Quote) error) Result
}
type Operation struct {
	ChannelID string `json:"channel_id"`
	RewardID  string `json:"reward_id"`
	Minutes   int    `json:"minutes"`
	ID        string `json:"id"`
	Platform  string `json:"platform"`
	Account   string `json:"account_id"`
	Channel   string `json:"channel"`
	Type      string `json:"type"`
	Cost      int64  `json:"cost"`
	State     string `json:"state"`
	At        int64  `json:"at"`
	Revision  int64  `json:"revision"`
	Reason    string `json:"reason"`
	Receipt   string `json:"receipt"`
}
type Point struct {
	ChannelID string `json:"channel_id"`
	Platform  string `json:"platform"`
	Account   string `json:"account_id"`
	Channel   string `json:"channel"`
	Balance   int64  `json:"balance"`
	At        int64  `json:"verified_at"`
	Gain      *int64 `json:"session_gain"`
}

// ReadError is a controlled diagnostic from a platform adapter, without response bodies or credentials.
type ReadError string

func (e ReadError) Error() string { return string(e) }

type ChannelCheck struct {
	Channel     string `json:"channel"`
	AttemptedAt int64  `json:"attempted_at"`
	State       string `json:"state"`
	Error       string `json:"error,omitempty"`
}
type Status struct {
	Checks     []ChannelCheck `json:"checks"`
	Policy     Policy         `json:"policy"`
	Spent      int64          `json:"spent_today"`
	Catalogues []Quote        `json:"catalogues"`
	History    []Operation    `json:"history"`
	Points     []Point        `json:"points"`
	Message    string         `json:"message"`
}
type Store struct {
	release  func()
	mu       sync.Mutex
	db       *sql.DB
	failed   bool
	checks   map[string][]ChannelCheck
	messages map[string]string
	now      func() time.Time
	session  string
}

func Open(path string) (_ *Store, openErr error) {
	s := &Store{messages: map[string]string{}, checks: map[string][]ChannelCheck{}, now: time.Now}
	defer func() {
		if openErr != nil {
			s.Close()
		}
	}()
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return s, err
	}
	s.session = hex.EncodeToString(id[:])
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		s.failed = true
		return s, err
	}
	release, err := lockStore(path)
	if err != nil {
		s.failed = true
		return s, err
	}
	s.release = release
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		s.failed = true
		return s, err
	}
	file.Close()
	if err = os.Chmod(path, 0600); err != nil {
		s.failed = true
		return s, err
	}
	s.db, err = sql.Open("sqlite", path)
	if err != nil {
		s.failed = true
		return s, err
	}
	s.db.SetMaxOpenConns(1)
	_, err = s.db.Exec(`PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL;
 CREATE TABLE IF NOT EXISTS policies(platform TEXT,account TEXT,payload TEXT NOT NULL,revision INTEGER NOT NULL,PRIMARY KEY(platform,account));
 CREATE TABLE IF NOT EXISTS points(platform TEXT,account TEXT,channel TEXT,balance INTEGER NOT NULL,at INTEGER NOT NULL,gain INTEGER,channel_id TEXT NOT NULL,PRIMARY KEY(platform,account,channel_id));
 CREATE TABLE IF NOT EXISTS samples(platform TEXT,account TEXT,channel TEXT,balance INTEGER,at INTEGER,gain INTEGER,session TEXT,channel_id TEXT NOT NULL,PRIMARY KEY(platform,account,channel_id,at));
 CREATE TABLE IF NOT EXISTS catalogues(platform TEXT,account TEXT,channel TEXT,payload TEXT NOT NULL,channel_id TEXT NOT NULL,PRIMARY KEY(platform,account,channel_id));
 CREATE TABLE IF NOT EXISTS operations(id TEXT PRIMARY KEY,platform TEXT NOT NULL,account TEXT NOT NULL,channel TEXT NOT NULL,type TEXT NOT NULL,cost INTEGER NOT NULL,state TEXT NOT NULL,at INTEGER NOT NULL,revision INTEGER NOT NULL,reason TEXT NOT NULL DEFAULT '',receipt TEXT NOT NULL DEFAULT '',reward_id TEXT NOT NULL,duration INTEGER NOT NULL,channel_id TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS operation_owner ON operations(platform,account,at);
 UPDATE operations SET state='uncertain',reason='App restarted after dispatch; verify before resolving' WHERE state='dispatched';
 UPDATE operations SET state='rejected',reason='App restarted before dispatch' WHERE state='reserved';`)
	if err != nil {
		s.failed = true
		return s, err
	}
	return s, nil
}
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	if s.db != nil {
		err = s.db.Close()
		s.db = nil
	}
	if s.release != nil {
		s.release()
		s.release = nil
	}
	return err
}
func (s *Store) policy(platform, account string) (Policy, error) {
	var payload string
	var p Policy
	err := s.db.QueryRow("SELECT payload,revision FROM policies WHERE platform=? AND account=?", platform, account).Scan(&payload, &p.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	revision := p.Revision
	err = json.Unmarshal([]byte(payload), &p)
	p.Revision = revision
	if err == nil {
		err = p.Validate()
	}
	return p, err
}
func (s *Store) SavePolicy(platform, account string, p Policy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed || s.db == nil {
		return ErrStorage
	}
	old, err := s.policy(platform, account)
	if err != nil {
		s.failed = true
		return ErrStorage
	}
	p.Revision = old.Revision + 1
	data, _ := json.Marshal(p)
	_, err = s.db.Exec("INSERT INTO policies VALUES(?,?,?,?) ON CONFLICT(platform,account) DO UPDATE SET payload=excluded.payload,revision=policies.revision+1", platform, account, string(data), p.Revision)
	if err != nil {
		s.failed = true
		return ErrStorage
	}
	return nil
}
func (s *Store) Disable(platform, account string) error {
	status, err := s.Snapshot(platform, account)
	if err != nil {
		return err
	}
	status.Policy.Enabled = false
	return s.SavePolicy(platform, account, status.Policy)
}
func (s *Store) spent(platform, account string) (int64, error) {
	var n int64
	midnight := s.now().UTC().Truncate(24 * time.Hour).UnixMilli()
	err := s.db.QueryRow("SELECT COALESCE(SUM(cost),0) FROM operations WHERE platform=? AND account=? AND (state IN ('reserved','dispatched','uncertain') OR (state='accepted' AND at>=?))", platform, account, midnight).Scan(&n)
	return n, err
}
func (s *Store) Snapshot(platform, account string) (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Status{Catalogues: []Quote{}, History: []Operation{}, Points: []Point{}}
	if s.failed || s.db == nil {
		return out, ErrStorage
	}
	var err error
	out.Policy, err = s.policy(platform, account)
	if err != nil {
		return out, ErrStorage
	}
	out.Spent, err = s.spent(platform, account)
	if err != nil {
		return out, ErrStorage
	}
	rows, err := s.db.Query("SELECT payload FROM catalogues WHERE platform=? AND account=? ORDER BY channel", platform, account)
	if err != nil {
		return out, ErrStorage
	}
	for rows.Next() {
		var payload string
		var q Quote
		if rows.Scan(&payload) != nil || json.Unmarshal([]byte(payload), &q) != nil {
			rows.Close()
			return out, ErrStorage
		}
		out.Catalogues = append(out.Catalogues, q)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, ErrStorage
	}
	rows, err = s.db.Query("SELECT id,platform,account,channel,type,cost,state,at,revision,reason,receipt,reward_id,duration,channel_id FROM operations WHERE platform=? AND account=? ORDER BY at DESC,rowid DESC LIMIT 100", platform, account)
	if err != nil {
		return out, ErrStorage
	}
	for rows.Next() {
		var op Operation
		if rows.Scan(&op.ID, &op.Platform, &op.Account, &op.Channel, &op.Type, &op.Cost, &op.State, &op.At, &op.Revision, &op.Reason, &op.Receipt, &op.RewardID, &op.Minutes, &op.ChannelID) != nil {
			rows.Close()
			return out, ErrStorage
		}
		out.History = append(out.History, op)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, ErrStorage
	}
	rows, err = s.db.Query("SELECT channel,balance,at,gain,channel_id FROM points WHERE platform=? AND account=?", platform, account)
	if err != nil {
		return out, ErrStorage
	}
	for rows.Next() {
		point := Point{Platform: platform, Account: account}
		if rows.Scan(&point.Channel, &point.Balance, &point.At, &point.Gain, &point.ChannelID) != nil {
			rows.Close()
			return out, ErrStorage
		}
		out.Points = append(out.Points, point)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, ErrStorage
	}
	out.Checks = append([]ChannelCheck{}, s.checks[platform+":"+account]...)
	out.Message = s.messages[platform+":"+account]
	return out, nil
}
func (s *Store) Record(p Point) error {
	if p.Balance < 0 || p.At <= 0 || p.ChannelID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed || s.db == nil {
		return ErrStorage
	}
	tx, err := s.db.Begin()
	if err != nil {
		return ErrStorage
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO points VALUES(?,?,?,?,?,?,?) ON CONFLICT(platform,account,channel_id) DO UPDATE SET channel=excluded.channel,balance=excluded.balance,at=excluded.at,gain=excluded.gain WHERE excluded.at>points.at", p.Platform, p.Account, p.Channel, p.Balance, p.At, p.Gain, p.ChannelID); err == nil {
		_, err = tx.Exec("INSERT OR IGNORE INTO samples VALUES(?,?,?,?,?,?,?,?)", p.Platform, p.Account, p.Channel, p.Balance, p.At, p.Gain, s.session, p.ChannelID)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		s.failed = true
		return ErrStorage
	}
	return nil
}
func (s *Store) Catalogue(platform, account string, q Quote) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed || s.db == nil {
		return ErrStorage
	}
	data, _ := json.Marshal(q)
	_, err := s.db.Exec("INSERT INTO catalogues VALUES(?,?,?,?,?) ON CONFLICT(platform,account,channel_id) DO UPDATE SET channel=excluded.channel,payload=excluded.payload", platform, account, q.Channel, string(data), q.ChannelID)
	if err != nil {
		s.failed = true
		return ErrStorage
	}
	return nil
}
func (s *Store) Message(platform, account, message string) {
	s.mu.Lock()
	s.messages[platform+":"+account] = message
	s.mu.Unlock()
}
func (s *Store) Reserve(platform, account string, q Quote, revision int64) (Operation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var op Operation
	if s.failed || s.db == nil {
		return op, ErrStorage
	}
	tx, err := s.db.Begin()
	if err != nil {
		return op, ErrStorage
	}
	defer tx.Rollback()
	var p Policy
	var payload string
	err = tx.QueryRow("SELECT payload,revision FROM policies WHERE platform=? AND account=?", platform, account).Scan(&payload, &p.Revision)
	if err == nil {
		revision := p.Revision
		err = json.Unmarshal([]byte(payload), &p)
		p.Revision = revision
		if err == nil {
			err = p.Validate()
		}
	}
	if err != nil {
		return op, ErrStorage
	}
	if !p.Enabled || p.Revision != revision || p.Type != q.Reward.Type {
		return op, errors.New("policy changed or disabled")
	}
	if q.ChannelID == "" || !q.Reward.Available || q.Reward.Cost <= 0 || q.UserID != account || q.VerifiedAt < s.now().Add(-15*time.Second).UnixMilli() {
		return op, errors.New("fresh verified reward unavailable")
	}
	var pending int
	if err = tx.QueryRow("SELECT COUNT(*) FROM operations WHERE platform=? AND account=? AND state IN ('reserved','dispatched','uncertain')", platform, account).Scan(&pending); err != nil {
		return op, ErrStorage
	}
	if pending > 0 {
		return op, errors.New("unresolved redemption; spending paused")
	}
	var spent int64
	err = tx.QueryRow("SELECT COALESCE(SUM(cost),0) FROM operations WHERE platform=? AND account=? AND (state IN ('reserved','dispatched','uncertain') OR (state='accepted' AND at>=?))", platform, account, s.now().UTC().Truncate(24*time.Hour).UnixMilli()).Scan(&spent)
	if err != nil {
		return op, ErrStorage
	}
	if q.Reward.Cost > *p.MaxCost || q.Reward.Cost > *p.DailyLimit-spent || q.Balance < q.Reward.Cost || q.Balance-q.Reward.Cost < *p.Reserve {
		return op, errors.New("balance, reserve or spending limit")
	}
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return op, err
	}
	transaction := hex.EncodeToString(id[:])
	if platform == "kick" {
		const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
		value := make([]byte, 26)
		at := uint64(s.now().UnixMilli())
		for i := 9; i >= 0; i-- {
			value[i] = alphabet[at&31]
			at >>= 5
		}
		for i := 10; i < 26; i++ {
			value[i] = alphabet[id[i-10]&31]
		}
		transaction = string(value)
	}
	op = Operation{ChannelID: q.ChannelID, RewardID: q.Reward.ID, Minutes: q.Reward.Minutes, ID: transaction, Platform: platform, Account: account, Channel: q.Channel, Type: q.Reward.Type, Cost: q.Reward.Cost, State: "reserved", At: s.now().UnixMilli(), Revision: revision}
	_, err = tx.Exec("INSERT INTO operations(id,platform,account,channel,type,cost,state,at,revision,reward_id,duration,channel_id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)", op.ID, platform, account, op.Channel, op.Type, op.Cost, op.State, op.At, revision, q.Reward.ID, q.Reward.Minutes, q.ChannelID)
	if err != nil {
		s.failed = true
		return Operation{}, ErrStorage
	}
	if err = tx.Commit(); err != nil {
		s.failed = true
		return Operation{}, ErrStorage
	}
	return op, nil
}
func (s *Store) Dispatch(op Operation, q Quote) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed || s.db == nil {
		return ErrStorage
	}
	p, err := s.policy(op.Platform, op.Account)
	if err != nil {
		return ErrStorage
	}
	if !p.Enabled || p.Revision != op.Revision {
		return errors.New("policy changed before dispatch")
	}
	if q.UserID != op.Account || q.ChannelID != op.ChannelID || q.Channel != op.Channel || q.Reward.ID != op.RewardID || q.Reward.Type != op.Type || q.Reward.Cost != op.Cost || !q.Reward.Available || q.VerifiedAt < s.now().Add(-15*time.Second).UnixMilli() || q.Balance < op.Cost || q.Balance-op.Cost < *p.Reserve {
		return errors.New("fresh reward or reserve changed before dispatch")
	}
	result, err := s.db.Exec("UPDATE operations SET state='dispatched' WHERE id=? AND state='reserved'", op.ID)
	if err != nil {
		s.failed = true
		return ErrStorage
	}
	n, _ := result.RowsAffected()
	if n != 1 {
		return errors.New("operation already dispatched or cancelled")
	}
	return nil
}
func (s *Store) Finish(op Operation, result Result) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed || s.db == nil {
		return ErrStorage
	}
	var state string
	if err := s.db.QueryRow("SELECT state FROM operations WHERE id=?", op.ID).Scan(&state); err != nil {
		return ErrStorage
	}
	if state == "reserved" {
		result.State = "rejected"
	} else if result.State != "accepted" && result.State != "rejected" {
		result.State = "uncertain"
	}
	_, err := s.db.Exec("UPDATE operations SET state=?,reason=?,receipt=? WHERE id=?", result.State, result.Reason, result.Receipt, op.ID)
	if err != nil {
		s.failed = true
		return ErrStorage
	}
	return nil
}
func (s *Store) Resolve(platform, account, id, outcome string) error {
	if outcome != "accepted" && outcome != "not_sent" {
		return errors.New("choose accepted or not_sent after checking the platform")
	}
	state := "accepted"
	if outcome == "not_sent" {
		state = "rejected"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed || s.db == nil {
		return ErrStorage
	}
	result, err := s.db.Exec("UPDATE operations SET state=?,reason='Manually reconciled by user' WHERE id=? AND platform=? AND account=? AND state='uncertain'", state, id, platform, account)
	if err != nil {
		return ErrStorage
	}
	n, _ := result.RowsAffected()
	if n != 1 {
		return errors.New("uncertain operation not found for this account")
	}
	return nil
}

func (s *Store) Points(platform, account string) ([]Point, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed || s.db == nil {
		return nil, ErrStorage
	}
	rows, err := s.db.Query("SELECT channel,balance,at,gain,channel_id FROM points WHERE platform=? AND account=?", platform, account)
	if err != nil {
		return nil, ErrStorage
	}
	defer rows.Close()
	out := []Point{}
	for rows.Next() {
		p := Point{Platform: platform, Account: account}
		if rows.Scan(&p.Channel, &p.Balance, &p.At, &p.Gain, &p.ChannelID) != nil {
			return nil, ErrStorage
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
