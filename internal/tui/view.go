package tui

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/benny123tw/bumpkin/internal/conventional"
	"github.com/benny123tw/bumpkin/internal/git"
	"github.com/benny123tw/bumpkin/internal/version"
)

// View renders the UI.
func (m Model) View() string {
	if m.state == stateVersionSelect && m.showingDetail {
		return m.commitDetailView(m.commits[m.selectedCommit])
	}

	header := titleStyle.Render("🎃 bumpkin") + "\n"
	if m.config.DryRun {
		header += dryRunStyle.Render(" DRY RUN ") + "\n"
	}

	var body, help string
	switch m.state {
	case stateLoading:
		body, help = m.spinner.View()+" Loading repository...", "loading..."
	case stateVersionSelect:
		body = m.versionSelectView()
		help = "↑/↓/j/k: navigate • h/l/tab: switch pane • gg/G: top/bottom • enter: select • q: quit"
	case stateCustomInput:
		body, help = m.customInputView(), "enter: confirm • esc: back"
	case stateConfirm:
		body, help = m.confirmView(), "↑/↓: select • enter: confirm • y/n: yes/no • esc: back"
	case stateExecuting:
		body, help = m.spinner.View()+" Creating tag...", "please wait..."
	case statePushing:
		body = strings.TrimSuffix(m.spinner.View()+" Pushing tag...\n"+m.cancelHint(), "\n")
		help = "please wait..."
	case stateExecutingHooks:
		body, help = m.hooksView(), "↑/↓/j/k: scroll output • running hooks..."
	case stateDone:
		return header + "\n" + m.doneView() + "\n"
	case stateError:
		return header + "\n" + errorStyle.Render(iconCross+" Error") + "\n\n  " + m.err.Error() +
			"\n\n" + helpStyle.Render("Press any key to exit") + "\n"
	}
	return header + "\n" + body + "\n" + helpStyle.Render(help)
}

func (m Model) versionSelectView() string {
	commitsStyle, versionStyle := unfocusedPaneStyle, focusedPaneStyle
	if m.commitsFocused {
		commitsStyle, versionStyle = versionStyle, commitsStyle
	}
	width := max(m.width-2, 20)

	commits := " Commits \n" + warningStyle.Render("No new commits")
	if n := len(m.commits); n > 0 {
		commits = fmt.Sprintf(" Commits [%d/%d] \n", m.selectedCommit+1, n) +
			m.commitsPane.view(n, func(i int) string {
				return commitLine(m.commits[i], i == m.selectedCommit)
			})
	}
	versions := " Version \n" + subtitleStyle.Render(" Select version bump:") + "\n"
	for i, option := range m.options {
		versions += option.view(i == m.selectedOption)
	}

	return "Current version: " + successStyle.Render(m.config.Prefix+m.current.String()) + "\n\n" +
		commitsStyle.Width(width).Render(commits) + "\n" +
		versionStyle.Width(width).Render(versions)
}

// headerPattern captures the type and the description of a commit subject.
var headerPattern = regexp.MustCompile(`^(\w+)(?:\([^)]*\))?!?:\s*(.*)$`)

// parseHeader returns the type of a commit, if it has one, and the rest of the subject. The
// commit is breaking if it makes bumpkin recommend a major version.
func parseHeader(commit *git.Commit) (commitType, text string, breaking bool) {
	text = strings.TrimSuffix(commit.Subject, "\r")
	if match := headerPattern.FindStringSubmatch(text); match != nil {
		commitType, text = match[1], match[2]
	}
	_, breaking = conventional.Parse(commit.Message)
	return commitType, text, breaking
}

func commitLine(commit *git.Commit, selected bool) string {
	line := hashStyle.Render(shortHash(commit.Hash)) + "  "
	commitType, text, breaking := parseHeader(commit)
	label := commitType
	if breaking {
		label += "!"
	}
	if label != "" {
		line += commitTypeStyle(commitType, breaking).Render(label) + " : "
	}
	if strings.TrimSpace(text) == "" {
		text = "(no message)"
	}
	line += text

	if selected {
		return accentStyle.Render("▸ " + line)
	}
	return "  " + line
}

func (m Model) commitDetailView(commit *git.Commit) string {
	var sb strings.Builder
	sb.WriteString(hashStyle.Render("Commit: "+commit.Hash) + "\n\n")
	if commit.Author != "" {
		sb.WriteString(mutedStyle.Render("Author: "+commit.Author) + "\n")
	}
	if !commit.Timestamp.IsZero() {
		date := commit.Timestamp.Format("2006-01-02 15:04:05")
		sb.WriteString(mutedStyle.Render("Date:   "+date) + "\n")
	}
	sb.WriteString("\n")
	commitType, _, breaking := parseHeader(commit)
	var labels []string
	if commitType != "" {
		labels = append(labels, commitTypeStyle(commitType, breaking).Render(commitType))
	}
	if breaking {
		labels = append(labels, breakingStyle.Render("BREAKING"))
	}
	if len(labels) > 0 {
		sb.WriteString(strings.Join(labels, " ") + "\n\n")
	}
	sb.WriteString(textStyle.Render(commit.Subject) + "\n")
	if commit.Message != "" && commit.Message != commit.Subject {
		sb.WriteString("\n" + subtitleStyle.Render(commit.Message))
	}

	overlay := overlayStyle.Width(min(max(m.width-10, 40), 80)).Render(sb.String())
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, overlay)
}

// versionOption is one line of the version selector.
type versionOption struct {
	label       string
	description string
	bump        version.BumpType
	newVersion  string
	recommended bool
}

func versionOptions(
	current version.Version, prefix string, recommended version.BumpType,
) []versionOption {
	var options []versionOption
	add := func(label, description string, bump version.BumpType) {
		newVersion := "..."
		if bump != version.BumpCustom {
			newVersion = prefix + version.Bump(current, bump).String()
		}
		options = append(options, versionOption{
			label, description, bump, newVersion, bump == recommended,
		})
	}
	add("patch", "Bug fixes, backwards compatible", version.BumpPatch)
	add("minor", "New features, backwards compatible", version.BumpMinor)
	add("major", "Breaking changes", version.BumpMajor)
	switch current.PrereleaseType() {
	case "":
		add("alpha", "Start new alpha prerelease", version.BumpPrereleaseAlpha)
	case version.PrereleaseAlpha:
		add("alpha", "Increment alpha version", version.BumpPrereleaseAlpha)
		add("beta", "Promote to beta", version.BumpPrereleaseBeta)
	case version.PrereleaseBeta:
		add("beta", "Increment beta version", version.BumpPrereleaseBeta)
		add("rc", "Promote to release candidate", version.BumpPrereleaseRC)
	case version.PrereleaseRC:
		add("rc", "Increment release candidate", version.BumpPrereleaseRC)
	}
	if current.Prerelease != "" {
		add("release", "Promote to stable release", version.BumpRelease)
	}
	add("custom", "Enter a custom version", version.BumpCustom)
	return options
}

func (o versionOption) view(selected bool) string {
	// Pad before styling, since escape codes would count towards the width.
	label := fmt.Sprintf("%-24s", o.label)
	if o.recommended {
		label = fmt.Sprintf("%-10s ", o.label) + recommendedStyle.Render("(recommended)")
	}
	line := fmt.Sprintf(" %s %s %s", label, iconArrow, accentStyle.Render(o.newVersion))
	if !selected {
		return textStyle.Render(" "+line) + "\n"
	}
	description := subtitleStyle.Render(o.description)
	return selectedStyle.Render(iconSelected+line) + "\n  " + description + "\n"
}

func (m Model) customInputView() string {
	view := subtitleStyle.Render("Enter custom version:") + "\n\n  " +
		m.config.Prefix + m.customInput.View() + "\n"
	if m.err != nil {
		view += "\n" + errorStyle.Render("  "+m.err.Error())
	}
	return view
}

func (m Model) confirmView() string {
	var sb strings.Builder
	sb.WriteString(titleStyle.Render("Confirm Version Bump") + "\n\n")
	fmt.Fprintf(&sb, "  Version: %s %s %s\n", successStyle.Render(m.current.String()), iconArrow,
		accentStyle.Render(strings.TrimPrefix(m.tagName, m.config.Prefix)))
	fmt.Fprintf(&sb, "  Tag:     %s\n", accentStyle.Render(m.tagName))
	fmt.Fprintf(&sb, "  Commits: %d\n", len(m.commits))
	if m.config.NoPush {
		fmt.Fprintf(&sb, "  Push:    %s\n", warningStyle.Render("disabled (--no-push)"))
	} else {
		fmt.Fprintf(&sb, "  Remote:  %s\n", m.config.Remote)
	}
	if m.config.DryRun {
		sb.WriteString("\n" + dryRunStyle.Render(" DRY RUN - No changes will be made ") + "\n")
	}
	sb.WriteString("\n")
	for i, label := range []string{"Yes, create tag", "No, cancel"} {
		if i == m.selectedConfirm {
			fmt.Fprintf(&sb, "  %s %s\n", iconSelected, selectedStyle.Render(label))
		} else {
			fmt.Fprintf(&sb, "    %s\n", textStyle.Render(label))
		}
	}
	return sb.String()
}

func (m Model) hooksView() string {
	view := m.spinner.View() + " " +
		subtitleStyle.Render("Running "+string(m.phase)+" hooks") + "\n"
	return view + m.cancelHint() + "\n" + m.hookPane.view()
}

func (m Model) cancelHint() string {
	if !m.cancelArmed() {
		return ""
	}
	return warningStyle.Render("  Press ctrl+c again to cancel") + "\n"
}

// cancelArmed reports whether another ctrl+c cancels the running hook or push.
func (m Model) cancelArmed() bool { return time.Since(m.cancelPressed) < 3*time.Second }

func (m Model) doneView() string {
	title, created, pushed := " Success!", "Created tag:", "Pushed to:  "
	if m.config.DryRun {
		title, created, pushed = " Dry run, nothing was changed", "Would tag:  ", "Would push: "
	}
	var sb strings.Builder
	sb.WriteString(successStyle.Render(iconCheck+title) + "\n\n")
	fmt.Fprintf(&sb, "  %s %s\n", created, accentStyle.Render(m.tagName))
	fmt.Fprintf(&sb, "  Commit:      %s\n", hashStyle.Render(shortHash(m.commitHash)))
	if m.pushed {
		fmt.Fprintf(&sb, "  %s %s\n", pushed, m.config.Remote)
	} else {
		fmt.Fprintf(&sb, "  Push:        %s\n", warningStyle.Render("skipped"))
	}
	if len(m.warnings) > 0 {
		sb.WriteString("\n" + warningStyle.Render("  Post-push hook warnings:") + "\n")
		for _, warning := range m.warnings {
			fmt.Fprintf(&sb, "    %s %s\n", iconCross, warning)
		}
	}
	sb.WriteString("\n" + helpStyle.Render("Press any key to exit"))
	return sb.String()
}

func shortHash(hash string) string { return hash[:min(len(hash), 7)] }
