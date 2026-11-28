package farmer

import "streampoint.farmer/internal/rewards"

// ActiveStream describes an actual tracker, including temporary drop channels.
type ActiveStream struct {
	ChannelID   string `json:"channel_id"`
	Login       string `json:"login"`
	DisplayName string `json:"display_name"`
	Mode        string `json:"mode"` // points, drops, or both
}

type PointsChannel struct {
	ChannelID  string `json:"channel_id"`
	Login      string `json:"login"`
	Gain       *int64 `json:"gain"`
	Balance    *int64 `json:"balance"`
	VerifiedAt *int64 `json:"verified_at"`
	LastKnown  bool   `json:"last_known"`
}

type Activity struct {
	Channels []PointsChannel `json:"channels"`
	Streams  []ActiveStream  `json:"streams"`
	Earned   int             `json:"earned_points"`
}

// Activity reads local tracker state; active does not imply credited earnings.
func (f *Farmer) Activity() Activity {
	result := Activity{Streams: make([]ActiveStream, 0)}
	dropID := ""
	if f.dropWatch != nil {
		dropID = f.dropWatch.CurrentChannelID()
	}
	for _, channel := range f.GetChannels() {
		gain := int64(channel.PointsEarnedSession)
		row := PointsChannel{ChannelID: channel.ChannelID, Login: channel.Login, Gain: &gain}
		if !channel.BalanceVerifiedAt.IsZero() {
			balance, at := int64(channel.PointsBalance), channel.BalanceVerifiedAt.UnixMilli()
			row.Balance = &balance
			row.VerifiedAt = &at
		}
		result.Channels = append(result.Channels, row)
		points := f.spade != nil && f.spade.IsWatching(channel.ChannelID)
		drops := dropID != "" && dropID == channel.ChannelID
		if !points && !drops {
			continue
		}
		mode := "points"
		if drops {
			mode = "drops"
			if points {
				mode = "both"
			}
		}
		result.Streams = append(result.Streams, ActiveStream{ChannelID: channel.ChannelID, Login: channel.Login, DisplayName: channel.DisplayName, Mode: mode})
	}
	if f.points != nil {
		result.Earned = f.points.TotalPointsEarned()
	}
	return result
}

func (f *Farmer) RewardsClient() rewards.Client { return f.gql }
