package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/hemelo/filenotify/internal/watcher"
)

var (
	// -- Colors & Theme --
	primaryColor   = lipgloss.Color("63")  // Deep Blue/Purple
	secondaryColor = lipgloss.Color("86")  // Aqua
	textColor      = lipgloss.Color("252") // White-ish
	subTextColor   = lipgloss.Color("241") // Gray
	dangerColor    = lipgloss.Color("196") // Red
	successColor   = lipgloss.Color("42")  // Green
	warningColor   = lipgloss.Color("214") // Orange/Yellow

	// -- Header --
	headerStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#FFFFFF")).
			Background(primaryColor).
			Bold(true).
			Padding(0, 1)

	// -- Footer --
	footerStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#AAAAAA")).
			Background(lipgloss.Color("#202020")).
			Padding(0, 1)

	// -- Cards (Common) --
	cardStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(subTextColor).
			Padding(0, 1).
			MarginBottom(1)

	// -- Specific Cards --
	statusRunningStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#000000")).
				Background(successColor).
				Bold(true).
				Padding(0, 1)

	statusPausedStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#000000")).
				Background(warningColor).
				Bold(true).
				Padding(0, 1)

	metricTitleStyle = lipgloss.NewStyle().Foreground(subTextColor)
	metricValueStyle = lipgloss.NewStyle().Foreground(secondaryColor).Bold(true).Transform(strings.ToUpper)

	// -- Viewport --
	viewportStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(subTextColor).
			Padding(0, 0)
)

func (m Model) View() string { //nolint:gocritic // Implements tea.Model interface
	if m.quitting {
		return "Bye!\n"
	}

	if !m.ready {
		return "\n  Initializing..."
	}

	// 1. Header
	header := m.headerView()

	// 2. Main Body (Split View)
	// Left Panel (Fixed Width ~30 chars)
	leftPanel := lipgloss.JoinVertical(lipgloss.Left,
		m.statusCardView(),
		m.metricsCardView(),
		m.configCardView(),
	)

	// Right Panel (Remaining Width)
	// We need to ensure the viewport fits the remaining space
	// m.viewport.Width is already calculated in Update()
	rightPanel := viewportStyle.
		Width(m.viewport.Width). // Viewport width typically includes its content
		Render(m.viewport.View())

	body := lipgloss.JoinHorizontal(lipgloss.Top,
		lipgloss.NewStyle().MarginRight(1).Render(leftPanel),
		rightPanel,
	)

	// 3. Footer
	footer := m.footerView()

	// 4. Assembly
	return lipgloss.JoinVertical(lipgloss.Left,
		header,
		body,
		footer,
	)
}

func (m *Model) headerView() string {
	title := " FILE MONITOR "
	// Fill width
	// We don't have exact terminal width easily without storing it in Model from WindowSizeMsg
	// But we can approximate using viewport width + left panel width (approx 35)

	return headerStyle.
		Width(m.viewport.Width + 35).
		Render(title)
}

func (m *Model) footerView() string {
	help := "q: Quit • s: Stop/Start • c: Clear Logs"
	return footerStyle.
		Width(m.viewport.Width + 35).
		Render(help)
}

func (m *Model) statusCardView() string {
	status := "RUNNING"
	style := statusRunningStyle
	if !m.monitoring {
		status = "PAUSED"
		style = statusPausedStyle
	}

	content := lipgloss.JoinVertical(lipgloss.Center,
		"WATCHER STATUS",
		"",
		style.Render(status),
		"",
		m.spinner.View(),
	)

	return cardStyle.Width(30).Render(content)
}

func (m *Model) metricsCardView() string {
	content := lipgloss.JoinVertical(lipgloss.Left,
		metricTitleStyle.Render("TOTAL EVENTS"),
		metricValueStyle.Render(fmt.Sprintf("%d", m.totalEvents)),
		"",
		metricTitleStyle.Render("TOTAL ERRORS"),
		lipgloss.NewStyle().Foreground(dangerColor).Bold(true).Render(fmt.Sprintf("%d", m.totalErrors)),
	)
	return cardStyle.Width(30).Render(content)
}

func (m *Model) configCardView() string {
	// Truncate path if too long
	path := m.BaseDir
	if len(path) > 25 {
		path = "..." + path[len(path)-22:]
	}

	// Filter Status
	filterStatus := "Default Rules"
	if m.HasCustomFilter {
		filterStatus = "Custom (.monitorignore)"
	}

	content := lipgloss.JoinVertical(lipgloss.Left,
		metricTitleStyle.Render("WATCHING"),
		lipgloss.NewStyle().Foreground(textColor).Render(path),
		"",
		metricTitleStyle.Render("FILTERS"),
		lipgloss.NewStyle().Foreground(subTextColor).Render(filterStatus),
	)
	return cardStyle.Width(30).Render(content)
}

// formatEventLog creates a colored string for the log line
func formatEventLog(e watcher.Event) string {
	var prefix string
	var style lipgloss.Style

	switch e.Type {
	case watcher.EventCreated:
		prefix = "+"
		style = lipgloss.NewStyle().Foreground(successColor)
	case watcher.EventRemoved:
		prefix = "-"
		style = lipgloss.NewStyle().Foreground(dangerColor)
	case watcher.EventModified:
		prefix = "~"
		style = lipgloss.NewStyle().Foreground(secondaryColor) // Aqua
	case watcher.EventError:
		prefix = "!"
		style = lipgloss.NewStyle().Foreground(dangerColor).Bold(true)
	default:
		prefix = "?"
		style = lipgloss.NewStyle().Foreground(subTextColor)
	}

	timeStr := lipgloss.NewStyle().Foreground(subTextColor).Render(e.Time.Format("15:04:05"))
	typeStr := style.Width(4).Render(string(e.Type)[:min(4, len(e.Type))])
	icon := style.Render(prefix)
	path := lipgloss.NewStyle().Foreground(textColor).Render(e.FilePath)

	return fmt.Sprintf("%s %s %s %s", timeStr, icon, typeStr, path)
}
