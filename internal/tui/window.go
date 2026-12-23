package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/viewport"

	"github.com/benny123tw/bumpkin/internal/hooks"
)

// window is the visible part of a list. Only that part is ever rendered, so the
// cost of a key press or a new line does not grow with the list.
type window struct {
	width, height, offset int
}

// scrollTo moves the top of the window to the given line, or as near as the list allows.
func (w *window) scrollTo(offset, length int) {
	w.offset = min(max(offset, 0), max(length-w.height, 0))
}

// show scrolls as little as possible to make the given line visible.
func (w *window) show(line, length int) {
	w.scrollTo(min(max(w.offset, line-w.height+1), line), length)
}

func (w window) view(length int, renderLine func(i int) string) string {
	var lines []string
	for i := w.offset; i < min(w.offset+w.height, length); i++ {
		lines = append(lines, renderLine(i))
	}
	vp := viewport.New(w.width, w.height)
	vp.SetContent(strings.Join(lines, "\n"))
	return vp.View()
}

const maxHookLines = 10_000

// hookPane shows the latest output of the running hook phase.
type hookPane struct {
	window
	header string
	lines  []hooks.OutputLine // At most maxHookLines, oldest first
}

func newHookPane(width, height int) *hookPane {
	p := &hookPane{}
	p.resize(width, height)
	return p
}

func (p *hookPane) resize(width, height int) {
	atEnd := p.atEnd()
	p.width, p.height = width, height-2
	p.follow(atEnd)
}

func (p *hookPane) clear() { p.lines, p.offset = nil, 0 }

// add appends a line. The pane follows the output unless the user has scrolled up.
func (p *hookPane) add(line hooks.OutputLine) {
	atEnd := p.atEnd()
	p.lines = append(p.lines, line)
	dropped := max(len(p.lines)-maxHookLines, 0)
	p.lines = p.lines[dropped:]
	p.offset -= dropped
	p.follow(atEnd)
}

func (p *hookPane) atEnd() bool { return p.offset >= len(p.lines)-p.height }

// follow scrolls to the end if asked to, and else keeps the visible lines.
func (p *hookPane) follow(toEnd bool) {
	if toEnd {
		p.offset = len(p.lines)
	}
	p.scrollTo(p.offset, len(p.lines))
}

func (p *hookPane) scroll(key string) {
	offset := p.offset
	switch key {
	case keyUp, "k":
		p.scrollTo(offset-1, len(p.lines))
	case "ctrl+u":
		p.scrollTo(offset-p.height/2, len(p.lines))
	case keyDown, "j":
		p.scrollTo(offset+1, len(p.lines))
	case "ctrl+d":
		p.scrollTo(offset+p.height/2, len(p.lines))
	}
}

func (p *hookPane) view() string {
	length, render := len(p.lines), p.renderLine
	if length == 0 {
		length, render = 1, func(int) string { return waitingStyle.Render("  Waiting for output...") }
	}
	content := p.window.view(length, render)
	return hookPaneStyle.Width(p.width).Render(accentStyle.Render(p.header) + "\n" + content)
}

func (p *hookPane) renderLine(i int) string {
	if line := p.lines[i]; line.Stderr {
		return mutedStyle.Render("[stderr] ") + stderrStyle.Render(line.Text)
	}
	return mutedStyle.Render("[stdout] ") + textStyle.Render(p.lines[i].Text)
}

func hookHeader(phase hooks.Phase, index, total int, command string) string {
	return fmt.Sprintf("─── %s [%d/%d]: %s ───", phase, index+1, total, command)
}
