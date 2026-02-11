package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/himakarreddy/gt/internal/ai"
)

var (
	titleStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("205"))
	selectedStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("120")).Bold(true)
	dimStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	filterStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("205"))
)

type ModelSelectModel struct {
	models   []ai.Model
	filtered []ai.Model
	cursor   int
	selected string
	filter   textinput.Model
	quitting bool
}

func NewModelSelect(models []ai.Model) ModelSelectModel {
	ti := textinput.New()
	ti.Placeholder = "type to filter models..."
	ti.Focus()
	ti.CharLimit = 100
	ti.Width = 60

	return ModelSelectModel{
		models:   models,
		filtered: models,
		filter:   ti,
	}
}

func (m ModelSelectModel) Init() tea.Cmd {
	return textinput.Blink
}

func (m ModelSelectModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q":
			m.quitting = true
			return m, tea.Quit
		case "enter":
			if len(m.filtered) > 0 {
				m.selected = m.filtered[m.cursor].ID
			}
			return m, tea.Quit
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(m.filtered)-1 {
				m.cursor++
			}
		}
	}

	var cmd tea.Cmd
	m.filter, cmd = m.filter.Update(msg)

	// filter models
	query := strings.ToLower(m.filter.Value())
	if query == "" {
		m.filtered = m.models
	} else {
		m.filtered = make([]ai.Model, 0)
		for _, model := range m.models {
			if strings.Contains(strings.ToLower(model.ID), query) ||
				strings.Contains(strings.ToLower(model.Name), query) {
				m.filtered = append(m.filtered, model)
			}
		}
	}

	if m.cursor >= len(m.filtered) {
		m.cursor = max(0, len(m.filtered)-1)
	}

	return m, cmd
}

func (m ModelSelectModel) View() string {
	if m.quitting {
		return ""
	}

	var b strings.Builder

	b.WriteString(titleStyle.Render("  Select a Model"))
	b.WriteString("\n\n")
	b.WriteString("  " + m.filter.View())
	b.WriteString("\n\n")

	visibleCount := 15
	start := 0
	if m.cursor >= visibleCount {
		start = m.cursor - visibleCount + 1
	}

	end := start + visibleCount
	if end > len(m.filtered) {
		end = len(m.filtered)
	}

	for i := start; i < end; i++ {
		model := m.filtered[i]
		cursor := "  "
		if m.cursor == i {
			cursor = selectedStyle.Render("▸ ")
			b.WriteString(cursor + selectedStyle.Render(model.ID))
		} else {
			b.WriteString(cursor + dimStyle.Render(model.ID))
		}
		b.WriteString("\n")
	}

	b.WriteString(fmt.Sprintf("\n  %s %d models",
		filterStyle.Render("showing"),
		len(m.filtered)))
	b.WriteString("\n  " + dimStyle.Render("j/k or ↑/↓ to move • enter to select • q to quit"))

	return b.String()
}

func (m ModelSelectModel) Selected() string {
	return m.selected
}
