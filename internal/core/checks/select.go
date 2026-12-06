package checks

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/mghabin/greenroom/internal/suggest"
)

// Selection picks checks to run (CHK-02). Suites and Checks add checks to
// the run; with neither, every suite runs. Skip removes checks.
type Selection struct {
	Suites []string
	Checks []string
	Skip   []string
}

// Plan is the checks a run will make, in catalogue order.
type Plan struct {
	Checks []*Check
	// Skipped are the selected checks that Skip removed.
	Skipped []*Check
	// Control is true when the positive control was added because a
	// negative check needs it (CHK-04).
	Control bool
}

// SelectionError means a suite or check ID does not exist.
type SelectionError struct{ msg string }

func (e *SelectionError) Error() string { return e.msg }

var idPattern = regexp.MustCompile(`^([A-Z]+)-?0*([0-9]+)$`)

// Canonical turns a check ID typed loosely, such as "sec5" or "SEC-5", into
// its catalogue form, "SEC-05". It returns the input upper-cased when it does
// not look like a check ID.
func Canonical(id string) string {
	id = strings.ToUpper(strings.TrimSpace(id))
	m := idPattern.FindStringSubmatch(id)
	if m == nil {
		return id
	}
	n, err := strconv.Atoi(m[2])
	if err != nil {
		return id
	}
	return fmt.Sprintf("%s-%02d", m[1], n)
}

// Find looks a check up by a loosely typed ID. When there is no such check,
// the error suggests the nearest IDs.
func Find(id string) (*Check, error) {
	if c, ok := Lookup(Canonical(id)); ok {
		return c, nil
	}
	return nil, &SelectionError{fmt.Sprintf("there is no check %q.%s Run \"greenroom explain\" to list them.", id, didYouMean(Canonical(id)))}
}

// Select builds a plan from a selection.
func Select(sel Selection) (*Plan, error) {
	chosen := map[*Check]bool{}
	for _, s := range splitList(sel.Suites) {
		suite := Suite(strings.ToLower(s))
		if !slices.Contains(Suites, suite) {
			return nil, &SelectionError{fmt.Sprintf("there is no suite %q. Use core, security or services.", s)}
		}
		for _, c := range catalogue {
			if c.Suite == suite {
				chosen[c] = true
			}
		}
	}
	for _, id := range splitList(sel.Checks) {
		c, err := Find(id)
		if err != nil {
			return nil, err
		}
		chosen[c] = true
	}
	if len(splitList(sel.Suites)) == 0 && len(splitList(sel.Checks)) == 0 {
		for _, c := range catalogue {
			chosen[c] = true
		}
	}
	skip := map[*Check]bool{}
	for _, id := range splitList(sel.Skip) {
		c, err := Find(id)
		if err != nil {
			return nil, err
		}
		skip[c] = true
	}

	p := &Plan{}
	negative := false
	for _, c := range catalogue {
		switch {
		case !chosen[c]:
		case skip[c]:
			p.Skipped = append(p.Skipped, c)
		default:
			p.Checks = append(p.Checks, c)
			negative = negative || c.Negative()
		}
	}
	// Negative checks need the positive control (CHK-04). Skipping it on
	// purpose is allowed; the report then shows it skipped, and the
	// negative checks inconclusive.
	control, _ := Lookup(ControlID)
	if negative && !chosen[control] {
		if skip[control] {
			p.Skipped = append([]*Check{control}, p.Skipped...)
		} else {
			p.Checks = append([]*Check{control}, p.Checks...)
			p.Control = true
		}
	}
	return p, nil
}

// splitList accepts repeated flags and comma-separated values alike.
func splitList(in []string) []string {
	var out []string
	for _, v := range in {
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

// didYouMean names the check ID closest to id, for "did you mean" (CLI-02):
// the fewest edits away, and among those the nearest number in the same
// family, so "SEC-18" suggests SEC-17.
func didYouMean(id string) string {
	type candidate struct {
		id         string
		dist, near int
	}
	var best *candidate
	for _, c := range catalogue {
		d := suggest.Distance(id, c.ID)
		if d > suggest.MaxEdits {
			continue
		}
		cand := candidate{c.ID, d, numberGap(id, c.ID)}
		if best == nil || cand.dist < best.dist || cand.dist == best.dist && cand.near < best.near {
			best = &cand
		}
	}
	if best == nil {
		return ""
	}
	return " Did you mean " + best.id + "?"
}

// numberGap is how far apart two IDs of the same family are, such as 1 for
// SEC-17 and SEC-18. IDs that cannot be compared are as far apart as can be.
func numberGap(a, b string) int {
	ma, mb := idPattern.FindStringSubmatch(a), idPattern.FindStringSubmatch(b)
	if ma == nil || mb == nil || ma[1] != mb[1] {
		return math.MaxInt
	}
	na, _ := strconv.Atoi(ma[2])
	nb, _ := strconv.Atoi(mb[2])
	if na > nb {
		return na - nb
	}
	return nb - na
}
