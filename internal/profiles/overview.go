package profiles

import "streampoint.farmer/internal/farmer"

type OverviewProfile struct {
	Channels  []farmer.PointsChannel `json:"channels"`
	LastKnown bool                   `json:"last_known"`
	Info
	Streams       []farmer.ActiveStream `json:"streams"`
	Earned        *int                  `json:"earned_points"`
	DataAvailable bool                  `json:"data_available"`
	Updating      bool                  `json:"updating"`
}

type Overview struct {
	Profiles         []OverviewProfile `json:"profiles"`
	TotalProfiles    int               `json:"total_profiles"`
	RunningProfiles  int               `json:"running_profiles"`
	ActiveStreams    int               `json:"active_streams"`
	UpdatingProfiles int               `json:"updating_profiles"`
}

// Overview never waits for authentication, startup, shutdown, or account requests.
func (m *Manager) Overview() Overview {
	result := Overview{Profiles: make([]OverviewProfile, 0)}
	for _, p := range m.snapshot() {
		p.mu.RLock()
		info := p.info
		cached := p.overview
		p.mu.RUnlock()
		info.Platform = "twitch"
		row := OverviewProfile{Info: info, Streams: make([]farmer.ActiveStream, 0), Channels: []farmer.PointsChannel{}}
		if cached != nil {
			row.Channels = cloneChannels(cached.Channels)
			row.Earned = copyNumber(cached.Earned)
			row.LastKnown = true
			row.DataAvailable = cached.DataAvailable
			for i := range row.Channels {
				row.Channels[i].LastKnown = true
			}
		}
		for _, entry := range m.Shared.GetChannelEntries() {
			found := false
			for _, channel := range row.Channels {
				if channel.Login == entry.Login {
					found = true
					break
				}
			}
			if !found {
				row.Channels = append(row.Channels, farmer.PointsChannel{ChannelID: entry.ID, Login: entry.Login})
			}
		}
		if p.op.TryLock() {
			if p.removed {
				p.op.Unlock()
				continue
			}
			p.mu.RLock()
			row.Info = p.info
			row.Platform = "twitch"
			p.mu.RUnlock()
			if p.farmer != nil && row.Status == "running" {
				activity := p.farmer.Activity()
				row.Channels = activity.Channels
				for _, entry := range m.Shared.GetChannelEntries() {
					found := false
					for _, channel := range row.Channels {
						if channel.Login == entry.Login {
							found = true
							break
						}
					}
					if !found {
						row.Channels = append(row.Channels, farmer.PointsChannel{ChannelID: entry.ID, Login: entry.Login})
					}
				}
				row.LastKnown = false
				row.Streams = activity.Streams
				row.Earned = &activity.Earned
				row.DataAvailable = true
				p.mu.Lock()
				snapshot := row
				snapshot.Channels = cloneChannels(row.Channels)
				snapshot.Earned = copyNumber(row.Earned)
				p.overview = &snapshot
				p.mu.Unlock()
			}
			p.op.Unlock()
		} else {
			row.Updating = true
			result.UpdatingProfiles++
		}
		if row.Status == "running" {
			result.RunningProfiles++
		}
		result.ActiveStreams += len(row.Streams)
		result.Profiles = append(result.Profiles, row)
	}
	if m.Kick != nil {
		for _, info := range m.Kick.List() {
			earned := int(info.ObservedGain)
			row := OverviewProfile{Info: Info{ID: info.ID, Login: info.Login, Platform: "kick", Status: info.Status, Error: info.Error}, Streams: []farmer.ActiveStream{}, Earned: &earned, DataAvailable: true}
			for _, channel := range info.Channels {
				row.Channels = append(row.Channels, farmer.PointsChannel{ChannelID: channel.ChannelID, Login: channel.Login, Gain: channel.Gain, Balance: channel.Balance, VerifiedAt: channel.VerifiedAt, LastKnown: channel.LastKnown})
			}
			for _, channel := range info.ActiveChannels {
				row.Streams = append(row.Streams, farmer.ActiveStream{Login: channel, DisplayName: channel, Mode: "points"})
				result.ActiveStreams++
			}
			if info.Status == "running" {
				result.RunningProfiles++
			}
			result.Profiles = append(result.Profiles, row)
		}
	}
	if m.Rewards != nil {
		for i := range result.Profiles {
			row := &result.Profiles[i]
			saved, err := m.Rewards.Points(row.Platform, row.ID)
			if err == nil {
				for j := range row.Channels {
					channel := &row.Channels[j]
					if channel.Balance != nil {
						continue
					}
					for _, point := range saved {
						if channel.ChannelID != "" && point.ChannelID == channel.ChannelID {
							value, at := point.Balance, point.At
							channel.Balance = &value
							channel.VerifiedAt = &at
							channel.LastKnown = true
							break
						}
					}
				}
			}
		}
	}
	result.TotalProfiles = len(result.Profiles)
	return result
}

// TryWithFarmer lets terminal redraws skip a busy account instead of freezing.
func (m *Manager) TryWithFarmer(id string, fn func(*farmer.Farmer)) bool {
	p, err := m.get(id)
	if err != nil || !p.op.TryLock() {
		return false
	}
	defer p.op.Unlock()
	if p.removed || p.farmer == nil {
		return false
	}
	fn(p.farmer)
	return true
}

func copyNumber[T ~int | ~int64](value *T) *T {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
func cloneChannels(channels []farmer.PointsChannel) []farmer.PointsChannel {
	out := make([]farmer.PointsChannel, len(channels))
	for i, row := range channels {
		row.Gain = copyNumber(row.Gain)
		row.Balance = copyNumber(row.Balance)
		row.VerifiedAt = copyNumber(row.VerifiedAt)
		out[i] = row
	}
	return out
}
