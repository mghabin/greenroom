package report

import (
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mghabin/greenroom/internal/core/checks"
)

// PrettyOptions shape the readable report.
type PrettyOptions struct {
	// Color turns on colour, and shows the running check on a line that its
	// result replaces. Set it only for a terminal that understands escape
	// sequences.
	Color bool
	// Width is the terminal's width in columns. Titles are shortened to fit
	// it; zero means unknown, and nothing is shortened.
	Width int
	// Strict is the run's strict mode, which decides whether a failed
	// warning fails the run.
	Strict bool
}

// Pretty is the readable report (CLI-05): a header, a line for each check
// as it finishes, then what to do about each check that did not pass, and
// the counts. It is a checks.Observer, so lines appear as the run goes.
// Write errors are ignored: the report is for a person watching.
type Pretty struct {
	w       io.Writer
	o       PrettyOptions
	control bool // CORE-01 runs as the positive control
	idW     int
	titleW  int
	running bool // the running check's line is on screen
}

// NewPretty returns a readable report that writes to w.
func NewPretty(w io.Writer, o PrettyOptions) *Pretty { return &Pretty{w: w, o: o} }

const (
	// durationW fits "skipped", "999 ms" and "12.3 s".
	durationW = 7
	// minTitleW keeps titles readable on narrow terminals.
	minTitleW = 20
	// controlTag marks the positive control when a run adds it.
	controlTag = " (control)"
	// labelW fits the longest detail label, "expected".
	labelW = 8
)

// ANSI styles.
const (
	bold   = "1"
	dim    = "2"
	red    = "31"
	green  = "32"
	yellow = "33"
)

// Begin prints the header and sizes the columns to the plan's checks.
func (p *Pretty) Begin(run Run, plan *checks.Plan) {
	p.control = plan.Control
	for _, list := range [][]*checks.Check{plan.Checks, plan.Skipped} {
		for _, c := range list {
			p.idW = max(p.idW, len(c.ID))
			p.titleW = max(p.titleW, utf8.RuneCountInString(p.titleOf(c)))
		}
	}
	if p.o.Width > 0 {
		// "  ✓ " + ID + "  " + title + "  " + duration
		room := p.o.Width - 4 - p.idW - 2 - 2 - durationW
		p.titleW = max(min(p.titleW, room), minTitleW)
	}
	p.header(run)
}

// header names Greenroom's version, the scenario and the tool.
func (p *Pretty) header(run Run) {
	tool := "tool " + run.Tool
	if run.ToolURL != "" {
		tool += " (" + run.ToolURL + ")"
	}
	fmt.Fprintf(p.w, "%s · scenario %s · %s\n\n", p.paint(bold, "Greenroom "+run.Version), run.Scenario, tool)
}

// CheckStarted shows the running check, when colour is on.
func (p *Pretty) CheckStarted(c *checks.Check) {
	if !p.o.Color {
		return
	}
	fmt.Fprintf(p.w, "  %s %s  %s", p.paint(dim, "…"), pad(c.ID, p.idW), p.paint(dim, fit(p.titleOf(c), p.titleW)))
	p.running = true
}

// CheckDone prints the check's line, in place of the running line.
func (p *Pretty) CheckDone(r checks.Result) {
	p.clear()
	k := kindOf(r, p.o.Strict)
	right := ""
	switch {
	case k == kindSkipped:
		right = "skipped"
	case len(r.Attempts) > 0:
		right = short(r.Duration)
	}
	t := r.ID
	if r.Check != nil {
		t = p.titleOf(r.Check)
	}
	if right == "" {
		fmt.Fprintf(p.w, "  %s %s  %s\n", p.symbol(k), pad(r.ID, p.idW), fit(t, p.titleW))
		return
	}
	fmt.Fprintf(p.w, "  %s %s  %s  %s\n", p.symbol(k), pad(r.ID, p.idW), pad(fit(t, p.titleW), p.titleW), p.paint(dim, padLeft(right, durationW)))
}

// End prints what to do about each check that did not pass, most serious
// first, then the counts.
func (p *Pretty) End(rep *checks.Report) {
	p.clear()
	for _, f := range findings(rep) {
		fmt.Fprintln(p.w)
		p.finding(f)
	}
	fmt.Fprintln(p.w)
	fmt.Fprintln(p.w, p.summary(Count(rep), rep.Duration))
}

// clear removes the running check's line.
func (p *Pretty) clear() {
	if p.running {
		fmt.Fprint(p.w, "\r\x1b[2K")
		p.running = false
	}
}

func (p *Pretty) finding(f finding) {
	head := pad(f.result.ID, p.idW) + "  " + title(f.result)
	if len(f.ids) > 1 {
		head = f.label()
	}
	fmt.Fprintf(p.w, "  %s %s\n", p.symbol(f.kind), p.paint(bold, head))
	indent := strings.Repeat(" ", 4+p.idW+2)
	for _, d := range f.details() {
		fmt.Fprintf(p.w, "%s%s  %s\n", indent, p.paint(dim, pad(d.label, labelW)), d.text)
	}
}

func (p *Pretty) summary(t Tally, d time.Duration) string {
	var b strings.Builder
	for _, pt := range t.parts() {
		if pt.zero {
			b.WriteString(pt.text)
		} else {
			b.WriteString(p.paint(colorOf(pt.kind), pt.text))
		}
		b.WriteString(" · ")
	}
	b.WriteString(short(d))
	return b.String()
}

// titleOf is a check's title as the run shows it.
func (p *Pretty) titleOf(c *checks.Check) string {
	if p.control && c.ID == checks.ControlID {
		return c.Title + controlTag
	}
	return c.Title
}

func (p *Pretty) symbol(k kind) string {
	switch k {
	case kindPassed:
		return p.paint(green, "✓")
	case kindFailed, kindError:
		return p.paint(red, "✗")
	case kindInconclusive:
		return p.paint(yellow, "?")
	case kindWarning:
		return p.paint(yellow, "!")
	case kindExpected:
		return p.paint(dim, "~")
	default:
		return p.paint(dim, "-")
	}
}

func colorOf(k kind) string {
	switch k {
	case kindPassed:
		return green
	case kindFailed, kindError:
		return red
	case kindInconclusive, kindWarning:
		return yellow
	default:
		return dim
	}
}

// paint wraps s in an ANSI style when colour is on.
func (p *Pretty) paint(style, s string) string {
	if !p.o.Color || s == "" {
		return s
	}
	return "\x1b[" + style + "m" + s + "\x1b[0m"
}

// pad fills s with spaces on the right to w columns.
func pad(s string, w int) string {
	if n := utf8.RuneCountInString(s); n < w {
		return s + strings.Repeat(" ", w-n)
	}
	return s
}

// padLeft fills s with spaces on the left to w columns.
func padLeft(s string, w int) string {
	if n := utf8.RuneCountInString(s); n < w {
		return strings.Repeat(" ", w-n) + s
	}
	return s
}

// fit shortens s to w columns, ending it with an ellipsis.
func fit(s string, w int) string {
	if w < 1 || utf8.RuneCountInString(s) <= w {
		return s
	}
	r := []rune(s)
	return string(r[:w-1]) + "…"
}
