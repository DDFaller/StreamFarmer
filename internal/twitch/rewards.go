package twitch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"streampoint.farmer/internal/rewards"
	"io"
	"net/http"
	"strings"

	"time"
)

const rewardQuery = `query RewardCatalogue($login: String!) {
  currentUser { id }
  channel(name: $login) {
    id
    self {
      communityPoints {
        balance
        userRedemptions { reward { id } userRedemptionsCurrentStream }
      }
    }
    communityPointsSettings {
      customRewards {
        id title prompt cost isEnabled isPaused isInStock
        isUserInputRequired isSubOnly pricingType bitsCost cooldownExpiresAt
        redemptionsRedeemedCurrentStream
        maxPerStreamSetting { isEnabled maxPerStream }
        maxPerUserPerStreamSetting { isEnabled maxPerUserPerStream }
      }
    }
  }
}`

type rewardLimit struct {
	Enabled bool  `json:"isEnabled"`
	Max     int64 `json:"maxPerStream"`
	UserMax int64 `json:"maxPerUserPerStream"`
}
type catalogueReward struct {
	ID        string      `json:"id"`
	Title     string      `json:"title"`
	Prompt    string      `json:"prompt"`
	Cost      int64       `json:"cost"`
	Enabled   *bool       `json:"isEnabled"`
	Paused    *bool       `json:"isPaused"`
	Stock     *bool       `json:"isInStock"`
	Input     *bool       `json:"isUserInputRequired"`
	Sub       *bool       `json:"isSubOnly"`
	Pricing   string      `json:"pricingType"`
	Bits      *int64      `json:"bitsCost"`
	Cooldown  *string     `json:"cooldownExpiresAt"`
	Count     int64       `json:"redemptionsRedeemedCurrentStream"`
	Limit     rewardLimit `json:"maxPerStreamSetting"`
	UserLimit rewardLimit `json:"maxPerUserPerStreamSetting"`
}

func (g *GQLClient) rewardRequest(ctx context.Context, body any) (int, []byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://gql.twitch.tv/gql", bytes.NewReader(data))
	if err != nil {
		return 0, nil, err
	}
	client := ActiveClient()
	req.Header.Set("Authorization", "OAuth "+g.authToken)
	req.Header.Set("Client-ID", client.ClientID)
	req.Header.Set("User-Agent", client.UserAgent)
	req.Header.Set("Content-Type", "application/json")
	response, err := g.httpClient.Do(req)
	if err != nil {
		return 0, nil, errors.New("Twitch reward request unavailable")
	}
	defer response.Body.Close()
	data, err = io.ReadAll(io.LimitReader(response.Body, 1024*1024+1))
	if err != nil || len(data) > 1024*1024 {
		return response.StatusCode, nil, errors.New("Twitch reward response unavailable")
	}
	return response.StatusCode, data, nil
}
func (g *GQLClient) Read(ctx context.Context, channel string) (rewards.Quote, error) {
	var q rewards.Quote
	status, data, err := g.rewardRequest(ctx, map[string]any{"operationName": "RewardCatalogue", "query": rewardQuery, "variables": map[string]string{"login": channel}})
	if err != nil {
		return q, err
	}
	if status != 200 {
		return q, rewards.ReadError(fmt.Sprintf("Twitch catalogue HTTP %d", status))
	}
	var response struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
		Data struct {
			User struct {
				ID string `json:"id"`
			} `json:"currentUser"`
			Channel struct {
				ID   string `json:"id"`
				Self struct {
					Points *struct {
						Balance *int64 `json:"balance"`
						Counts  []struct {
							Reward struct {
								ID string `json:"id"`
							} `json:"reward"`
							Count int64 `json:"userRedemptionsCurrentStream"`
						} `json:"userRedemptions"`
					} `json:"communityPoints"`
				} `json:"self"`
				Settings struct {
					Rewards []catalogueReward `json:"customRewards"`
				} `json:"communityPointsSettings"`
			} `json:"channel"`
		} `json:"data"`
	}
	if json.Unmarshal(data, &response) != nil {
		return q, rewards.ReadError("Malformed Twitch catalogue response")
	}
	if len(response.Errors) > 0 {
		// Report controlled categories; platform error text can contain request details.
		reason := "Twitch rejected catalogue query"
		for _, e := range response.Errors {
			message := strings.ToLower(e.Message)
			if strings.Contains(message, "unexpected token") || strings.Contains(message, "syntax") {
				reason = "Twitch catalogue query syntax error"
				break
			}
			if strings.Contains(message, "cannot query") || strings.Contains(message, "unknown argument") {
				reason = "Twitch catalogue schema changed"
				break
			}
			if strings.Contains(message, "unauthorized") || strings.Contains(message, "not authenticated") {
				reason = "Twitch login unavailable; reconnect account"
				break
			}
		}
		return q, rewards.ReadError(reason)
	}
	c := response.Data.Channel
	if response.Data.User.ID == "" || c.ID == "" || c.Self.Points == nil || c.Self.Points.Balance == nil || *c.Self.Points.Balance < 0 || c.Settings.Rewards == nil {
		return q, rewards.ReadError("Twitch catalogue identity, balance or rewards unavailable")
	}
	q = rewards.Quote{Channel: channel, ChannelID: c.ID, UserID: response.Data.User.ID, Balance: *c.Self.Points.Balance, VerifiedAt: time.Now().UnixMilli(), Rewards: []rewards.Reward{}}
	for _, row := range c.Settings.Rewards {
		kind, minutes := rewards.Classify(row.Title, row.Prompt)
		if kind == "" || row.ID == "" || row.Cost <= 0 || row.Cost > 1_000_000_000 {
			continue
		}
		available := row.Enabled != nil && *row.Enabled && row.Paused != nil && !*row.Paused && row.Stock != nil && *row.Stock && row.Input != nil && !*row.Input && row.Sub != nil && !*row.Sub && row.Pricing == "POINTS" && (row.Bits == nil || *row.Bits == 0)
		if row.Cooldown != nil {
			expiry, err := time.Parse(time.RFC3339Nano, *row.Cooldown)
			available = available && err == nil && !expiry.After(time.Now())
		}
		if row.Limit.Enabled {
			available = available && row.Count < row.Limit.Max
		}
		if row.UserLimit.Enabled {
			known := c.Self.Points.Counts != nil
			count := int64(0)
			for _, r := range c.Self.Points.Counts {
				if r.Reward.ID == row.ID {
					count = r.Count
				}
			}
			available = available && known && count < row.UserLimit.UserMax
		}
		reason := ""
		if !available {
			reason = "Disabled, paused, out of stock, cooldown, eligibility or availability unknown"
		}
		q.Rewards = append(q.Rewards, rewards.Reward{ID: row.ID, Type: kind, Title: row.Title, Description: row.Prompt, Cost: row.Cost, Minutes: minutes, Available: available, Reason: reason})
	}
	return q, nil
}
func (g *GQLClient) Redeem(ctx context.Context, quote rewards.Quote, transaction string, authorize func(rewards.Quote) error) rewards.Result {
	rejected := func(reason string) rewards.Result { return rewards.Result{State: "rejected", Reason: reason} }
	fresh, err := g.Read(ctx, quote.Channel)
	if err != nil {
		return rejected("Fresh Twitch verification unavailable")
	}
	if fresh.UserID != quote.UserID || fresh.ChannelID != quote.ChannelID {
		return rejected("Twitch identity changed")
	}
	var match *rewards.Reward
	for _, row := range fresh.Rewards {
		if row.ID == quote.Reward.ID && row.Type == quote.Reward.Type && row.Cost == quote.Reward.Cost && row.Available && fresh.Balance >= row.Cost {
			copy := row
			match = &copy
		}
	}
	if match == nil {
		return rejected("Reward, price, balance or availability changed")
	}
	fresh.Reward = *match
	if err = authorize(fresh); err != nil {
		return rejected(err.Error())
	}
	mutation := `mutation RedeemCustomReward($input:RedeemCommunityPointsCustomRewardInput!){redeemCommunityPointsCustomReward(input:$input){redemption{id} error{code}}}`
	status, data, err := g.rewardRequest(ctx, map[string]any{"operationName": "RedeemCustomReward", "query": mutation, "variables": map[string]any{"input": map[string]any{"channelID": fresh.ChannelID, "cost": match.Cost, "pricingType": "POINTS", "prompt": match.Description, "rewardID": match.ID, "title": match.Title, "transactionID": transaction}}})
	uncertain := rewards.Result{State: "uncertain", Reason: "Twitch delivery uncertain; verify before resolving"}
	if err != nil {
		return uncertain
	}
	if status == 401 || status == 403 {
		return rejected("Twitch rejected authorization")
	}
	if status != 200 {
		return uncertain
	}
	var response struct {
		Errors []json.RawMessage `json:"errors"`
		Data   struct {
			Payload *struct {
				Redemption *struct {
					ID string `json:"id"`
				} `json:"redemption"`
				Error json.RawMessage `json:"error"`
			} `json:"redeemCommunityPointsCustomReward"`
		} `json:"data"`
	}
	if json.Unmarshal(data, &response) != nil || len(response.Errors) > 0 || response.Data.Payload == nil {
		return uncertain
	}
	payload := response.Data.Payload
	if len(payload.Error) == 0 {
		return uncertain
	}
	if string(payload.Error) != "null" {
		var e struct {
			Code string `json:"code"`
		}
		json.Unmarshal(payload.Error, &e)
		switch e.Code {
		case "CHANNEL_SETTINGS", "DISABLED", "FORBIDDEN", "GLOBAL_COOLDOWN", "MAX_PER_STREAM", "MAX_PER_USER_PER_STREAM", "NOT_ENOUGH_POINTS", "NOT_FOUND", "PROPERTIES_MISMATCH", "STREAM_NOT_LIVE", "USER_BANNED":
			return rejected("Twitch rejected reward: " + e.Code)
		default:
			return uncertain
		}
	}
	receipt := ""
	if payload.Redemption != nil {
		receipt = payload.Redemption.ID
	}
	if receipt == "" {
		return uncertain
	}
	return rewards.Result{State: "accepted", Reason: "Twitch accepted redemption; game credit not verified", Receipt: receipt}
}

var _ rewards.Client = (*GQLClient)(nil)
