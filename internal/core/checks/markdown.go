package checks

import (
	"fmt"
	"io"
	"strings"
)

// ReferencePath is where the check reference page lives in the repository,
// relative to its root.
const ReferencePath = "docs/reference/checks.md"

// Markdown writes the catalogue as the check reference page (CHK-05). The
// page comes from the same metadata the runner and greenroom explain use, so
// it cannot say something the checks do not do. go generate writes it, and
// CI fails when the committed page differs.
func Markdown(w io.Writer) error {
	var b strings.Builder
	b.WriteString("<!-- Generated from internal/core/checks by go generate. Edit the catalogue, not this page. -->\n\n")
	b.WriteString("# Check reference\n\n")
	fmt.Fprintf(&b, "Greenroom has %d checks. Each one changes a single thing in an otherwise valid launch, so a failure points at one rule. "+
		"A check's ID never changes ([ADR-008](../adr/008-permanent-check-ids.md)). "+
		"Run one with `greenroom test --check ID`, or read it in the terminal with `greenroom explain ID`.\n\n", len(catalogue))
	fmt.Fprintf(&b, "A security check counts only if the positive control, %s, passed in the same run: until a valid launch is accepted, a rejection proves nothing.\n\n", ControlID)
	// SAFE-06: attack checks go only to the tool under test, and the docs say
	// to test only what you may.
	b.WriteString("The security checks send broken and forged launches, only ever to the tool your scenario names. " +
		"Test only tools you own or are authorised to test.\n\n")
	b.WriteString("| ID | Check | Suite | Severity |\n|---|---|---|---|\n")
	for _, c := range catalogue {
		fmt.Fprintf(&b, "| [%s](#%s) | %s | %s | %s |\n", c.ID, strings.ToLower(c.ID), cell(c.Title), c.Suite, c.Severity)
	}
	for _, s := range Suites {
		first := true
		for _, c := range catalogue {
			if c.Suite != s {
				continue
			}
			if first {
				fmt.Fprintf(&b, "\n## %s: %s\n", s.Name(), s.Intro())
				first = false
			}
			writeCheck(&b, c)
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func writeCheck(b *strings.Builder, c *Check) {
	must := "accept"
	if c.Negative() {
		must = "reject"
	}
	fmt.Fprintf(b, "\n### %s\n\n", c.ID)
	fmt.Fprintf(b, "**%s.** Severity: %s. The tool must %s every launch this check makes.\n\n", sentence(c.Title), c.Severity, must)
	fmt.Fprintf(b, "- **What it does:** %s\n", c.What)
	fmt.Fprintf(b, "- **Why it matters:** %s\n", c.Why)
	fmt.Fprintf(b, "- **How to fix it:** %s\n", c.Fix)
	b.WriteString("- **Launches:**\n")
	for i, a := range c.Attempts {
		fmt.Fprintf(b, "  %d. As %s: %s.\n", i+1, a.As, a.Describe())
	}
	if len(c.Basis) > 0 {
		var links []string
		for _, bs := range c.Basis {
			links = append(links, fmt.Sprintf("[%s](%s)", bs.Title, bs.URL))
		}
		fmt.Fprintf(b, "- **Based on:** %s\n", strings.Join(links, ", "))
	}
}

// sentence capitalises the first letter of a title.
func sentence(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// cell makes text safe for a Markdown table cell.
func cell(s string) string { return strings.ReplaceAll(s, "|", `\|`) }
