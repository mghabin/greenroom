// Command greenroom runs a mock LMS for testing LTI 1.3 tools.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/mghabin/greenroom/internal/suggest"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// Exit codes (CLI-03).
const (
	exitOK          = 0
	exitFailed      = 1   // a check failed
	exitUsage       = 2   // bad flags or arguments, or an invalid scenario (CFG-01)
	exitEnvironment = 3   // a port, file or the tool could not be reached (REL-03)
	exitInterrupted = 130 // stopped with Ctrl+C: 128 + SIGINT, as shells report it
)

func init() {
	// Commands are listed in the order a new user needs them, not alphabetically.
	cobra.EnableCommandSorting = false
}

// app is what every command shares: where output goes, and the global flags.
type app struct {
	stdout, stderr io.Writer
	// json asks for machine-readable output on stdout (CLI-04).
	json bool
	// noColor turns colour off, as NO_COLOR does (CLI-04).
	noColor bool
}

// exitError ends a command with an exit code. Commands write their own
// messages, so each can say what happened and what to do next (USE-02); the
// message is printed to standard error as it is.
type exitError struct {
	code int
	msg  string
}

func (e *exitError) Error() string { return e.msg }

// usage is an error in what the user asked for: flags, arguments or the scenario.
func usage(msg string) error { return &exitError{exitUsage, msg} }

// environment is a problem outside the user's request: a busy port, an
// unwritable file, a tool that cannot be reached.
func environment(msg string) error { return &exitError{exitEnvironment, msg} }

// run is the whole command line, with its streams passed in for tests. It
// returns the exit code.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	a := &app{stdout: stdout, stderr: stderr}
	root := newRoot(a)
	if args == nil {
		args = []string{} // nil would make cobra read os.Args
	}
	root.SetArgs(args)
	cmd, err := root.ExecuteContextC(ctx)
	if err == nil {
		return exitOK
	}
	var ee *exitError
	if errors.As(err, &ee) {
		if ee.msg != "" {
			fmt.Fprintln(stderr, ee.msg)
		}
		return ee.code
	}
	// Cobra's own errors: an unknown command, flag or argument.
	if cmd == nil {
		cmd = root
	}
	msg := strings.TrimRight(err.Error(), "\n")
	gap := ""
	if strings.Contains(msg, "\n") {
		gap = "\n"
	}
	fmt.Fprintf(stderr, "Error: %s\n%sRun '%s --help' for usage.\n", msg, gap, cmd.CommandPath())
	return exitUsage
}

func newRoot(a *app) *cobra.Command {
	root := &cobra.Command{
		Use:   "greenroom",
		Short: "A mock LMS for testing LTI 1.3 tools",
		Long: `Greenroom is a mock LMS for testing LTI 1.3 tools. It launches your tool as a
teacher or a student, its inspector shows every message of every launch, and its
checks tell you whether your tool rejects forged and broken launches.

Every flag can also be set with an environment variable, GREENROOM_ and the
flag's name, such as GREENROOM_ADDR for --addr, or in the options of the
scenario. A flag beats a variable, which beats the scenario.`,
		Example: `  # Start the demo platform and the inspector
  greenroom up

  # Write a scenario for your tool, start Greenroom with it, and run the checks
  greenroom init --login-url http://localhost:3000/login --launch-url http://localhost:3000/launch
  greenroom up --scenario greenroom.yaml
  greenroom test --scenario greenroom.yaml`,
		Version:       version,
		SilenceErrors: true, // run prints errors, the same way for every command
		SilenceUsage:  true,
	}
	root.SetOut(a.stdout)
	root.SetErr(a.stderr)
	root.SetVersionTemplate("greenroom {{.Version}}\n")
	// Shell completion works, but is not one of the six commands (CLI-01, CLI-07).
	root.CompletionOptions.HiddenDefaultCmd = true
	root.SetFlagErrorFunc(flagError)
	// A flag not given on the command line comes from its GREENROOM_*
	// variable, if set (CFG-06).
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error { return applyEnv(cmd, os.LookupEnv) }
	root.PersistentFlags().BoolVar(&a.json, "json", false, "print machine-readable JSON on standard output")
	root.PersistentFlags().BoolVar(&a.noColor, "no-color", false, "turn colour off (setting NO_COLOR does too)")
	root.AddCommand(newUpCmd(a), newTestCmd(a), newInitCmd(a), newExplainCmd(a), newDoctorCmd(a), newMCPCmd(a), newVersionCmd(a))
	return root
}

// noArgs rejects positional arguments.
func noArgs(_ *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("unexpected argument %q", args[0])
	}
	return nil
}

// flagError adds "did you mean" to an unknown flag (CLI-02). A long flag
// typed with one dash, such as -scenario, gets its two-dash spelling.
func flagError(cmd *cobra.Command, err error) error {
	msg := err.Error()
	typed, ok := strings.CutPrefix(msg, "unknown flag: --")
	if !ok {
		i := strings.LastIndex(msg, " in -")
		if !strings.HasPrefix(msg, "unknown shorthand flag:") || i < 0 {
			return err
		}
		typed = msg[i+len(" in -"):]
	}
	typed, _, _ = strings.Cut(typed, "=")
	var names []string
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		if !f.Hidden {
			names = append(names, f.Name)
		}
	})
	if s, ok := suggest.Closest(typed, names); ok {
		return fmt.Errorf("%w\n\nDid you mean this?\n\t--%s", err, s)
	}
	return err
}

// writeJSON prints v as indented JSON.
func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return environment(fmt.Sprintf("greenroom: cannot write the output: %v", err))
	}
	return nil
}

func newVersionCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print Greenroom's version",
		// --version prints the same; the command stays for scripts and for --json.
		Hidden: true,
		Args:   noArgs,
		RunE: func(*cobra.Command, []string) error {
			if a.json {
				return writeJSON(a.stdout, struct {
					Version string `json:"version"`
					Go      string `json:"go"`
					OS      string `json:"os"`
					Arch    string `json:"arch"`
				}{version, runtime.Version(), runtime.GOOS, runtime.GOARCH})
			}
			fmt.Fprintln(a.stdout, "greenroom", version)
			return nil
		},
	}
}
