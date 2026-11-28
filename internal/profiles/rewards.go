package profiles

import (
	"context"
	"errors"
	"streampoint.farmer/internal/farmer"

	"streampoint.farmer/internal/rewards"
	"sync"
	"time"
)

func (m *Manager) HasAccount(platform, id string) bool {
	if platform == "twitch" {
		_, err := m.get(id)
		return err == nil
	}
	if platform == "kick" && m.Kick != nil {
		for _, a := range m.Kick.List() {
			if a.ID == id {
				return true
			}
		}
	}
	return false
}
func (m *Manager) CheckRewards(ctx context.Context, platform, id string, spend bool) error {
	if m.Rewards == nil {
		return rewards.ErrStorage
	}
	key := platform + ":" + id
	m.rewardMu.Lock()
	if m.rewardBusy == nil {
		m.rewardBusy = map[string]bool{}
	}
	if m.rewardBusy[key] {
		m.rewardMu.Unlock()
		return errors.New("reward check already running")
	}
	m.rewardBusy[key] = true
	m.rewardMu.Unlock()
	defer func() { m.rewardMu.Lock(); delete(m.rewardBusy, key); m.rewardMu.Unlock() }()
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if platform == "kick" && m.Kick != nil {
		settings := m.Kick.Settings()
		return m.Kick.WithRewards(id, func(client rewards.Client) error {
			return m.Rewards.Check(ctx, platform, id, settings.Channels, client, spend)
		})
	}
	if platform != "twitch" {
		return errors.New("unknown platform")
	}
	var checkErr error
	err := m.WithFarmer(id, func(f *farmer.Farmer) {
		channels := []string{}
		for _, channel := range m.Shared.GetChannelEntries() {
			channels = append(channels, channel.Login)
		}
		checkErr = m.Rewards.Check(ctx, platform, id, channels, f.RewardsClient(), spend)
	})
	if err != nil {
		return err
	}
	return checkErr
}
func (m *Manager) StartAux(ctx context.Context) { m.aux.Add(1); go m.runAux(ctx) }
func (m *Manager) runAux(ctx context.Context) {
	defer m.aux.Done()
	var checks sync.WaitGroup
	defer checks.Wait()
	next := time.Now().Add(5 * time.Second)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if m.Rewards == nil {
				continue
			}
			snapshot := m.Overview()
			for _, account := range snapshot.Profiles {
				for _, channel := range account.Channels {
					if channel.Balance != nil && channel.VerifiedAt != nil && !channel.LastKnown {
						if err := m.Rewards.Record(rewards.Point{ChannelID: channel.ChannelID, Platform: account.Platform, Account: account.ID, Channel: channel.Login, Balance: *channel.Balance, At: *channel.VerifiedAt, Gain: channel.Gain}); err != nil {
							m.Rewards.Message(account.Platform, account.ID, err.Error())
						}
					}
				}
			}
			if time.Now().Before(next) {
				continue
			}
			next = time.Now().Add(60 * time.Second)
			for _, account := range snapshot.Profiles {
				if account.Status != "running" && account.Status != "waiting" && account.Status != "paused" {
					continue
				}
				platform, id := account.Platform, account.ID
				checks.Add(1)
				go func() {
					defer checks.Done()
					if err := m.CheckRewards(ctx, platform, id, true); err != nil {
						m.Rewards.Message(platform, id, err.Error())
					}
				}()
			}
		}
	}
}
func (m *Manager) WaitAux() { m.aux.Wait() }
