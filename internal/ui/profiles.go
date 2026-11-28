package ui

import (
	"encoding/json"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"streampoint.farmer/internal/config"
	"streampoint.farmer/internal/farmer"
	"streampoint.farmer/internal/profiles"
	"streampoint.farmer/internal/streamers"
	"streampoint.farmer/internal/twitch"
)

type profileResult struct {
	selected      string
	err           error
	loginComplete bool
}

// ProfilesModel retains the full per-account terminal UI under an account bar.
type ProfilesModel struct {
	channelCursor  int
	manager        *profiles.Manager
	accounts       []profiles.Info
	overview       profiles.Overview
	overviewScroll int
	showOverview   bool
	showRewards    bool
	rewardScroll   int
	rewardEdit     string
	platform       string
	kickTab        tabID
	kickScroll     int
	targetAction   string
	removeAccount  bool
	targets        bool
	selected       string
	current        Model
	frame          string
	frameUser      string
	width, height  int
	login, busy    bool
	reconnect      string
	credential     []rune
	notice         string
}

func NewProfilesModel(manager *profiles.Manager) ProfilesModel {
	m := ProfilesModel{manager: manager, platform: "twitch", showOverview: true, width: 120, height: 40}
	m.refresh(nil)
	return m
}
func (m ProfilesModel) Init() tea.Cmd { return tea.Batch(tickCmd(), tea.WindowSize()) }

func (m *ProfilesModel) refresh(msg tea.Msg) tea.Cmd {
	if m.platform == "" {
		m.platform = "twitch"
	}
	m.overview = m.manager.Overview()
	m.accounts = make([]profiles.Info, 0, len(m.overview.Profiles))
	for _, row := range m.overview.Profiles {
		if row.Platform == m.platform || (row.Platform == "" && m.platform == "twitch") {
			m.accounts = append(m.accounts, row.Info)
		}
	}
	m.overviewScroll = min(m.overviewScroll, max(0, len(m.overviewRows())-m.overviewLimit()))
	found := false
	for _, account := range m.accounts {
		if account.ID == m.selected {
			found = true
		}
	}
	if !found {
		m.selected = ""
		if len(m.accounts) > 0 {
			m.selected = m.accounts[0].ID
		}
	}
	if m.frameUser != m.selected {
		m.frameUser = m.selected
		m.current = Model{}
		m.frame = ""
	}
	if m.showRewards && !m.login {
		m.frame = m.rewardsView()
		return nil
	}
	if m.showOverview && !m.login {
		m.frame = ""
		return nil
	}
	if m.platform == "kick" {
		m.current = Model{}
		m.frame = m.kickView()
		return nil
	}

	for _, account := range m.accounts {
		if account.ID != m.selected || account.Status != "running" {
			continue
		}
		var command tea.Cmd
		draw := func(f *farmer.Farmer) {
			if m.current.farmer != f {
				activeTab := m.current.activeTab
				m.current = NewModel(f)
				m.current.activeTab = activeTab
			}
			m.current.width = m.width
			m.current.height = m.detailHeight()
			if msg != nil {
				next, cmd := m.current.Update(msg)
				m.current = next.(Model)
				command = cmd
			}
			m.frame = m.current.viewBody()
		}
		// Skip busy accounts during redraws without dropping explicit key input.
		if msg == nil {
			if !m.manager.TryWithFarmer(m.selected, draw) {
				return nil
			}
		} else if err := m.manager.WithFarmer(m.selected, draw); err != nil {
			m.notice = err.Error()
		}
		return command
	}
	if m.current.activeTab == tabHelp {
		m.frame = renderHelpScreen()
	} else {
		m.frame = ""
	}
	return nil
}

func preferenceState(cfg *config.Config) string {
	snapshot, err := cfg.Clone("")
	if err != nil {
		return ""
	}
	data, _ := json.Marshal(snapshot)
	return string(data)
}

func (m ProfilesModel) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := message.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.width = msg.Width
		}
		if msg.Height > 0 {
			m.height = msg.Height
		}
		return m, m.refresh(nil)
	case tickMsg:
		m.refresh(nil)
		return m, tickCmd()
	case profileResult:
		if msg.loginComplete {
			m.busy = false
		}
		if msg.selected != "" {
			m.selected = msg.selected
			m.login = false
			m.reconnect = ""
			m.current = Model{}
		}
		m.notice = ""
		if msg.err != nil {
			m.notice = msg.err.Error()
		}
		m.refresh(nil)
		return m, nil
	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		if m.login {
			if m.busy {
				return m, nil
			}
			if m.targets && m.targetAction == "add" {
				entries := streamers.List("kick", string(m.credential))
				switch msg.String() {
				case "up":
					m.channelCursor = max(-1, m.channelCursor-1)
					return m, nil
				case "down":
					m.channelCursor = min(len(entries)-1, m.channelCursor+1)
					return m, nil
				}
			}
			switch msg.Type {
			case tea.KeyEsc:
				m.login = false
				m.targets = false
				m.removeAccount = false
				m.rewardEdit = ""
				m.targetAction = ""
				m.credential = nil
				m.notice = ""
				m.reconnect = ""
			case tea.KeyBackspace:
				m.channelCursor = -1
				if len(m.credential) > 0 {
					m.credential = m.credential[:len(m.credential)-1]
				}
			case tea.KeyEnter:
				input := strings.TrimSpace(string(m.credential))
				if m.targets && m.targetAction == "add" {
					entries := streamers.List("kick", input)
					if m.channelCursor >= 0 && m.channelCursor < len(entries) {
						input = entries[m.channelCursor].Login
					}
				}
				m.channelCursor = -1
				m.credential = nil
				if m.rewardEdit != "" {
					m.saveRewardInput(input)
					m.refresh(nil)
					return m, nil
				}
				if m.removeAccount {
					if input != "REMOVE" {
						m.notice = "Type REMOVE to confirm, or Esc to cancel."
						return m, nil
					}
					manager, id, platform := m.manager, m.selected, m.platform
					m.removeAccount = false
					m.login = false
					return m, func() tea.Msg {
						var err error
						if platform == "kick" {
							err = manager.Kick.Remove(id)
						} else {
							err = manager.Remove(id)
						}
						return profileResult{err: err}
					}
				}
				if input == "" && !m.targets {
					m.notice = "Paste a login credential first."
					return m, nil
				}
				if m.targets {
					settings := m.manager.Kick.Settings()
					if m.targetAction == "" {
						settings.Channels = []string{}
					}
					if input != "" {
						for _, target := range strings.Split(input, ",") {
							target = strings.TrimSpace(target)
							if m.targetAction == "remove" {
								next := []string{}
								for _, channel := range settings.Channels {
									if channel != target {
										next = append(next, channel)
									}
								}
								settings.Channels = next
							} else {
								settings.Channels = append(settings.Channels, target)
							}
						}
					}
					manager := m.manager
					m.targets = false
					m.targetAction = ""
					m.login = false
					return m, func() tea.Msg { return profileResult{err: manager.Kick.Update(settings)} }
				}
				m.busy = true
				m.notice = "Verifying " + m.platform + " user…"
				manager, target, platform := m.manager, m.reconnect, m.platform
				return m, func() tea.Msg {
					if platform == "kick" {
						if target != "" {
							return profileResult{selected: target, err: manager.Kick.Reconnect(target, input), loginComplete: true}
						}
						info, err := manager.Kick.Add(input)
						if err != nil {
							return profileResult{err: err, loginComplete: true}
						}
						return profileResult{selected: info.ID, err: manager.Kick.Start(info.ID), loginComplete: true}
					}
					if target != "" {
						return profileResult{selected: target, err: manager.Reconnect(target, input), loginComplete: true}
					}
					info, err := manager.Add(input)
					if err != nil {
						return profileResult{err: err, loginComplete: true}
					}
					return profileResult{selected: info.ID, err: manager.Start(info.ID), loginComplete: true}
				}
			case tea.KeyRunes:
				runes := msg.Runes
				if msg.Paste {
					runes = []rune(strings.TrimSpace(string(runes)))
				}
				if len(m.credential)+len(runes) <= 16*1024 {
					m.credential = append(m.credential, runes...)
					m.channelCursor = -1
				} else {
					m.notice = "Login URL is too long."
				}
			}
			return m, nil
		}
		if m.current.inputMode == inputNone {
			if command, handled := m.rewardKey(msg.String()); handled {
				return m, command
			}
			switch msg.String() {
			case "pgup", "pgdown":
				page := m.overviewLimit()
				if msg.String() == "pgup" {
					m.overviewScroll = max(0, m.overviewScroll-page)
				} else {
					m.overviewScroll = min(max(0, len(m.overviewRows())-page), m.overviewScroll+page)
				}
				return m, nil
			case "P":
				if m.manager.Kick != nil {
					if m.platform == "kick" {
						m.platform = "twitch"
					} else {
						m.platform = "kick"
					}
					m.selected = ""
					m.frameUser = ""
					m.refresh(nil)
				}
				return m, nil
			case "a", "d":
				if m.platform == "kick" {
					m.targets = true
					m.login = true
					m.credential = nil
					m.targetAction = "add"
					m.channelCursor = -1
					if msg.String() == "d" {
						m.targetAction = "remove"
					}
					return m, nil
				}
			case "0", "1", "2", "3", "4", "tab", "shift+tab":
				active := 0
				if m.showRewards {
					active = 4
				} else if !m.showOverview {
					active = 1
					if m.platform == "kick" {
						if m.kickTab == tabHelp {
							active = 2
						}
					} else {
						active = int(m.current.activeTab) + 1
					}
				}
				if msg.String() == "tab" || msg.String() == "shift+tab" {
					order := []int{0, 1, 2, 3, 4}
					if m.platform == "kick" {
						order = []int{0, 1, 2, 4}
					}
					index := 0
					for i, value := range order {
						if value == active {
							index = i
						}
					}
					step := 1
					if msg.String() == "shift+tab" {
						step = -1
					}
					active = order[(index+step+len(order))%len(order)]
				} else {
					active = int(msg.String()[0] - '0')
				}
				m.showOverview = active == 0
				m.showRewards = active == 4
				if !m.showOverview && !m.showRewards {
					if m.platform == "kick" {
						m.kickTab = tabChannels
						if active >= 2 {
							m.kickTab = tabHelp
						}
					} else {
						m.current.activeTab = tabID(active - 1)
					}
				}
				m.refresh(nil)
				return m, nil

			case "enter":
				if m.showOverview {
					m.showOverview = false
					m.current.activeTab = tabChannels
					m.kickTab = tabChannels
					m.refresh(nil)
					return m, nil
				}

			case "up", "down":
				if m.showOverview {
					step := 1
					if msg.String() == "up" {
						step = -1
					}
					m.moveOverviewSelection(step)
					m.refresh(nil)
					return m, nil
				}
				if m.platform == "kick" {
					if msg.String() == "up" {
						m.kickScroll = max(0, m.kickScroll-1)
					} else {
						m.kickScroll++
					}
					m.refresh(nil)
					return m, nil
				}
			case "C":
				if m.platform == "kick" {
					m.targets = true
					m.targetAction = ""
					m.login = true
					m.credential = []rune(strings.Join(m.manager.Kick.Settings().Channels, ","))
				}
				return m, nil
			case "X":
				if m.selected != "" {
					m.removeAccount = true
					m.login = true
					m.credential = nil
					m.notice = ""
				}
				return m, nil
			case "q":
				return m, tea.Quit
			case "U", "R":
				if msg.String() == "R" && m.selected == "" {
					return m, nil
				}
				m.login = true
				m.credential = nil
				m.notice = ""
				m.reconnect = ""
				if msg.String() == "R" {
					m.reconnect = m.selected
				}
				return m, nil
			case "[", "]":
				if len(m.accounts) > 0 {
					index := 0
					for i, account := range m.accounts {
						if account.ID == m.selected {
							index = i
						}
					}
					step := 1
					if msg.String() == "[" {
						step = -1
					}
					m.selected = m.accounts[(index+step+len(m.accounts))%len(m.accounts)].ID
					m.current = Model{}
					m.notice = ""
					m.refresh(nil)
				}
				return m, nil
			case "S":
				for _, account := range m.accounts {
					if account.ID == m.selected {
						manager, id, running, platform := m.manager, m.selected, account.Status == "running" || account.Status == "connecting" || account.Status == "waiting", m.platform
						return m, func() tea.Msg {
							var err error
							if platform == "kick" {
								if running {
									err = manager.Kick.Stop(id)
								} else {
									err = manager.Kick.Start(id)
								}
								return profileResult{err: err}
							}
							if running {
								err = manager.Stop(id)
							} else {
								err = manager.Start(id)
							}
							return profileResult{err: err}
						}
					}
				}
				return m, nil
			}
		}
		before := preferenceState(m.manager.Shared)
		cmd := m.refresh(msg)
		if before != preferenceState(m.manager.Shared) {
			manager := m.manager
			sync := func() tea.Msg {
				failures := manager.Sync()
				if len(failures) > 0 {
					return profileResult{err: fmt.Errorf("shared preferences saved; some accounts need attention: %v", failures)}
				}
				return profileResult{}
			}
			return m, tea.Batch(cmd, sync)
		}
		return m, cmd
	default:
		return m, m.refresh(message)
	}
}

func (m ProfilesModel) View() string {
	header := m.profileHeader() + "\n" + m.summaryView()
	help := m.profileHelp()
	var body string
	if m.login {
		title := "Add Twitch user"
		if m.reconnect != "" {
			title = "Reconnect Twitch user"
		}
		link := twitch.BrowserLoginURL(twitch.ClientAndroid.ClientID) + "&force_verify=true"
		body = title + "\n\nOpen this link in the browser profile for the intended Twitch user:\n" + link + "\n\nPaste the returned Twitch URL (hidden), then press Enter. Esc cancels.\n"
		if m.platform == "kick" {
			body = "Kick login: paste the browser session_token (hidden), then Enter. Esc cancels.\n"
		}
		if m.targets {
			body = "Kick targets: comma-separated channel slugs; empty waits. Enter saves, Esc cancels.\n" + string(m.credential)
		}
		if m.targets && m.targetAction != "" {
			body = titleStyle.Render(" Kick "+m.targetAction+" channel ") + "\nChannel login: " + string(m.credential) + "\nEnter saves · Esc cancels"
		}
		if m.targets && m.targetAction == "add" {
			body += "\n\n" + channelSuggestions("kick", string(m.credential), m.channelCursor, max(1, m.width-4))
		}
		if m.rewardEdit != "" {
			label := map[string]string{"b": "Maximum points per redemption", "d": "Maximum points per UTC day", "r": "Minimum points to keep per channel", "u": "Verify on the platform, then enter operation ID and accepted or not_sent"}[m.rewardEdit]
			body = titleStyle.Render(" Reward policy ") + "\n" + label + "\n" + string(m.credential) + "\nEnter saves · Esc cancels"
		}
		if m.removeAccount {
			body = titleStyle.Render(" Remove account ") + "\nDelete the selected " + m.platform + " account and saved login? Redemption history is retained.\nType REMOVE then Enter to confirm. Esc cancels.\n"
		}
		if len(m.credential) > 0 && !m.targets && m.rewardEdit == "" {
			body += "[login URL entered — hidden]"
		}
		if m.busy {
			body += "\nVerifying login…"
		}
	} else if m.showOverview {
		body = m.overviewView()
	} else if m.frame != "" {
		body = m.frame
	} else {
		body = "Start the selected user with S, reconnect with R, or add another user with U.\nChannels, game priorities, and farming preferences are shared across users."
	}
	if m.notice != "" {
		body += "\n" + m.notice
	} else {
		for _, account := range m.accounts {
			if account.ID == m.selected && account.Error != "" {
				body += "\n" + account.Error
			}
		}
	}
	if m.login {
		body = logBorderStyle.Width(max(1, m.width-2)).Render(body)
	}
	screen := lipgloss.NewStyle().Width(m.width).Render(header + "\n" + help + "\n\n" + m.profileTabs() + "\n\n" + body)
	lines := strings.Split(screen, "\n")
	if m.height > 0 && len(lines) > m.height {
		lines = lines[:m.height]
	}
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, max(1, m.width), "…")
	}
	return strings.Join(lines, "\n")
}

func RunProfiles(manager *profiles.Manager) error {
	_, err := tea.NewProgram(NewProfilesModel(manager), tea.WithAltScreen()).Run()
	return err
}
