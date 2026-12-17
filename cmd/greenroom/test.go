package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/mghabin/greenroom/internal/console"
	"github.com/mghabin/greenroom/internal/core/checks"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/logging"
	"github.com/mghabin/greenroom/internal/report"
	"github.com/mghabin/greenroom/internal/suggest"
)

type testFlags struct {
	platform platformFlags
	tool     string
	sel      checks.Selection
	strict   bool
	junit    string
	html     string
	github   bool
	wait     time.Duration
}

func newTestCmd(a *app) *cobra.Command {
	var f testFlags
	cmd := &cobra.Command{
		Use:   "test",
		Short: "Run the checks against your tool",
		Long: `Run Greenroom's checks against your tool: valid launches it must accept, and
broken or forged ones it must reject. Greenroom starts the platform, makes each
launch with its own headless browser, and reports each check as it finishes,
then what to do about each one that did not pass.

Exit codes: 0 every check passed; 1 a check failed; 2 a usage or scenario
error; 3 an environment problem, such as a tool that cannot be reached; 130 the
run was interrupted.`,
		Example: `  # Every check, against the tool in your scenario
  greenroom test --scenario greenroom.yaml

  # The security suite, with a JUnit report for CI
  greenroom test --scenario greenroom.yaml --suite security --junit greenroom.xml

  # One HTML file to attach to a bug report
  greenroom test --scenario greenroom.yaml --html greenroom-report.html

  # One check, typed loosely, against your tool on the demo platform
  greenroom test --check sec10 --tool-login-url http://localhost:3000/login --tool-launch-url http://localhost:3000/launch

  # In CI, with the tool still starting
  greenroom test --scenario greenroom.yaml --wait 60s`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runChecks(cmd.Context(), a, &f) },
	}
	fs := cmd.Flags()
	fs.SortFlags = false
	fs.StringVar(&f.tool, "tool", "", "the tool to test, by name (default: the scenario's only tool)")
	fs.StringSliceVar(&f.sel.Suites, "suite", nil, "run these suites: core, security, services (default: all)")
	fs.StringSliceVar(&f.sel.Checks, "check", nil, "run these checks, such as SEC-10; repeat the flag or separate with commas. With --suite, both run")
	fs.StringSliceVar(&f.sel.Skip, "skip", nil, "leave these checks out")
	fs.BoolVar(&f.strict, "strict", false, "fail the run on warnings too")
	fs.StringVar(&f.junit, "junit", "", "also write a JUnit XML report to this file")
	fs.StringVar(&f.html, "html", "", "also write a self-contained HTML report to this file, with every message of each check that did not pass")
	fs.BoolVar(&f.github, "github", os.Getenv("GITHUB_ACTIONS") == "true",
		"annotate the GitHub Actions run and write its job summary (on by default in GitHub Actions)")
	fs.DurationVar(&f.wait, "wait", 0, "wait up to this long, such as 30s, for the tool to accept connections before the first check")
	f.platform.register(cmd, "the tested tool's")
	return cmd
}

func runChecks(ctx context.Context, a *app, f *testFlags) error {
	plan, err := checks.Select(f.sel)
	if err != nil {
		return usage("greenroom test: " + err.Error())
	}
	if len(plan.Checks) == 0 {
		return usage("greenroom test: nothing to run: the selection has no checks, or --skip leaves none. Run \"greenroom explain\" to list them.")
	}
	key := f.platform.signingKey()
	sc, source, err := f.platform.loadScenario()
	if err != nil {
		return err
	}
	tool, err := pickTool("greenroom test", sc, f.tool)
	if err != nil {
		return err
	}
	if err := f.platform.override(sc, tool); err != nil {
		return err
	}
	logger := logging.Discard()
	if f.platform.verbose {
		logger = logging.New(a.stderr, true)
	}
	p, err := f.platform.start("greenroom test", sc, source, key, logger, a.stderr)
	if err != nil {
		return err
	}
	stop := p.background()
	if f.wait > 0 {
		// The platform is up first: a tool may fetch Greenroom's keys as it starts.
		if err := waitForTool(ctx, "greenroom test", tool.LoginURL, f.wait, a.stderr); err != nil {
			stop()
			return err
		}
	}

	about := report.Run{Version: version, Scenario: source, Tool: tool.Name, ToolURL: tool.LoginURL}
	runner := p.srv.CheckRunner(tool.Name)
	runner.Strict = f.strict
	var pretty *report.Pretty
	if !a.json {
		pretty = report.NewPretty(a.stdout, report.PrettyOptions{
			Color:  console.Color(a.stdout, a.noColor),
			Width:  console.Width(a.stdout),
			Strict: f.strict,
		})
		pretty.Begin(about, plan)
		runner.Observer = pretty
	}
	rep := runner.Run(ctx, plan)
	stop()

	var problems []string
	if pretty != nil {
		pretty.End(rep)
	} else if err := report.WriteJSON(a.stdout, about, rep); err != nil {
		problems = append(problems, "cannot write the JSON report: "+err.Error())
	}
	if f.junit != "" {
		if err := writeReport(f.junit, false, func(w io.Writer) error { return report.WriteJUnit(w, about, rep) }); err != nil {
			problems = append(problems, fmt.Sprintf("cannot write %s: %v", f.junit, err))
		}
	}
	if f.html != "" {
		if err := writeReport(f.html, false, func(w io.Writer) error { return p.srv.WriteHTMLReport(w, rep) }); err != nil {
			problems = append(problems, fmt.Sprintf("cannot write %s: %v", f.html, err))
		}
	}
	if f.github {
		annotations := a.stdout
		if a.json {
			annotations = a.stderr // stdout holds only JSON; the runner reads workflow commands from both
		}
		if err := report.GitHubAnnotations(annotations, rep); err != nil {
			problems = append(problems, "cannot write GitHub annotations: "+err.Error())
		}
		if path := os.Getenv("GITHUB_STEP_SUMMARY"); path != "" {
			if err := writeReport(path, true, func(w io.Writer) error { return report.GitHubSummary(w, about, rep) }); err != nil {
				problems = append(problems, "cannot write the GitHub job summary: "+err.Error())
			}
		}
	}

	switch {
	case ctx.Err() != nil:
		return &exitError{exitInterrupted, "greenroom test: interrupted. The checks that had not run are marked skipped."}
	case len(problems) > 0:
		return environment("greenroom test: " + strings.Join(problems, "\ngreenroom test: "))
	case rep.Environment():
		return &exitError{code: exitEnvironment}
	case !rep.OK():
		return &exitError{code: exitFailed}
	}
	return nil
}

// pickTool finds the tool a command works with: the one named, or the
// scenario's only tool. cmd names the command in messages.
func pickTool(cmd string, sc *scenario.Scenario, name string) (*scenario.Tool, error) {
	names := make([]string, len(sc.Tools))
	for i, t := range sc.Tools {
		names[i] = t.Name
	}
	if name == "" {
		if len(sc.Tools) == 1 {
			return &sc.Tools[0], nil
		}
		return nil, usage(fmt.Sprintf("%s: the scenario has %d tools: %s. Choose one with --tool.", cmd, len(names), strings.Join(names, ", ")))
	}
	if t, ok := sc.Tool(name); ok {
		return t, nil
	}
	hint := ""
	if s, ok := suggest.Closest(name, names); ok {
		hint = fmt.Sprintf(" Did you mean %q?", s)
	}
	return nil, usage(fmt.Sprintf("%s: the scenario has no tool %q.%s Its tools: %s.", cmd, name, hint, strings.Join(names, ", ")))
}

// writeReport writes a report file, making its directory if needed. With
// appendTo, it adds to the end of the file, as GitHub's job summary wants.
func writeReport(path string, appendTo bool, write func(io.Writer) error) error {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if appendTo {
		flags = os.O_WRONLY | os.O_CREATE | os.O_APPEND
	}
	file, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		return err
	}
	if err := write(file); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}
