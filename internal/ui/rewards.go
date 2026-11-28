package ui

import (
	"context"
	"fmt"
	tea "github.com/charmbracelet/bubbletea"
	"streampoint.farmer/internal/rewards"
	"strconv"
	"strings"
	"time"
)

func number(value *int64) string {
	if value == nil {
		return "—"
	}
	return fmt.Sprint(*value)
}
func (m ProfilesModel) rewardsView() string {
	if m.manager.Rewards == nil {
		return "Rewards storage unavailable; spending paused"
	}
	if m.selected == "" {
		return "Add an account to configure its rewards."
	}
	status, err := m.manager.Rewards.Snapshot(m.platform, m.selected)
	if err != nil {
		return err.Error()
	}
	p := status.Policy
	enabled := "disabled"
	if p.Enabled {
		enabled = "enabled"
	}
	kind := p.Type
	if kind == "" {
		kind = "not selected"
	}
	stamp := func(at int64) string {
		if at <= 0 {
			return "not checked"
		}
		return time.UnixMilli(at).Local().Format("02 Jan 15:04:05")
	}
	box := func(title string, lines []string) string {
		content := titleStyle.Render(title) + "\n\n" + strings.Join(lines, "\n")
		return logBorderStyle.Width(max(1, m.width-2)).Padding(0, 1).Render(content)
	}
	policy := []string{
		fmt.Sprintf("Automation: %s · Preferred boost: %s", enabled, kind),
		"Max cost          " + number(p.MaxCost),
		"UTC daily limit   " + number(p.DailyLimit),
		"Keep per channel  " + number(p.Reserve),
		fmt.Sprintf("Spent / reserved  %d", status.Spent),
		"", status.Message, "",
		"Link this platform account in PokeIdle. Platform acceptance does not verify game credit.",
	}
	checks := map[string]rewards.ChannelCheck{}
	catalogues := map[string]rewards.Quote{}
	channels := []string{}
	for _, check := range status.Checks {
		checks[check.Channel] = check
		channels = append(channels, check.Channel)
	}
	for _, q := range status.Catalogues {
		catalogues[q.Channel] = q
		if _, ok := checks[q.Channel]; !ok {
			channels = append(channels, q.Channel)
		}
	}
	boosts := []string{}
	for _, channel := range channels {
		check, checked := checks[channel]
		q, saved := catalogues[channel]
		state := check.State
		if !checked {
			state = "not checked this session"
		}
		boosts = append(boosts, subtitleStyle.Render(channel+" · "+state))
		if check.Error != "" {
			boosts = append(boosts, "  "+check.Error)
		}
		if check.AttemptedAt > 0 {
			boosts = append(boosts, "  Checked "+stamp(check.AttemptedAt))
		}
		if !saved {
			boosts = append(boosts, "  No verified catalogue.", "")
			continue
		}
		stale := check.State != "ok" || time.Since(time.UnixMilli(q.VerifiedAt)) > 90*time.Second
		label := ""
		if stale {
			label = " · stale"
		}
		boosts = append(boosts, fmt.Sprintf("  Balance %d · verified %s%s", q.Balance, stamp(q.VerifiedAt), label))
		for _, r := range q.Rewards {
			availability := r.Reason
			if stale {
				availability = "Unverified (cached)"
			} else if r.Available {
				availability = "Available"
			} else if availability == "" {
				availability = "Unavailable"
			}
			boosts = append(boosts, fmt.Sprintf("  %s · %d points · %d min · %s", r.Title, r.Cost, r.Minutes, availability))
		}
		if len(q.Rewards) == 0 {
			boosts = append(boosts, "  No matching PokeIdle boosts.")
		}
		boosts = append(boosts, "")
	}
	if len(channels) == 0 {
		boosts = append(boosts, "No catalogue yet. Press f to check availability without spending.")
	}
	history := []string{}
	for _, op := range status.History {
		history = append(history, fmt.Sprintf("%s · %s · %s · %d points", stamp(op.At), op.Channel, op.Type, op.Cost), "  "+op.State+" · "+op.Reason, "  Operation: "+op.ID, "")
	}
	if len(history) == 0 {
		history = append(history, "No redemptions yet.")
	}
	content := box("Reward policy", policy) + "\n\n" + box("Available boosts", boosts) + "\n\n" + box("Redemption history", history)
	wrapped := strings.Split(content, "\n")
	limit := max(1, m.detailHeight()-3)
	start := min(m.rewardScroll, max(0, len(wrapped)-limit))
	end := min(len(wrapped), start+limit)
	return strings.Join(wrapped[start:end], "\n") + "\n" + helpStyle.Width(max(1, m.width)).Render("t boost · b max cost · d day limit · r reserve · Space enable/disable · f check · u reconcile · ↑↓ scroll")
}
func (m *ProfilesModel) rewardKey(key string) (tea.Cmd, bool) {
	if !m.showRewards {
		return nil, false
	}
	if m.manager.Rewards == nil {
		m.notice = "Rewards storage unavailable"
		return nil, true
	}
	if key == "up" {
		m.rewardScroll = max(0, m.rewardScroll-1)
		m.refresh(nil)
		return nil, true
	}
	if key == "down" {
		m.rewardScroll++
		m.refresh(nil)
		return nil, true
	}
	if key == "f" {
		manager, platform, id := m.manager, m.platform, m.selected
		m.notice = "Checking catalogues without spending…"
		return func() tea.Msg {
			return profileResult{err: manager.CheckRewards(context.Background(), platform, id, false)}
		}, true
	}
	if key == "b" || key == "d" || key == "r" || key == "u" {
		m.rewardEdit = key
		m.login = true
		m.credential = nil
		return nil, true
	}
	if key != "t" && key != " " {
		return nil, false
	}
	status, err := m.manager.Rewards.Snapshot(m.platform, m.selected)
	if err != nil {
		m.notice = err.Error()
		return nil, true
	}
	p := status.Policy
	if key == "t" {
		switch p.Type {
		case "xp":
			p.Type = "capture"
		case "capture":
			p.Type = "shiny"
		default:
			p.Type = "xp"
		}
	} else {
		p.Enabled = !p.Enabled
	}
	if err = m.manager.Rewards.SavePolicy(m.platform, m.selected, p); err != nil {
		m.notice = err.Error()
	} else {
		m.notice = "Reward policy saved"
	}
	m.refresh(nil)
	return nil, true
}
func (m *ProfilesModel) saveRewardInput(input string) {
	key := m.rewardEdit
	m.rewardEdit = ""
	m.login = false
	if key == "u" {
		fields := strings.Fields(input)
		if len(fields) != 2 {
			m.notice = "Enter operation ID followed by accepted or not_sent after checking the platform."
			return
		}
		if err := m.manager.Rewards.Resolve(m.platform, m.selected, fields[0], fields[1]); err != nil {
			m.notice = err.Error()
		} else {
			m.notice = "Operation reconciled"
		}
		return
	}
	n, err := strconv.ParseInt(input, 10, 64)
	if err != nil {
		m.notice = "Enter a whole number of points"
		return
	}
	status, err := m.manager.Rewards.Snapshot(m.platform, m.selected)
	if err != nil {
		m.notice = err.Error()
		return
	}
	p := status.Policy
	switch key {
	case "b":
		p.MaxCost = &n
	case "d":
		p.DailyLimit = &n
	case "r":
		p.Reserve = &n
	}
	if err = m.manager.Rewards.SavePolicy(m.platform, m.selected, p); err != nil {
		m.notice = err.Error()
	} else {
		m.notice = "Reward policy saved"
	}
}
