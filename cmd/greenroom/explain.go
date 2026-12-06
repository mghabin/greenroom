package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/mghabin/greenroom/internal/core/checks"
	"github.com/mghabin/greenroom/internal/core/launch"
)

func newExplainCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "explain [CHECK]",
		Short: "Show what a check tests, why it matters and how to fix it",
		Long: `Show a check's documentation: what it changes in the launch, why it matters,
how to make your tool pass it, and the rule it comes from. With no check, list
every check.`,
		Example: `  greenroom explain SEC-10

  # Every check, by suite
  greenroom explain`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				return listChecks(a)
			}
			return explainCheck(a, args[0])
		},
	}
}

// suiteIntro says what each suite asks of the tool.
var suiteIntro = map[checks.Suite]string{
	checks.Core:     "valid launches your tool must accept",
	checks.Security: "broken and forged launches your tool must reject",
	checks.Services: "grades, rosters and deep linking",
}

func listChecks(a *app) error {
	all := checks.All()
	if a.json {
		return writeJSON(a.stdout, all)
	}
	idW := 0
	for _, c := range all {
		idW = max(idW, len(c.ID))
	}
	w := a.stdout
	for _, s := range checks.Suites {
		first := true
		for _, c := range all {
			if c.Suite != s {
				continue
			}
			if first {
				fmt.Fprintf(w, "%s%s: %s\n", strings.ToUpper(string(s[:1])), s[1:], suiteIntro[s])
				first = false
			}
			note := ""
			if c.Severity == checks.Warning {
				note = " (warning)"
			}
			fmt.Fprintf(w, "  %-*s  %s%s\n", idW, c.ID, c.Title, note)
		}
		if !first {
			fmt.Fprintln(w)
		}
	}
	fmt.Fprintf(w, "%d checks. Run \"greenroom explain ID\" to read one.\n", len(all))
	return nil
}

func explainCheck(a *app, id string) error {
	c, err := checks.Find(id)
	if err != nil {
		return usage("greenroom explain: " + err.Error())
	}
	if a.json {
		return writeJSON(a.stdout, c)
	}
	w := a.stdout
	must := "accept"
	if c.Expect == launch.Rejected {
		must = "reject"
	}
	fmt.Fprintf(w, "%s  %s\n", c.ID, c.Title)
	fmt.Fprintf(w, "%s suite · %s · your tool must %s every launch it makes\n", c.Suite, c.Severity, must)
	section(w, "What it does", c.What)
	section(w, "Why it matters", c.Why)
	section(w, "How to fix it", c.Fix)
	fmt.Fprintf(w, "\nLaunches\n")
	for i, at := range c.Attempts {
		change := "a valid launch"
		if d := at.Mutation.Describe(); d != "" {
			change = d
		}
		fmt.Fprintln(w, wrap(fmt.Sprintf("%d. As %s: %s", i+1, at.As, change), 78, "  "))
	}
	if len(c.Basis) > 0 {
		fmt.Fprintf(w, "\nBased on\n")
		for _, b := range c.Basis {
			fmt.Fprintf(w, "  %s, %s\n  %s\n", b.Name, b.Title, b.URL)
		}
	}
	return nil
}

// section prints a heading and its text, wrapped to 80 columns.
func section(w io.Writer, heading, text string) {
	fmt.Fprintf(w, "\n%s\n%s\n", heading, wrap(text, 78, "  "))
}

// wrap breaks text into lines of at most width columns, each starting with
// indent. A word longer than a line gets a line of its own.
func wrap(text string, width int, indent string) string {
	var b strings.Builder
	line := indent
	for _, word := range strings.Fields(text) {
		if line != indent && len(line)+1+len(word) > width {
			b.WriteString(line)
			b.WriteByte('\n')
			line = indent
		}
		if line != indent {
			line += " "
		}
		line += word
	}
	b.WriteString(line)
	return b.String()
}
