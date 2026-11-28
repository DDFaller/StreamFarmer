package ui

import (
	"fmt"
	"github.com/charmbracelet/lipgloss"
	"streampoint.farmer/internal/streamers"
	"strings"
)

func channelSuggestions(platform, query string, cursor, width int) string {
	entries := streamers.List(platform, query)
	lines := []string{fmt.Sprintf("PokeIdle partners · %d matches · snapshot %s", len(entries), streamers.FetchedAt[:10])}
	start := max(0, cursor-4)
	for i := start; i < min(len(entries), start+5); i++ {
		marker := "  "
		if i == cursor {
			marker = "> "
		}
		line := marker + entries[i].Login + " · " + entries[i].Name
		if i == cursor {
			line = helpKeyStyle.Render(line)
		}
		lines = append(lines, line)
	}
	if len(entries) == 0 {
		lines = append(lines, "No matching partner. You can enter another channel.")
	}
	lines = append(lines, "↑↓ choose · Enter saves selection or typed channel · Esc cancels")
	return lipgloss.NewStyle().Width(max(1, width)).Render(strings.Join(lines, "\n"))
}
