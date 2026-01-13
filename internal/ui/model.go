package ui

import (
	"context"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/hemelo/filenotify/internal/handler"
	"github.com/hemelo/filenotify/internal/watcher"
)

type tickMsg time.Time

type Model struct {
	events  <-chan watcher.Event
	handler *handler.Handler
	ctx     context.Context

	viewport viewport.Model
	spinner  spinner.Model

	recentEvents    []watcher.Event
	logHistory      []string // Store formatted log lines
	totalEvents     int64
	totalErrors     int64
	BaseDir         string
	HasCustomFilter bool
	quitting        bool
	ready           bool
	monitoring      bool
	lastUpdated     time.Time
}

func NewModel(ctx context.Context, events <-chan watcher.Event, h *handler.Handler, baseDir string, hasCustomFilter bool) Model {
	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("205"))

	return Model{
		events:          events,
		handler:         h,
		ctx:             ctx,
		recentEvents:    make([]watcher.Event, 0),
		logHistory:      make([]string, 0),
		spinner:         s,
		monitoring:      true,
		BaseDir:         baseDir,
		HasCustomFilter: hasCustomFilter,
	}
}

func (m Model) Init() tea.Cmd { //nolint:gocritic // Implements tea.Model interface
	return tea.Batch(
		waitForEvent(m.events),
		m.spinner.Tick,
		tickCmd(),
	)
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) { //nolint:gocritic // Implements tea.Model interface
	var (
		cmd  tea.Cmd
		cmds []tea.Cmd
	)

	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			m.quitting = true
			return m, tea.Quit
		case "s":
			m.monitoring = !m.monitoring
		case "c":
			m.logHistory = []string{}
			m.viewport.SetContent("")
			m.recentEvents = []watcher.Event{}
		}
		// Forward keys to viewport (for scrolling)
		m.viewport, cmd = m.viewport.Update(msg)
		cmds = append(cmds, cmd)

	case tea.WindowSizeMsg:
		headerHeight := lipgloss.Height(m.headerView())
		footerHeight := lipgloss.Height(m.footerView())
		verticalMarginHeight := headerHeight + footerHeight

		if !m.ready {

			m.viewport = viewport.New(msg.Width, msg.Height-verticalMarginHeight)
			m.viewport.YPosition = headerHeight
			m.ready = true
		} else {
			m.viewport.Width = msg.Width
			m.viewport.Height = msg.Height - verticalMarginHeight
		}

		// Adjust viewport width for split view (Right Panel 70%)
		// Note: The View() renders borders which add 2 to width.
		// We want the content inside to fit.
		rightWidth := int(float64(msg.Width) * 0.7)
		m.viewport.Width = rightWidth - 2 // Account for borders

	case spinner.TickMsg:
		m.spinner, cmd = m.spinner.Update(msg)
		cmds = append(cmds, cmd)

	case watcher.Event:
		m.totalEvents++
		if msg.Type == watcher.EventError {
			m.totalErrors++
		}

		m.recentEvents = append(m.recentEvents, msg)
		if len(m.recentEvents) > 50 {
			m.recentEvents = m.recentEvents[1:]
		}
		m.lastUpdated = time.Now()

		if m.monitoring {

			newLine := formatEventLog(msg)
			m.logHistory = append(m.logHistory, newLine)

			m.viewport.SetContent(strings.Join(m.logHistory, "\n"))
			m.viewport.GotoBottom()
		}

		go m.handler.Handle(m.ctx, msg)

		cmds = append(cmds, waitForEvent(m.events))

	case tickMsg:
		cmds = append(cmds, tickCmd())
	}

	return m, tea.Batch(cmds...)
}

func waitForEvent(events <-chan watcher.Event) tea.Cmd {
	return func() tea.Msg {
		return <-events
	}
}

func tickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}
