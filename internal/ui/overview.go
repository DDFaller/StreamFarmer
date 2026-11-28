package ui

import (
	"fmt"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"streampoint.farmer/internal/profiles"
	"strings"
	"time"
)

func (m ProfilesModel) summaryView() string {
	summary := fmt.Sprintf("%d/%d profiles running · %d active streams", m.overview.RunningProfiles, m.overview.TotalProfiles, m.overview.ActiveStreams)
	if m.overview.UpdatingProfiles > 0 {
		summary = fmt.Sprintf("%d/%d profiles running · %d known active streams · %d updating", m.overview.RunningProfiles, m.overview.TotalProfiles, m.overview.ActiveStreams, m.overview.UpdatingProfiles)
	}
	return subtitleStyle.Width(max(1, m.width)).Render(summary)
}
func (m ProfilesModel) overviewGroupRows(profile profiles.OverviewProfile) []string {
	user := profile.Login
	if profile.ID == m.selected && (profile.Platform == m.platform || profile.Platform == "" && m.platform == "twitch") {
		user = "[" + user + "]"
	}
	if profile.Platform != "" {
		user = profile.Platform + "/" + user
	}
	status := strings.ReplaceAll(profile.Status, "_", " ")
	if profile.Updating {
		status += " · updating"
	}
	if profile.LastKnown {
		status += " · last known"
	}
	rows := []string{titleStyle.Render(user) + "  " + profileStatus(status)}
	if profile.Error != "" {
		rows = append(rows, offlineStyle.Render(ansi.Truncate(profile.Error, max(1, m.width), "…")))
	}
	names := []string{}
	for _, stream := range profile.Streams {
		mode := map[string]string{"points": "Points", "drops": "Drops", "both": "Points + Drops"}[stream.Mode]
		names = append(names, stream.Login+" ("+mode+")")
	}
	if len(names) > 0 {
		rows = append(rows, subtitleStyle.Render(" Active: "+strings.Join(names, ", ")))
	}
	for _, channel := range profile.Channels {
		gain, balance, verified := "—", "—", "—"
		if channel.Gain != nil {
			gain = fmt.Sprint(*channel.Gain)
		}
		if channel.Balance != nil {
			balance = fmt.Sprint(*channel.Balance)
		}
		if channel.VerifiedAt != nil {
			verified = time.UnixMilli(*channel.VerifiedAt).Local().Format("15:04:05")
		}
		if channel.LastKnown {
			verified += " last known"
		}
		if m.width < 78 {
			rows = append(rows, " "+channel.Login+" · Gain "+gain+" · Balance "+balance, " Verified "+verified)
		} else {
			nameWidth := max(16, m.width-55)
			rows = append(rows, " "+padCell(ansi.Truncate(channel.Login, nameWidth, "…"), nameWidth, false)+padCell(gain, 12, true)+padCell(balance, 14, true)+"  "+verified)
		}
	}
	if len(profile.Channels) == 0 {
		rows = append(rows, subtitleStyle.Render(" No channel data"))
	}
	rows = append(rows, "")
	out := []string{}
	for _, row := range rows {
		out = append(out, strings.Split(lipgloss.NewStyle().Width(max(1, m.width)).Render(row), "\n")...)
	}
	return out
}
func (m ProfilesModel) overviewRows() []string {
	rows := []string{}
	for _, profile := range m.overview.Profiles {
		rows = append(rows, m.overviewGroupRows(profile)...)
	}
	return rows
}
func (m ProfilesModel) overviewView() string {
	lines := []string{titleStyle.Render(" Overview ")}
	if len(m.overview.Profiles) == 0 {
		return strings.Join(append(lines, "No users yet. Press U to add a user."), "\n")
	}
	if m.width >= 78 {
		nameWidth := max(16, m.width-55)
		lines = append(lines, tableHeaderStyle.Render(" "+padCell("CHANNEL", nameWidth, false)+padCell("GAIN", 12, true)+padCell("BALANCE", 14, true)+"  LAST VERIFIED"))
	}
	rows := m.overviewRows()
	limit := m.overviewLimit()
	start := min(max(0, m.overviewScroll), max(0, len(rows)-limit))
	end := min(len(rows), start+limit)
	lines = append(lines, rows[start:end]...)
	if len(rows) > limit {
		lines = append(lines, subtitleStyle.Render(fmt.Sprintf("PgUp/PgDn · rows %d–%d/%d", start+1, end, len(rows))))
	}
	lines = append(lines, helpStyle.Render(" ↑↓ select account · Enter streams/logs · 0 overview"))
	return lipgloss.NewStyle().Width(max(1, m.width)).Render(strings.Join(lines, "\n"))
}
func (m ProfilesModel) overviewLimit() int {
	return max(1, m.height-lipgloss.Height(m.profileHeader())-lipgloss.Height(m.summaryView())-lipgloss.Height(m.profileHelp())-11)
}
func (m ProfilesModel) detailHeight() int {
	return max(3, m.height-lipgloss.Height(m.profileHeader())-lipgloss.Height(m.summaryView())-lipgloss.Height(m.profileHelp())-6)
}
func (m ProfilesModel) profileTabs() string {
	tabs := []struct {
		key, label string
		active     bool
	}{{"0", "Overview", m.showOverview}, {"1", "Channels", !m.showOverview && !m.showRewards && ((m.platform == "kick" && m.kickTab == tabChannels) || (m.platform != "kick" && m.current.activeTab == tabChannels))}}
	if m.platform != "kick" {
		tabs = append(tabs, struct {
			key, label string
			active     bool
		}{"2", "Drops", !m.showOverview && !m.showRewards && m.current.activeTab == tabDrops})
	}
	helpKey := "3"
	if m.platform == "kick" {
		helpKey = "2"
	}
	tabs = append(tabs, struct {
		key, label string
		active     bool
	}{helpKey, "Help", !m.showOverview && !m.showRewards && ((m.platform == "kick" && m.kickTab == tabHelp) || (m.platform != "kick" && m.current.activeTab == tabHelp))})
	tabs = append(tabs, struct {
		key, label string
		active     bool
	}{"4", "Rewards", m.showRewards})
	parts := []string{}
	for _, tab := range tabs {
		style := tabInactiveStyle
		if tab.active {
			style = tabActiveStyle
		}
		parts = append(parts, style.Render(tab.key+" "+tab.label))
	}
	return lipgloss.NewStyle().Width(max(1, m.width)).Render(strings.Join(parts, ""))
}
func (m *ProfilesModel) moveOverviewSelection(step int) {
	index := 0
	for i, p := range m.overview.Profiles {
		if p.ID == m.selected && p.Platform == m.platform {
			index = i
		}
	}
	if len(m.overview.Profiles) == 0 {
		return
	}
	index = max(0, min(len(m.overview.Profiles)-1, index+step))
	profile := m.overview.Profiles[index]
	m.platform = profile.Platform
	if m.platform == "" {
		m.platform = "twitch"
	}
	m.selected = profile.ID
	m.frameUser = ""
	row := 0
	for i := 0; i < index; i++ {
		row += len(m.overviewGroupRows(m.overview.Profiles[i]))
	}
	if row < m.overviewScroll || row >= m.overviewScroll+m.overviewLimit() {
		m.overviewScroll = row
	}
}
func (m ProfilesModel) profileHelp() string {
	if m.width < 78 {
		return helpStyle.Width(max(1, m.width)).Render("0 overview · P platform · U add · R reconnect\n[ / ] account · S start/stop · X remove · q quit")
	}
	keys := []struct{ key, label string }{{"0", "Overview"}, {"P", "Platform (" + m.platform + ")"}, {"U", "Add user"}, {"[ / ]", "Switch user"}, {"R", "Reconnect"}, {"S", "Start/stop"}, {"X", "Remove user"}, {"q", "Quit"}}
	parts := []string{}
	for _, key := range keys {
		parts = append(parts, helpKeyStyle.Render(key.key)+" "+helpStyle.Render(key.label))
	}
	return lipgloss.NewStyle().Width(m.width).Render(strings.Join(parts, "  |  "))
}

func profileStatus(status string) string {
	switch status {
	case "running":
		return onlineStyle.Render(status)
	case "error", "reconnect required":
		return offlineStyle.Render(status)
	case "connecting", "starting", "paused":
		return watchingStyle.Render(status)
	default:
		return subtitleStyle.Render(status)
	}
}
