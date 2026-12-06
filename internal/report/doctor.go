package report

import (
	"fmt"
	"io"
	"strings"

	"github.com/mghabin/greenroom/internal/core/doctor"
)

// Doctor writes doctor's findings for people: a line for each part of the
// setup, what to do under each problem and warning, and then either the
// command to run next or which problem to fix first.
func Doctor(w io.Writer, run Run, ds []doctor.Diagnosis, next string, o PrettyOptions) {
	p := &Pretty{w: w, o: o}
	p.header(run)
	nameW := 0
	for _, d := range ds {
		nameW = max(nameW, len(d.Name))
	}
	indent := strings.Repeat(" ", 4+nameW+2)
	problems, warnings := 0, 0
	for _, d := range ds {
		fmt.Fprintf(w, "  %s %s  %s\n", p.diagnosisSymbol(d.Status), pad(d.Name, nameW), d.Detail)
		if d.Fix != "" {
			fmt.Fprintf(w, "%s%s  %s\n", indent, p.paint(dim, "fix"), d.Fix)
		}
		switch d.Status {
		case doctor.Problem:
			problems++
		case doctor.Warning:
			warnings++
		}
	}
	fmt.Fprintln(w)
	switch {
	case problems > 0:
		fmt.Fprintf(w, "%s. Fix the first one first: the parts after it depend on it.\n", p.paint(red, plural(problems, "problem", "problems")))
	case warnings > 0:
		fmt.Fprintf(w, "Greenroom and your tool work together, with %s. Next: %s\n", p.paint(yellow, plural(warnings, "warning", "warnings")), next)
	default:
		fmt.Fprintf(w, "Greenroom and your tool work together. Next: %s\n", next)
	}
}

func (p *Pretty) diagnosisSymbol(s doctor.Status) string {
	switch s {
	case doctor.OK:
		return p.symbol(kindPassed)
	case doctor.Problem:
		return p.symbol(kindFailed)
	case doctor.Warning:
		return p.symbol(kindWarning)
	default:
		return p.symbol(kindSkipped)
	}
}
