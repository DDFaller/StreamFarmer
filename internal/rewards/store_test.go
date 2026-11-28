package rewards

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func integer(n int64) *int64 { return &n }
func policy() Policy {
	return Policy{Enabled: true, Type: "xp", MaxCost: integer(500), DailyLimit: integer(1000), Reserve: integer(100)}
}
func quote() Quote {
	return Quote{UserID: "1", Channel: "stream", ChannelID: "99", Balance: 1000, VerifiedAt: time.Now().UnixMilli(), Reward: Reward{ID: "reward", Type: "xp", Cost: 200, Minutes: 60, Available: true}}
}
func openTest(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.sqlite3")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}
func TestJournalPersistsUncertaintyAndBalances(t *testing.T) {
	s, path := openTest(t)
	if err := s.SavePolicy("kick", "1", policy()); err != nil {
		t.Fatal(err)
	}
	status, _ := s.Snapshot("kick", "1")
	q := quote()
	op, err := s.Reserve("kick", "1", q, status.Policy.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if len(op.ID) != 26 {
		t.Fatal("Kick transaction is not durably stored as ULID")
	}
	if err = s.Dispatch(op, q); err != nil {
		t.Fatal(err)
	}
	if err = s.Finish(op, Result{State: "uncertain", Reason: "lost response"}); err != nil {
		t.Fatal(err)
	}
	zero := int64(0)
	if err = s.Record(Point{ChannelID: "99", Platform: "kick", Account: "1", Channel: "stream", Balance: 0, At: q.VerifiedAt, Gain: &zero}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.now = func() time.Time { return time.Now().Add(24 * time.Hour) }
	status, err = s.Snapshot("kick", "1")
	if err != nil || status.Spent != 200 || len(status.Points) != 1 || status.Points[0].Balance != 0 {
		t.Fatal("persistent state lost", status, err)
	}
	q.VerifiedAt = s.now().UnixMilli()
	if _, err = s.Reserve("kick", "1", q, status.Policy.Revision); err == nil {
		t.Fatal("uncertain operation retried after restart/day rollover")
	}
	if s.Resolve("twitch", "1", op.ID, "not_sent") == nil {
		t.Fatal("cross-platform resolution accepted")
	}
	if err = s.Resolve("kick", "1", op.ID, "not_sent"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Reserve("kick", "1", q, status.Policy.Revision); err != nil {
		t.Fatal(err)
	}
}
func TestReservationIsAtomicAndFreshPolicyRechecked(t *testing.T) {
	s, _ := openTest(t)
	s.SavePolicy("twitch", "1", policy())
	status, _ := s.Snapshot("twitch", "1")
	var wg sync.WaitGroup
	success := make(chan Operation, 20)
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			op, err := s.Reserve("twitch", "1", quote(), status.Policy.Revision)
			if err == nil {
				success <- op
			}
		}()
	}
	wg.Wait()
	close(success)
	if len(success) != 1 {
		t.Fatal("duplicate reservations", len(success))
	}
	op := <-success
	p := policy()
	p.Reserve = integer(900)
	s.SavePolicy("twitch", "1", p)
	if s.Dispatch(op, quote()) == nil {
		t.Fatal("changed policy dispatched")
	}
	if err := s.Finish(op, Result{State: "rejected"}); err != nil {
		t.Fatal(err)
	}
	status, _ = s.Snapshot("twitch", "1")
	if status.Spent != 0 {
		t.Fatal("cancelled reservation charged")
	}
	if _, err := s.Reserve("twitch", "1", quote(), status.Policy.Revision); err == nil {
		t.Fatal("reserve ignored")
	}
}
func TestRecoveryStorageFailureAndAccountIsolation(t *testing.T) {
	s, path := openTest(t)
	s.SavePolicy("twitch", "1", policy())
	s.SavePolicy("kick", "1", Policy{})
	status, _ := s.Snapshot("twitch", "1")
	op, _ := s.Reserve("twitch", "1", quote(), status.Policy.Revision)
	s.Dispatch(op, quote())
	s.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	status, _ = s.Snapshot("twitch", "1")
	if status.History[0].State != "uncertain" {
		t.Fatal("in-flight recovery unsafe")
	}
	other, _ := s.Snapshot("kick", "1")
	if other.Policy.Enabled || len(other.History) != 0 {
		t.Fatal("same-ID accounts mixed")
	}
	locked, err := Open(path)
	if err == nil {
		t.Fatal("database opened by another owner")
	}
	locked.Close()
	s.Close()
	if _, err = s.Reserve("twitch", "1", quote(), status.Policy.Revision); err == nil {
		t.Fatal("spending continued after storage failure")
	}
}

type fakeClient struct {
	reads, spent int
	onRead       func()
	onDispatch   func()
	state        string
}

func (c *fakeClient) Read(ctx context.Context, channel string) (Quote, error) {
	c.reads++
	if c.onRead != nil {
		c.onRead()
	}
	q := quote()
	q.Channel = channel
	q.Rewards = []Reward{q.Reward}
	return q, nil
}
func (c *fakeClient) Redeem(ctx context.Context, q Quote, id string, authorize func(Quote) error) Result {
	if c.onDispatch != nil {
		c.onDispatch()
	}
	if err := authorize(q); err != nil {
		return Result{State: "rejected", Reason: err.Error()}
	}
	c.spent++
	return Result{State: c.state}
}
func TestDisabledChecksNeverSpendAndBudgetSurvives(t *testing.T) {
	s, _ := openTest(t)
	c := &fakeClient{state: "accepted"}
	if err := s.Check(context.Background(), "twitch", "1", []string{"one", "two"}, c, true); err != nil {
		t.Fatal(err)
	}
	if c.reads != 2 || c.spent != 0 {
		t.Fatal("disabled policy spent")
	}
	p := policy()
	p.DailyLimit = integer(200)
	s.SavePolicy("twitch", "1", p)
	s.Check(context.Background(), "twitch", "1", []string{"one", "two"}, c, true)
	s.Check(context.Background(), "twitch", "1", []string{"one", "two"}, c, true)
	if c.spent != 1 {
		t.Fatal("daily budget exceeded", c.spent)
	}
}
func TestCatalogueClassifierIsSpecific(t *testing.T) {
	if kind, minutes := Classify("Bônus de +15% Capture Boost (3h)", "3 horas de captura no PokeIdle"); kind != "capture" || minutes != 180 {
		t.Fatal(kind, minutes)
	}
	for _, title := range []string{"XP giveaway", "Hydrate", "Bônus +15% XP PokeIdle (99h)"} {
		if kind, _ := Classify(title, "PokeIdle XP"); kind != "" {
			t.Fatal("unrelated reward matched")
		}
	}
}

func TestBalanceIdentitySurvivesChannelRename(t *testing.T) {
	s, _ := openTest(t)
	for _, p := range []Point{{Platform: "kick", Account: "1", ChannelID: "99", Channel: "old", Balance: 100, At: 1}, {Platform: "kick", Account: "1", ChannelID: "99", Channel: "new", Balance: 200, At: 2}, {Platform: "kick", Account: "1", ChannelID: "100", Channel: "old", Balance: 0, At: 3}} {
		if err := s.Record(p); err != nil {
			t.Fatal(err)
		}
	}
	points, err := s.Points("kick", "1")
	if err != nil || len(points) != 2 {
		t.Fatal(points, err)
	}
	for _, p := range points {
		if p.ChannelID == "99" && (p.Channel != "new" || p.Balance != 200) {
			t.Fatal("channel identity lost", p)
		}
	}
}

type catalogueClient struct {
	read   func(context.Context, string) (Quote, error)
	redeem func(Quote)
	state  string
}

func (c catalogueClient) Read(ctx context.Context, channel string) (Quote, error) {
	return c.read(ctx, channel)
}
func (c catalogueClient) Redeem(ctx context.Context, q Quote, id string, authorize func(Quote) error) Result {
	if c.redeem != nil {
		c.redeem(q)
	}
	if err := authorize(q); err != nil {
		return Result{State: "rejected", Reason: err.Error()}
	}
	state := c.state
	if state == "" {
		state = "accepted"
	}
	return Result{State: state}
}
func channelQuote(channel string) Quote {
	q := quote()
	q.Channel = channel
	q.ChannelID = "id-" + channel
	q.Rewards = []Reward{q.Reward}
	return q
}
func TestDiscoveryContinuesAndRecoversBeforeSpending(t *testing.T) {
	for _, failure := range []error{context.DeadlineExceeded, ReadError("Twitch catalogue query syntax error"), errors.New("secret-fixture")} {
		t.Run(failure.Error(), func(t *testing.T) {
			s, _ := openTest(t)
			if err := s.SavePolicy("twitch", "1", policy()); err != nil {
				t.Fatal(err)
			}
			reads, sends := 0, 0
			broken := true
			client := catalogueClient{read: func(ctx context.Context, ch string) (Quote, error) {
				reads++
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > 10*time.Second {
					t.Fatal("unbounded channel read")
				}
				if ch == "bad" && broken {
					return Quote{}, failure
				}
				return channelQuote(ch), nil
			}, redeem: func(q Quote) {
				sends++
				if reads != 3 {
					t.Fatal("spending before discovery completed", reads)
				}
				if q.Channel == "bad" {
					t.Fatal("failed catalogue spent")
				}
			}}
			if err := s.Check(context.Background(), "twitch", "1", []string{"bad", "good", "other"}, client, true); err != nil {
				t.Fatal(err)
			}
			status, _ := s.Snapshot("twitch", "1")
			if sends != 1 || len(status.Catalogues) != 2 || len(status.Checks) != 3 || status.Checks[0].State != "failed" || !strings.Contains(status.Message, "2/3 channels checked") {
				t.Fatal(status)
			}
			if strings.Contains(status.Checks[0].Error, "secret-fixture") {
				t.Fatal("secret exposed")
			}
			untouched, _ := s.Snapshot("kick", "1")
			if len(untouched.Checks) != 0 {
				t.Fatal("account checks mixed")
			}
			reads = 0
			broken = false
			if err := s.Check(context.Background(), "twitch", "1", []string{"bad", "good", "other"}, client, false); err != nil {
				t.Fatal(err)
			}
			status, _ = s.Snapshot("twitch", "1")
			if len(status.Catalogues) != 3 || strings.Contains(status.Message, "unavailable") || sends != 1 {
				t.Fatal("recovery failed", status)
			}
			for _, check := range status.Checks {
				if check.State != "ok" || check.Error != "" {
					t.Fatal("stale failure", check)
				}
			}
		})
	}
}
func TestDiscoveryKeepsCachedDataWithoutSpendingAndShowsEmptyCatalogues(t *testing.T) {
	s, _ := openTest(t)
	s.SavePolicy("twitch", "1", policy())
	broken := false
	c := catalogueClient{read: func(ctx context.Context, ch string) (Quote, error) {
		if broken {
			return Quote{}, ReadError("Temporarily unavailable")
		}
		q := channelQuote(ch)
		q.Rewards = []Reward{}
		return q, nil
	}, redeem: func(Quote) { t.Fatal("empty or failed catalogue spent") }}
	for range 2 {
		if err := s.Check(context.Background(), "twitch", "1", []string{"empty"}, c, true); err != nil {
			t.Fatal(err)
		}
		broken = true
	}
	status, _ := s.Snapshot("twitch", "1")
	if len(status.Catalogues) != 1 || len(status.Catalogues[0].Rewards) != 0 || status.Checks[0].State != "failed" {
		t.Fatal(status)
	}
}
func TestDiscoveryIdentityStorageAndCancellationBlockSpending(t *testing.T) {
	for _, mode := range []string{"identity", "storage", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := openTest(t)
			s.SavePolicy("twitch", "1", policy())
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c := catalogueClient{read: func(ctx context.Context, ch string) (Quote, error) {
				q := channelQuote(ch)
				if ch == "first" {
					switch mode {
					case "identity":
						q.UserID = "other"
					case "storage":
						s.Close()
					case "cancel":
						cancel()
					}
				}
				return q, nil
			}, redeem: func(Quote) { t.Fatal("unsafe redemption") }}
			if err := s.Check(ctx, "twitch", "1", []string{"first", "second"}, c, true); err == nil {
				t.Fatal("blocking failure ignored")
			}
		})
	}
}
func TestUncertainRedemptionStillBlocksHealthyChannels(t *testing.T) {
	s, _ := openTest(t)
	s.SavePolicy("twitch", "1", policy())
	sends := 0
	c := catalogueClient{read: func(ctx context.Context, ch string) (Quote, error) { return channelQuote(ch), nil }, redeem: func(Quote) { sends++ }, state: "uncertain"}
	for range 2 {
		if err := s.Check(context.Background(), "twitch", "1", []string{"first", "second"}, c, true); err != nil {
			t.Fatal(err)
		}
	}
	status, _ := s.Snapshot("twitch", "1")
	if sends != 1 || !strings.Contains(status.Message, "Unresolved") || status.Spent != 200 {
		t.Fatal(status, sends)
	}
}

func TestSlowDiscoveryRefreshesHealthyQuoteBeforeReservation(t *testing.T) {
	s, _ := openTest(t)
	s.SavePolicy("twitch", "1", policy())
	now := time.Now()
	s.now = func() time.Time { return now }
	reads := 0
	sends := 0
	c := catalogueClient{read: func(ctx context.Context, ch string) (Quote, error) {
		reads++
		if ch == "slow" {
			now = now.Add(20 * time.Second)
			return Quote{}, context.DeadlineExceeded
		}
		q := channelQuote(ch)
		q.VerifiedAt = now.UnixMilli()
		return q, nil
	}, redeem: func(q Quote) {
		sends++
		if reads != 3 {
			t.Fatal("healthy quote was not refreshed", reads)
		}
	}}
	if err := s.Check(context.Background(), "twitch", "1", []string{"healthy", "slow"}, c, true); err != nil {
		t.Fatal(err)
	}
	if sends != 1 {
		t.Fatal("slow neighbour prevented healthy redemption")
	}
}
