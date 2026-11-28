package kick

import (
	"context"

	"errors"
	"streampoint.farmer/internal/rewards"
)

type rewardClient struct {
	manager *Manager
	account *account
}

func (m *Manager) WithRewards(id string, fn func(rewards.Client) error) error {
	a, err := m.get(id)
	if err != nil {
		return err
	}
	a.op.Lock()
	defer a.op.Unlock()
	a.mu.Lock()
	allowed := a.wanted && a.info.Status != "stopped" && a.info.Status != "error" && a.info.Status != "reconnect_required"
	a.mu.Unlock()
	if !allowed || a.removed || m.closing.Load() {
		return errors.New("Kick account stopped or unavailable")
	}
	return fn(&rewardClient{m, a})
}
func (c *rewardClient) request(ctx context.Context, input map[string]any, authorize func(rewards.Quote) error) (rewards.Quote, rewards.Result, error) {
	cdata := c.account.credentials
	input["token"] = cdata.Token
	input["login"] = cdata.Login
	input["userId"] = mustID(cdata.ID)
	events := make(chan event, 8)
	p, err := launch(c.manager.binary, input, func(e event) {
		select {
		case events <- e:
		case <-ctx.Done():
		}
	}, func(error) {})
	if err != nil {
		return rewards.Quote{}, rewards.Result{}, err
	}
	defer p.stop()
	var quote rewards.Quote
	var result rewards.Result
	handle := func(e event) error {
		switch e.Type {
		case "reward-quote":
			if e.Quote != nil {
				quote = *e.Quote
			}
		case "reward-ready":
			if authorize == nil {
				return errors.New("authorization unavailable")
			}
			if e.Quote == nil {
				return errors.New("fresh quote unavailable")
			}
			if err := authorize(*e.Quote); err != nil {
				return err
			}
			return p.send(map[string]any{"action": "authorize", "transactionId": input["transactionId"]})
		case "reward-result":
			result = rewards.Result{State: e.State, Reason: e.Message}
		case "error":
			return errors.New("Kick reward verification or delivery unavailable")
		}
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return quote, result, ctx.Err()
		case e := <-events:
			if err := handle(e); err != nil {
				return quote, result, err
			}
		case <-p.done:
			for len(events) > 0 {
				if err := handle(<-events); err != nil {
					return quote, result, err
				}
			}
			if p.err != nil {
				return quote, result, errors.New("Kick reward helper exited")
			}
			return quote, result, nil
		}
	}
}
func (c *rewardClient) Read(ctx context.Context, channel string) (rewards.Quote, error) {
	quote, _, err := c.request(ctx, map[string]any{"action": "reward-read", "channel": channel}, nil)
	return quote, err
}
func (c *rewardClient) Redeem(ctx context.Context, quote rewards.Quote, transaction string, authorize func(rewards.Quote) error) rewards.Result {

	_, result, err := c.request(ctx, map[string]any{"action": "reward-redeem", "channel": quote.Channel, "reward": quote.Reward, "transactionId": transaction, "channelId": quote.ChannelID, "reserve": quote.Reserve}, authorize)
	if err != nil {
		return rewards.Result{State: "uncertain", Reason: "Kick delivery or verification unavailable; inspect operation"}
	}
	return result
}
