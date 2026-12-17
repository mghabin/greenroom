package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/mghabin/greenroom/internal/core/scenario"
)

func newInitCmd(a *app) *cobra.Command {
	var (
		o     scenario.StarterOptions
		out   string
		force bool
	)
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Write a starter scenario for your tool",
		Long: `Write a scenario file for your tool: the platform, a course, and a teacher and a
student to launch as, with your tool's URLs filled in. Edit it to match your
course, then start Greenroom with it.`,
		Example: `  greenroom init --login-url http://localhost:3000/login --launch-url http://localhost:3000/launch
  greenroom up --scenario greenroom.yaml

  # Print the scenario instead of writing a file
  greenroom init --login-url http://localhost:3000/login --launch-url http://localhost:3000/launch --out -`,
		Args: noArgs,
		RunE: func(*cobra.Command, []string) error { return writeStarter(a, o, out, force) },
	}
	f := cmd.Flags()
	f.SortFlags = false
	f.StringVar(&o.LoginURL, "login-url", "", "your tool's OIDC login initiation URL (required)")
	f.StringVar(&o.LaunchURL, "launch-url", "", "your tool's launch URL (required)")
	f.StringVar(&o.ToolName, "name", "my-tool", "tool name, also the default client ID")
	f.StringVar(&o.DeepLinkingURL, "deep-linking-url", "", "your tool's deep linking URL")
	f.StringVar(&o.JWKSURL, "jwks-url", "", "your tool's public key set URL")
	f.StringVar(&o.AcceptedText, "accepted-text", "", "text your tool shows only after a successful launch")
	f.StringVar(&out, "out", "greenroom.yaml", "file to write, or - for standard output")
	f.BoolVar(&force, "force", false, "overwrite the file if it exists")
	return cmd
}

func writeStarter(a *app, o scenario.StarterOptions, out string, force bool) error {
	if o.LoginURL == "" || o.LaunchURL == "" {
		return usage("greenroom init: --login-url and --launch-url are required.\n" +
			"Example: greenroom init --login-url http://localhost:3000/login --launch-url http://localhost:3000/launch")
	}
	if out == "-" && a.json {
		return usage("greenroom init: --out - and --json both write to standard output. Choose one.")
	}
	o.Version = version
	data, err := scenario.Starter(o)
	if err != nil {
		return usage(err.Error())
	}
	if out == "-" {
		if _, err := a.stdout.Write(data); err != nil {
			return environment(fmt.Sprintf("greenroom init: cannot write the output: %v", err))
		}
		return nil
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	file, err := os.OpenFile(out, flags, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return usage(fmt.Sprintf("greenroom init: %s already exists. Use --force to overwrite it, or --out to pick another file.", out))
		}
		return environment(fmt.Sprintf("greenroom init: %v", err))
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		return environment(fmt.Sprintf("greenroom init: %v", err))
	}
	if err := file.Close(); err != nil {
		return environment(fmt.Sprintf("greenroom init: %v", err))
	}
	if a.json {
		return writeJSON(a.stdout, struct {
			File string `json:"file"`
		}{out})
	}
	fmt.Fprintf(a.stdout, "Wrote %s. Start Greenroom with:\n\n  greenroom up --scenario %s\n\n"+
		"Greenroom signs with greenroom-key.pem, which it makes the first time it runs: keep that file out of version control.\n", out, out)
	return nil
}
