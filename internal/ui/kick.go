package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"streampoint.farmer/internal/farmer"
	"streampoint.farmer/internal/kick"
	"streampoint.farmer/internal/resources"
)

func (m ProfilesModel) profileHeader() string {
	login := "No account"
	status := "waiting"
	for _, account := range m.accounts {
		if account.ID == m.selected {
			login = account.Login
			status = strings.ReplaceAll(account.Status, "_", " ")
		}
	}
	return ansi.Truncate(headerStyle.Render(" streampoint.farmer ")+"  "+subtitleStyle.Render(strings.Title(m.platform)+" · "+login+" · "+status), max(1, m.width), "…") + "\n" + subtitleStyle.Render(resources.Label(resources.Current()))
}
func (m ProfilesModel) kickView() string {
	if m.kickTab == tabHelp {
		return titleStyle.Render(" Kick channel points ") + "\n\n" + helpStyle.Width(max(1, m.width-2)).Render("0 Overview · 1 Channels · 2 Help\na Add channel · d Remove channel · C Edit targets · ↑↓ Scroll streams\nP Switch platform · U Add user · R Reconnect · S Start/stop · X Remove account · [ / ] Switch account\n\nUp to eight shared targets; one active stream per account. Empty targets wait. Start resumes an account paused after 30 minutes without confirmed gain.\n\nGain counts fresh positive balance changes. Balances belong to individual streamers. Unknown data displays —.")
	}
	info := kick.Info{Channels: []kick.Channel{}}
	if m.manager.Kick != nil {
		for _, login := range m.manager.Kick.Settings().Channels {
			info.Channels = append(info.Channels, kick.Channel{Login: login})
		}
		for _, account := range m.manager.Kick.List() {
			if account.ID == m.selected {
				info = account
			}
		}
	}
	available := m.detailHeight()
	sections := []string{titleStyle.Render(" Streams ")}
	rows := []string{}
	online := 0
	knownOnline := 0
	for _, channel := range info.Channels {
		status := subtitleStyle.Render("—")
		if channel.IsOnline != nil {
			knownOnline++
			if *channel.IsOnline {
				status = onlineStyle.Render("LIVE")
				online++
			} else {
				status = offlineStyle.Render("OFFLINE")
			}
		}
		if channel.Paused {
			status = watchingStyle.Render("PAUSED")
		} else if channel.Eligible != nil && !*channel.Eligible {
			status = subtitleStyle.Render("No points")
		}
		watching := subtitleStyle.Render("—")
		if channel.IsWatching {
			watching = watchingStyle.Render("ACTIVE")
		}
		viewers, balance, verified := "—", "—", "—"
		if channel.Viewers != nil {
			viewers = fmt.Sprint(*channel.Viewers)
		}
		if channel.Balance != nil {
			balance = fmt.Sprint(*channel.Balance)
		}
		if channel.VerifiedAt != nil {
			verified = time.UnixMilli(*channel.VerifiedAt).Local().Format("15:04:05")
		}
		if m.width < 80 {
			rows = append(rows, ansi.Truncate(channel.Login+" · "+status+" · "+watching, max(1, m.width-2), "…"), ansi.Truncate("  Balance "+balance+" · verified "+verified, max(1, m.width-2), "…"))
		} else {
			rows = append(rows, padCell(ansi.Truncate(channel.Login, 24, "…"), 24, false)+" "+padCell(status, 10, false)+" "+padCell(watching, 10, false)+" "+padCell(viewers, 8, true)+" "+padCell(balance, 10, true)+" "+padCell(verified, 9, false))
		}
	}
	if m.width >= 80 {
		sections = append(sections, tableHeaderStyle.Render(padCell("Channel", 24, false)+" "+padCell("Status", 10, false)+" "+padCell("Watching", 10, false)+" "+padCell("Viewers", 8, true)+" "+padCell("Balance", 10, true)+" "+padCell("Verified", 9, false)))
	}
	if len(rows) == 0 {
		rows = []string{subtitleStyle.Render(" No channels — press a to add one")}
	}
	count := min(len(rows), max(1, available/3))
	scroll := min(m.kickScroll, max(0, len(rows)-count))
	sections = append(sections, rows[scroll:scroll+count]...)
	if len(rows) > count {
		sections = append(sections, subtitleStyle.Render(fmt.Sprintf(" ↑↓ streams %d–%d of %d", scroll+1, scroll+count, len(rows))))
	}
	onlineLabel := "—"
	if knownOnline > 0 {
		onlineLabel = fmt.Sprint(online)
	}
	watched := len(info.ActiveChannels)
	sections = append(sections, "", statsBarStyle.Width(max(1, m.width-2)).Render(statLabelStyle.Render("Gain: ")+statValueStyle.Render(fmt.Sprint(info.ObservedGain))+"    "+statLabelStyle.Render(fmt.Sprintf("Online: %s/%d    Watching: %d/%d", onlineLabel, len(info.Channels), watched, kick.MaxWatchedChannels))), "")
	logs := []farmer.LogEntry{}
	for _, entry := range info.LogEntries {
		logs = append(logs, farmer.LogEntry{Time: entry.Time.Local(), Message: entry.Message})
	}
	logHeight := max(3, available-lipgloss.Height(strings.Join(sections, "\n"))-2)
	sections = append(sections, renderEventLog(logs, logHeight, m.width), helpStyle.Render(" a add channel · d remove channel · C edit targets · ↑↓ scroll · 1/2 tab"))
	return strings.Join(sections, "\n")
}
