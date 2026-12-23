package tui

import "github.com/charmbracelet/lipgloss"

const (
	primaryColor   = lipgloss.Color("212") // Pink
	secondaryColor = lipgloss.Color("240") // Gray
	successColor   = lipgloss.Color("42")  // Green
	errorColor     = lipgloss.Color("196") // Red
	warningColor   = lipgloss.Color("214") // Orange
	mutedColor     = lipgloss.Color("245") // Light gray
	textColor      = lipgloss.Color("255") // White

	iconCheck    = "✓"
	iconCross    = "✗"
	iconArrow    = "→"
	iconSelected = "❯"
)

func foreground(color lipgloss.Color) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(color)
}

func border(color lipgloss.Color) lipgloss.Style {
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(color)
}

var (
	textStyle     = foreground(textColor)
	mutedStyle    = foreground(mutedColor)
	hashStyle     = foreground(warningColor)
	warningStyle  = foreground(warningColor)
	stderrStyle   = foreground("9") // Bright red
	accentStyle   = foreground(primaryColor).Bold(true)
	successStyle  = foreground(successColor).Bold(true)
	errorStyle    = foreground(errorColor).Bold(true)
	selectedStyle = accentStyle.Background(lipgloss.Color("236"))
	titleStyle    = accentStyle.MarginBottom(1)
	subtitleStyle = foreground(secondaryColor).MarginBottom(1)
	helpStyle     = mutedStyle.MarginTop(1)
	waitingStyle  = mutedStyle.Italic(true)
	breakingStyle = textStyle.Background(errorColor)
	dryRunStyle   = hashStyle.Bold(true).Background(lipgloss.Color("235")).Padding(0, 1)

	recommendedStyle = foreground(successColor)

	focusedPaneStyle   = border(primaryColor)
	unfocusedPaneStyle = border(mutedColor)
	hookPaneStyle      = border(secondaryColor)
	overlayStyle       = border(primaryColor).Padding(1, 2).Background(lipgloss.Color("235"))

	commitTypeStyles = map[string]lipgloss.Style{
		"feat":     foreground("154"), // Lime
		"fix":      foreground("214"), // Orange
		"docs":     foreground("75"),  // Blue
		"refactor": foreground("81"),  // Cyan
		"test":     foreground("213"), // Magenta
		"perf":     foreground("208"), // Dark orange
		"style":    mutedStyle,
		"chore":    mutedStyle,
		"ci":       mutedStyle,
		"build":    mutedStyle,
	}
)

func commitTypeStyle(commitType string, breaking bool) lipgloss.Style {
	style, known := commitTypeStyles[commitType]
	switch {
	case breaking && known:
		return style.Background(errorColor)
	case breaking:
		return breakingStyle
	}
	return style
}
