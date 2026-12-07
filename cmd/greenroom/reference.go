package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

//go:generate go test -run=TestCommandReference . -args -update-reference

// referencePath is where the command reference lives, relative to the
// repository root.
const referencePath = "docs/reference/commands.md"

// exitCodes are the codes every command ends with (CLI-03), for the
// reference page.
var exitCodes = []struct {
	code int
	what string
}{
	{exitOK, "Success: every check passed, or the command did what it was asked."},
	{exitFailed, "A check failed (`greenroom test`), or the setup has a problem (`greenroom doctor`)."},
	{exitUsage, "A mistake in the flags, the arguments or the scenario. The message says what to change."},
	{exitEnvironment, "Something outside the request got in the way: a busy port, an unwritable file, a tool that cannot be reached."},
	{exitInterrupted, "Stopped with Ctrl+C."},
}

// commandsMarkdown writes the command reference page (USE-05) from the
// command tree itself, so it lists exactly the commands, flags, defaults
// and examples that --help shows. go generate writes it, and
// TestCommandReference fails when the committed page differs.
func commandsMarkdown(root *cobra.Command, w io.Writer) error {
	var b strings.Builder
	b.WriteString("<!-- Generated from cmd/greenroom by go generate. Edit the commands, not this page. -->\n\n")
	b.WriteString("# Command reference\n\n")
	b.WriteString(paragraphs(root.Long) + "\n\n")
	cmds := visibleCommands(root)
	b.WriteString("| Command | What it does |\n|---|---|\n")
	for _, c := range cmds {
		fmt.Fprintf(&b, "| [%s](#%s) | %s |\n", c.CommandPath(), anchor(c.CommandPath()), cell(prose(c.Short)))
	}

	b.WriteString("\n## Global flags\n\n")
	b.WriteString("Every command takes these. `greenroom --version` prints the version, and `--help` after any command explains it.\n\n")
	writeFlags(&b, root.PersistentFlags())

	scenarioCommands, _ := scenarioFlags(root)
	b.WriteString("\n## Where a flag's value comes from\n\n")
	fmt.Fprintf(&b, "A flag given on the command line wins. Otherwise its environment variable sets it, `GREENROOM_` and the flag's name in capitals with `_` for `-`. "+
		"Otherwise, for %s, the scenario's `options` may set it by the flag's name. A list flag's variable takes a comma-separated list.\n", scenarioCommands)

	for _, c := range cmds {
		fmt.Fprintf(&b, "\n## %s\n\n", c.CommandPath())
		text := c.Long
		if text == "" {
			text = c.Short + "."
		}
		b.WriteString(paragraphs(text) + "\n\n")
		fmt.Fprintf(&b, "```text\n%s\n```\n", c.UseLine())
		if flags := c.NonInheritedFlags(); hasFlags(flags) {
			b.WriteString("\n### Flags\n\n")
			writeFlags(&b, flags)
		}
		if c.Example != "" {
			fmt.Fprintf(&b, "\n### Examples\n\n```sh\n%s\n```\n", dedent(c.Example))
		}
	}

	b.WriteString("\n## Exit codes\n\n| Code | Meaning |\n|---|---|\n")
	for _, e := range exitCodes {
		fmt.Fprintf(&b, "| %d | %s |\n", e.code, e.what)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// visibleCommands lists the commands --help shows, depth first, in the
// order they were added.
func visibleCommands(c *cobra.Command) []*cobra.Command {
	var out []*cobra.Command
	for _, sub := range c.Commands() {
		if !sub.IsAvailableCommand() {
			continue
		}
		out = append(out, sub)
		out = append(out, visibleCommands(sub)...)
	}
	return out
}

func hasFlags(fs *pflag.FlagSet) bool {
	found := false
	fs.VisitAll(func(f *pflag.Flag) {
		if !f.Hidden && !notConfigurable[f.Name] {
			found = true
		}
	})
	return found
}

func writeFlags(b *strings.Builder, fs *pflag.FlagSet) {
	b.WriteString("| Flag | Default | Variable | What it does |\n|---|---|---|---|\n")
	fs.VisitAll(func(f *pflag.Flag) {
		if f.Hidden || notConfigurable[f.Name] {
			return
		}
		name := "`--" + f.Name + "`"
		if f.Shorthand != "" {
			name = "`-" + f.Shorthand + "`, " + name
		}
		def := "none"
		switch {
		case f.Value.Type() == "stringArray" || f.Value.Type() == "stringSlice":
			if f.DefValue != "[]" {
				def = "`" + f.DefValue + "`"
			}
		case f.DefValue != "":
			def = "`" + f.DefValue + "`"
		}
		fmt.Fprintf(b, "| %s | %s | `%s` | %s |\n", name, cell(def), envName(f.Name), cell(prose(sentenceCase(f.Usage))))
	})
}

// paragraphs joins the hard-wrapped lines of help text into Markdown
// paragraphs.
func paragraphs(s string) string {
	var out []string
	for _, p := range strings.Split(strings.TrimSpace(s), "\n\n") {
		out = append(out, prose(strings.Join(strings.Fields(p), " ")))
	}
	return strings.Join(out, "\n\n")
}

// dedent removes the two-space indent of cobra examples.
func dedent(s string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimPrefix(l, "  ")
	}
	return strings.Join(lines, "\n")
}

// anchor is the GitHub heading anchor of a command path.
func anchor(s string) string { return strings.ReplaceAll(strings.ToLower(s), " ", "-") }

// cell makes text safe in a Markdown table cell.
func cell(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "|", `\|`), "\n", " ")
}

// prose escapes the characters Markdown would read as HTML or emphasis,
// such as the <port> in http://localhost:<port>, outside code spans; in a
// code span a backslash would show.
func prose(s string) string {
	parts := strings.Split(s, "`")
	for i := 0; i < len(parts); i += 2 {
		parts[i] = strings.NewReplacer("<", `\<`, "*", `\*`).Replace(parts[i])
	}
	return strings.Join(parts, "`")
}


// sentenceCase starts flag help, written in lower case for the terminal,
// with a capital and ends it with a full stop.
func sentenceCase(s string) string {
	if s == "" {
		return s
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}
