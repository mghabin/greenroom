package report

import (
	"fmt"
	"io"
	"strings"

	"github.com/mghabin/greenroom/internal/core/checks"
)

// GitHubAnnotations writes a workflow command for each check that did not
// pass, so GitHub shows it on the workflow run's page (CLI-06). GitHub shows
// at most ten errors and ten warnings for a step, so the most serious come
// first, and checks that did not run for one reason share one annotation: a
// notice when they were skipped.
func GitHubAnnotations(w io.Writer, rep *checks.Report) error {
	for _, f := range findings(rep) {
		level := "error"
		switch f.kind {
		case kindWarning:
			level = "warning"
		case kindExpected, kindSkipped, kindPassed:
			level = "notice"
		}
		head := f.result.ID + " " + title(f.result)
		if len(f.ids) > 1 {
			head = f.label()
		}
		if _, err := fmt.Fprintf(w, "::%s title=%s::%s\n", level, escapeProperty(head), escapeData(plainDetails(f))); err != nil {
			return err
		}
	}
	return nil
}

// GitHubSummary writes the run as Markdown for the job summary page: what
// did not pass, with how to fix it, then every check (CLI-06).
func GitHubSummary(w io.Writer, run Run, rep *checks.Report) error {
	t := Count(rep)
	var b strings.Builder
	fmt.Fprintf(&b, "### Greenroom: %s\n\n", headline(t))
	fmt.Fprintf(&b, "Tool `%s` · %s\n\n", cell(run.Tool), t.Line(rep.Duration))
	if fs := findings(rep); len(fs) > 0 {
		b.WriteString("| | Check | What happened | How to fix it |\n|---|---|---|---|\n")
		for _, f := range fs {
			name := "`" + f.result.ID + "` " + cell(title(f.result))
			fix := ""
			switch {
			case len(f.ids) > 1:
				name = cell(f.label())
			case f.kind == kindError:
				fix = environmentFix
			case f.result.Check != nil:
				fix = f.result.Check.Fix + " Run `" + explainCommand(f.result.ID) + "`."
			}
			what := strings.TrimSpace(f.result.Reason + " " + BaselineNote(f.result))
			if f.result.Status == checks.Passed {
				what, fix = BaselineNote(f.result), ""
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", emoji(f.kind), name, cell(what), cell(fix))
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "<details><summary>All %s</summary>\n\n| | Check | Time |\n|---|---|---|\n", plural(t.Total, "check", "checks"))
	for _, r := range rep.Results {
		k := kindOf(r, rep.Strict)
		took := ""
		if len(r.Attempts) > 0 {
			took = short(r.Duration)
		}
		fmt.Fprintf(&b, "| %s | `%s` %s | %s |\n", emoji(k), r.ID, cell(title(r)), took)
	}
	b.WriteString("\n</details>\n\n")
	_, err := io.WriteString(w, b.String())
	return err
}

// headline sums a run up in a few words.
func headline(t Tally) string {
	var with []string
	if t.Warnings > 0 {
		with = append(with, plural(t.Warnings, "warning", "warnings"))
	}
	if t.Expected > 0 {
		with = append(with, plural(t.Expected, "expected failure", "expected failures"))
	}
	switch {
	case t.Errors > 0:
		return "the run could not finish"
	case t.Failed+t.Inconclusive > 0:
		return plural(t.Failed+t.Inconclusive, "check", "checks") + " did not pass"
	case t.Passed == 0 && len(with) == 0:
		return "no check ran"
	case len(with) > 0:
		return "passed, with " + strings.Join(with, " and ")
	default:
		return "every check passed"
	}
}

func emoji(k kind) string {
	switch k {
	case kindPassed:
		return "✅"
	case kindFailed, kindError:
		return "❌"
	case kindInconclusive:
		return "❔"
	case kindWarning:
		return "⚠️"
	case kindExpected:
		return "🟨"
	default:
		return "⏭️"
	}
}

// cell makes text safe for one Markdown table cell.
func cell(s string) string {
	return strings.NewReplacer("|", `\|`, "\r\n", " ", "\n", " ", "\r", " ").Replace(s)
}

// escapeData escapes a workflow command's message.
func escapeData(s string) string {
	return strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(s)
}

// escapeProperty escapes a workflow command's property, such as its title.
func escapeProperty(s string) string {
	return strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C").Replace(s)
}
