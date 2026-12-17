// Package report turns a check run into output: live progress and a summary
// for people, and JSON, JUnit XML and GitHub annotations for machines
// (CLI-05, CLI-06).
//
// Every reporter counts results the same way. A failed or inconclusive check
// that does not fail the run, a warning outside strict mode, is reported as a
// warning, so the counts always agree with the exit code.
package report

import (
	"cmp"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mghabin/greenroom/internal/core/checks"
	"github.com/mghabin/greenroom/internal/core/launch"
)

// Run says what a report is about.
type Run struct {
	// Version is Greenroom's version.
	Version string
	// Scenario names where the scenario came from: a file, or the built-in demo.
	Scenario string
	// Tool is the tool under test.
	Tool string
	// ToolURL is the tool's login URL.
	ToolURL string
}

// kind is how a result counts in a run: its status, with severity applied.
type kind int

// The kinds, in the order summaries list them: what fails the run first.
const (
	kindFailed       kind = iota // failed, and fails the run
	kindInconclusive             // unclear, and fails the run
	kindError                    // could not run: an environment problem
	kindWarning                  // failed or unclear, but does not fail the run
	kindExpected                 // failed or unclear as the baseline expects: does not fail the run (CHK-06)
	kindSkipped
	kindPassed
)

func kindOf(r checks.Result, strict bool) kind {
	switch {
	case r.Lapsed():
		return kindFailed
	case r.Expected():
		return kindExpected
	case r.Status == checks.Passed:
		return kindPassed
	case r.Status == checks.Skipped:
		return kindSkipped
	case r.Status == checks.Errored:
		return kindError
	case !r.Blocks(strict):
		return kindWarning
	case r.Status == checks.Failed:
		return kindFailed
	default:
		return kindInconclusive
	}
}

// Tally counts a run's results the way the run counts them.
type Tally struct {
	Total  int `json:"total"`
	Passed int `json:"passed"`
	// Failed and Inconclusive count only results that fail the run.
	Failed       int `json:"failed"`
	Inconclusive int `json:"inconclusive"`
	// Warnings are failed or inconclusive results that do not fail the run.
	Warnings int `json:"warnings"`
	// Expected are failed or inconclusive results the baseline expects
	// (CHK-06); they do not fail the run either.
	Expected int `json:"expected"`
	Skipped  int `json:"skipped"`
	// Errors are checks that could not run, such as when the tool cannot be reached.
	Errors int `json:"errors"`
}

// Count tallies a report.
func Count(rep *checks.Report) Tally {
	t := Tally{Total: len(rep.Results)}
	for _, r := range rep.Results {
		switch kindOf(r, rep.Strict) {
		case kindPassed:
			t.Passed++
		case kindFailed:
			t.Failed++
		case kindInconclusive:
			t.Inconclusive++
		case kindWarning:
			t.Warnings++
		case kindExpected:
			t.Expected++
		case kindSkipped:
			t.Skipped++
		case kindError:
			t.Errors++
		}
	}
	return t
}

// part is one piece of the summary line, with the kind that colours it.
type part struct {
	text string
	kind kind
	zero bool // the count is zero: nothing to draw attention to
}

// parts are the pieces of the summary line, such as "21 checks", "20 passed",
// "1 failed", "0 inconclusive". Warnings, skipped checks and errors appear
// only when there are some.
func (t Tally) parts() []part {
	ps := []part{
		{plural(t.Total, "check", "checks"), kindSkipped, true},
		{fmt.Sprintf("%d passed", t.Passed), kindPassed, t.Passed == 0},
		{fmt.Sprintf("%d failed", t.Failed), kindFailed, t.Failed == 0},
		{fmt.Sprintf("%d inconclusive", t.Inconclusive), kindInconclusive, t.Inconclusive == 0},
	}
	if t.Warnings > 0 {
		ps = append(ps, part{plural(t.Warnings, "warning", "warnings"), kindWarning, false})
	}
	if t.Expected > 0 {
		ps = append(ps, part{plural(t.Expected, "expected failure", "expected failures"), kindExpected, false})
	}
	if t.Skipped > 0 {
		ps = append(ps, part{fmt.Sprintf("%d skipped", t.Skipped), kindSkipped, false})
	}
	if t.Errors > 0 {
		ps = append(ps, part{plural(t.Errors, "error", "errors"), kindError, false})
	}
	return ps
}

// Line is the summary line, such as
// "21 checks · 20 passed · 1 failed · 0 inconclusive · 1.4 s".
func (t Tally) Line(d time.Duration) string {
	var b strings.Builder
	for _, p := range t.parts() {
		b.WriteString(p.text)
		b.WriteString(" · ")
	}
	b.WriteString(short(d))
	return b.String()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// short formats a duration for people: "38 ms", or "1.4 s" from one second.
func short(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%d ms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1f s", d.Seconds())
}

// millis is a duration in milliseconds, to the microsecond, for machines.
func millis(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// finding is one entry of a summary: a check that did not pass, or several
// that made no launch for the same reason.
type finding struct {
	kind kind
	// result is the check; for a group, the first one.
	result checks.Result
	// ids lists the checks of a group, in run order; nil for one check that
	// made launches.
	ids []string
	// controlFailed says that CORE-01, the plainest valid launch, failed
	// too, which is the likelier cause when this check wanted a launch
	// accepted.
	controlFailed bool
}

// findings lists what a summary must explain, most serious first: checks
// that failed, were inconclusive, could not run, or warn, then failures the
// baseline expects, checks that were skipped for a reason, such as a
// scenario without actions, and checks that pass despite a baseline entry;
// not those skipped on request. Checks that made no launch, such as negative checks
// after a failed control, are grouped by reason, so that one cause is
// explained once.
func findings(rep *checks.Report) []finding {
	var out []finding
	groups := map[string]int{}
	controlFailed := false
	for _, r := range rep.Results {
		if r.ID == checks.ControlID && kindOf(r, rep.Strict) == kindFailed {
			controlFailed = true
		}
	}
	for _, r := range rep.Results {
		k := kindOf(r, rep.Strict)
		if (k == kindPassed && !r.Unneeded()) || (k == kindSkipped && r.Reason == checks.SkippedByChoice) {
			continue
		}
		if len(r.Attempts) > 0 && k != kindSkipped {
			out = append(out, finding{kind: k, result: r,
				controlFailed: controlFailed && r.ID != checks.ControlID && r.Check != nil && !r.Check.Negative()})
			continue
		}
		key := fmt.Sprintf("%d %s", k, r.Reason)
		if i, ok := groups[key]; ok {
			out[i].ids = append(out[i].ids, r.ID)
			continue
		}
		groups[key] = len(out)
		out = append(out, finding{kind: k, result: r, ids: []string{r.ID}})
	}
	slices.SortStableFunc(out, func(a, b finding) int { return cmp.Compare(a.kind, b.kind) })
	return out
}

// label names a group's checks: all of them up to four, else the first
// three and how many more.
func (f finding) label() string {
	ids := f.ids
	switch {
	case len(ids) <= 1:
		return f.result.ID
	case len(ids) <= 4:
		return strings.Join(ids[:len(ids)-1], ", ") + " and " + ids[len(ids)-1]
	default:
		return fmt.Sprintf("%s and %d more", strings.Join(ids[:3], ", "), len(ids)-3)
	}
}

// decisive returns the attempt that decided a result: the first that could
// not finish, else the first that got the verdict the result reports.
func decisive(r checks.Result) (checks.AttemptResult, bool) {
	for _, a := range r.Attempts {
		if a.Error != "" {
			return a, true
		}
	}
	for _, a := range r.Attempts {
		if a.Verdict == r.Got {
			return a, true
		}
	}
	return checks.AttemptResult{}, false
}

// got describes a response for people, such as
// "accepted: HTTP 200 from http://localhost:3000/launch", with the rules
// that what the tool sent broke, when a check judged it.
func got(a checks.AttemptResult) string {
	s := string(a.Verdict)
	if a.Evidence.Status != 0 {
		s = fmt.Sprintf("%s: HTTP %d from %s", a.Verdict, a.Evidence.Status, a.Evidence.URL)
	}
	if len(a.Problems) > 0 {
		s += "; what it sent failed: " + strings.Join(a.Problems, "; ")
	}
	return s
}

// excerptRunes is how much of a response body a finding quotes.
const excerptRunes = 200

var (
	hiddenHTML = regexp.MustCompile(`(?is)<(script|style|head)\b.*?</(script|style|head)\s*>`)
	htmlTag    = regexp.MustCompile(`(?s)<[^>]*>`)
)

// excerpt is the start of a response body as text, quoted: an HTML page's
// visible text, with its whitespace collapsed.
func excerpt(body string) string {
	if strings.Contains(body, "<") {
		body = html.UnescapeString(htmlTag.ReplaceAllString(hiddenHTML.ReplaceAllString(body, " "), " "))
	}
	body = strings.Join(strings.Fields(body), " ")
	if body == "" {
		return ""
	}
	if utf8.RuneCountInString(body) > excerptRunes {
		body = string([]rune(body)[:excerptRunes]) + "…"
	}
	return fmt.Sprintf("%q", body)
}

// explainCommand is how to read a check's documentation.
func explainCommand(id string) string { return "greenroom explain " + id }

// environmentFix is what to do when the tool cannot be reached.
const environmentFix = "Check that your tool is running and that the scenario's tool URLs, or --tool-login-url and --tool-launch-url, point at it. The checks after this one did not run."

// warningNote says why a warning does not fail the run.
const warningNote = "This check is a warning: it fails the run only with --strict."

// BaselineNote says how a result stands against its baseline entry, when
// that matters to the reader: a failure the entry expects, an entry that
// ran out, or one the check no longer needs (CHK-06).
func BaselineNote(r checks.Result) string {
	b := r.Baseline
	switch {
	case b == nil:
		return ""
	case r.Lapsed() && r.Status == checks.Passed:
		return "It passes now, and its baseline entry ran out on " + b.Until + ": remove the entry."
	case r.Lapsed():
		return "Its baseline entry ran out on " + b.Until + ", so it fails the run again. Fix it and remove the entry, or renew the entry with a reason and a new date. The entry said: " + b.Reason
	case r.Expected():
		return "Expected to fail until " + b.Until + ": " + b.Reason
	case r.Unneeded():
		return "It passes now, though the baseline expects it to fail until " + b.Until + ": remove the entry."
	}
	return ""
}

// detail is one labelled line of a finding, such as "fix  Store each nonce…".
type detail struct{ label, text string }

// details are the labelled lines that explain a finding, in reading order.
func (f finding) details() []detail {
	r := f.result
	var ds []detail
	add := func(label, text string) {
		if text != "" {
			ds = append(ds, detail{label, text})
		}
	}
	if r.Status == checks.Passed { // it passes; only its baseline entry needs a word
		add("baseline", BaselineNote(r))
		add("more", explainCommand(r.ID))
		return ds
	}
	if len(f.ids) > 0 {
		add("reason", r.Reason)
		if len(f.ids) == 1 && r.Check != nil && f.kind != kindSkipped {
			add("why", r.Check.Why)
		}
		if len(f.ids) == 1 {
			add("baseline", BaselineNote(r))
		}
		return ds
	}
	a, ok := decisive(r)
	if f.kind == kindError {
		if ok {
			add("error", a.Error)
		}
		add("fix", environmentFix)
		return ds
	}
	if r.Check != nil {
		add("expected", string(r.Check.Expect))
	}
	if ok {
		add("got", got(a))
		add("when", a.Change)
		add("reason", a.Reason)
		if a.Verdict != launch.Accepted {
			// What a tool says when it turns a launch away is often the
			// whole answer, such as an unknown key or issuer.
			add("response", excerpt(a.Evidence.Body))
		}
		add("warning", a.Warning)
	}
	if r.Check != nil {
		add("why", r.Check.Why)
		if f.controlFailed {
			add("fix", checks.ControlID+" failed too, and probably for the same reason: fix it first, then run the checks again. "+r.Check.Fix)
		} else {
			add("fix", r.Check.Fix)
		}
	}
	if f.kind == kindWarning {
		add("note", warningNote)
	}
	add("baseline", BaselineNote(r))
	add("more", explainCommand(r.ID))
	return ds
}

// title is a check's title, or its ID when the result has no check.
func title(r checks.Result) string {
	if r.Check == nil {
		return r.ID
	}
	return r.Check.Title
}
