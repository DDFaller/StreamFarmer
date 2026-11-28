package rewards

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var titlePattern = regexp.MustCompile(`^Bônus (\+15% XP PokeIdle|de \+15% Capture Boost|de \+15% Secret Lure)(?: \((3|5|10)h\))?$`)

// Classify accepts only the observed PokeIdle titles and matching effect descriptions.
func Classify(title, description string) (string, int) {
	match := titlePattern.FindStringSubmatch(title)
	if match == nil || !strings.Contains(strings.ToLower(description), "pokeidle") {
		return "", 0
	}
	kind, effect := "xp", "xp"
	if strings.Contains(match[1], "Capture") {
		kind, effect = "capture", "captura"
	}
	if strings.Contains(match[1], "Lure") {
		kind, effect = "shiny", "shiny"
	}
	if !strings.Contains(strings.ToLower(description), effect) {
		return "", 0
	}
	hours := 1
	if match[2] != "" {
		hours, _ = strconv.Atoi(match[2])
	}
	return kind, hours * 60
}

// Check discovers configured catalogues before making at most one redemption attempt.
func (s *Store) Check(ctx context.Context, platform, account string, channels []string, client Client, spend bool) error {
	status, err := s.Snapshot(platform, account)
	if err != nil {
		return err
	}
	cursor := 0
	for _, op := range status.History {
		if op.State == "accepted" {
			for i, channel := range channels {
				if op.Channel == channel {
					cursor = i + 1
				}
			}
			break
		}
	}
	checks := make([]ChannelCheck, len(channels))
	for i, channel := range channels {
		checks[i] = ChannelCheck{Channel: channel, State: "pending"}
	}
	publish := func() {
		s.mu.Lock()
		s.checks[platform+":"+account] = append([]ChannelCheck{}, checks...)
		s.mu.Unlock()
	}
	publish()
	s.Message(platform, account, "Checking configured channels…")

	identityErr := errors.New("Reward quote identity mismatch; spending paused")
	readChannel := func(index int) (Quote, error) {
		check := &checks[index]
		check.Error = ""
		if ctx.Err() != nil {
			check.State = "skipped"
			check.Error = "Account check deadline or cancellation"
			publish()
			return Quote{}, ctx.Err()
		}
		check.State = "checking"
		check.AttemptedAt = s.now().UnixMilli()
		publish()
		readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		quote, readErr := client.Read(readCtx, check.Channel)
		if readErr == nil {
			readErr = readCtx.Err()
		}
		cancel()
		if readErr == nil {
			switch {
			case quote.UserID != account || quote.Channel != check.Channel:
				readErr = identityErr
			case quote.ChannelID == "" || quote.Balance < 0 || quote.VerifiedAt < s.now().Add(-15*time.Second).UnixMilli():
				readErr = ReadError("Fresh catalogue identity or balance unavailable")
			default:
				readErr = s.Catalogue(platform, account, quote)
				if readErr == nil {
					readErr = s.Record(Point{ChannelID: quote.ChannelID, Platform: platform, Account: account, Channel: check.Channel, Balance: quote.Balance, At: quote.VerifiedAt})
				}
			}
		}
		if readErr != nil {
			check.State = "failed"
			var diagnostic ReadError
			switch {
			case errors.Is(readErr, identityErr):
				check.Error = identityErr.Error()
			case errors.Is(readErr, ErrStorage):
				check.Error = ErrStorage.Error()
			case errors.Is(readErr, context.DeadlineExceeded):
				check.Error = "Catalogue check timed out"
			case errors.Is(readErr, context.Canceled):
				check.Error = "Catalogue check cancelled"
			case errors.As(readErr, &diagnostic):
				check.Error = diagnostic.Error()
			default:
				check.Error = "Catalogue or account verification unavailable"
			}
		} else {
			check.State = "ok"
		}
		publish()
		return quote, readErr
	}
	quotes := make([]Quote, 0, len(channels))
	var fatal error
	for i := 0; i < len(channels); i++ {
		quote, readErr := readChannel((i + cursor) % len(channels))
		if errors.Is(readErr, ErrStorage) {
			return readErr
		}
		if errors.Is(readErr, identityErr) {
			fatal = readErr
		}
		if readErr == nil {
			quotes = append(quotes, quote)
		}
	}
	finish := func(reason string) {
		ok := 0
		for _, check := range checks {
			if check.State == "ok" {
				ok++
			}
		}
		summary := fmt.Sprintf("%d/%d channels checked", ok, len(channels))
		if ok < len(channels) {
			summary += " · some catalogues unavailable; retry next check"
		}
		s.Message(platform, account, summary+" · "+reason)
	}
	if fatal != nil {
		finish(fatal.Error())
		return fatal
	}
	if err = ctx.Err(); err != nil {
		finish("Check cancelled or deadline reached; no spending")
		return err
	}
	if !status.Policy.Enabled {
		finish("Automatic redemption disabled")
		return nil
	}
	if !spend {
		finish("Availability check only; no spending")
		return nil
	}
	for _, op := range status.History {
		if op.State == "reserved" || op.State == "dispatched" || op.State == "uncertain" {
			finish("Unresolved redemption; spending paused")
			return nil
		}
	}
	reason := "No available matching reward"
	for _, quote := range quotes {
		// Slow neighbours must not turn a healthy channel's earlier quote into a permanent skip.
		if quote.VerifiedAt < s.now().Add(-10*time.Second).UnixMilli() {
			index := 0
			for i, channel := range channels {
				if channel == quote.Channel {
					index = i
					break
				}
			}
			fresh, readErr := readChannel(index)
			if errors.Is(readErr, ErrStorage) || errors.Is(readErr, identityErr) {
				finish(readErr.Error())
				return readErr
			}
			if readErr != nil {
				continue
			}
			if fresh.ChannelID != quote.ChannelID {
				finish(identityErr.Error())
				return identityErr
			}
			quote = fresh
		}
		candidates := append([]Reward{}, quote.Rewards...)
		sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].Cost < candidates[j].Cost })
		for _, reward := range candidates {
			if reward.Type != status.Policy.Type || !reward.Available {
				continue
			}
			quote.Reward = reward
			op, reserveErr := s.Reserve(platform, account, quote, status.Policy.Revision)
			if reserveErr != nil {
				if errors.Is(reserveErr, ErrStorage) {
					return reserveErr
				}
				reason = reserveErr.Error()
				continue
			}
			quote.Reserve = *status.Policy.Reserve
			result := client.Redeem(ctx, quote, op.ID, func(fresh Quote) error { return s.Dispatch(op, fresh) })
			if err = s.Finish(op, result); err != nil {
				return err
			}
			finish(result.State + ": " + result.Reason)
			return nil
		}
	}
	finish(reason)
	return nil
}
