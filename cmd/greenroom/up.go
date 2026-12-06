package main

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/mghabin/greenroom/internal/logging"
)

func newUpCmd(a *app) *cobra.Command {
	var f platformFlags
	cmd := &cobra.Command{
		Use:   "up",
		Short: "Start the platform and the inspector",
		Long: `Start Greenroom: an LTI 1.3 platform for your tool to launch from, and the
inspector, which shows every message of every launch. With no scenario,
Greenroom starts its built-in demo, Greenroom Academy.

With --json, Greenroom prints one line of JSON once it serves: its URL and,
for each tool, the values to register Greenroom with.`,
		Example: `  # The demo, launching your tool
  greenroom up --tool-login-url http://localhost:3000/login --tool-launch-url http://localhost:3000/launch

  # Your own scenario, written by greenroom init
  greenroom up --scenario greenroom.yaml`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return up(cmd.Context(), a, &f) },
	}
	cmd.Flags().SortFlags = false
	f.register(cmd.Flags(), "the first tool's")
	return cmd
}

func up(ctx context.Context, a *app, f *platformFlags) error {
	key := f.signingKey()
	sc, source, err := f.loadScenario()
	if err != nil {
		return err
	}
	if err := f.override(sc, &sc.Tools[0]); err != nil {
		return err
	}
	p, err := f.start("greenroom up", sc, source, key, logging.New(a.stderr, f.verbose), a.stderr)
	if err != nil {
		return err
	}
	if a.json {
		if err := p.printReady(a.stdout); err != nil {
			p.srv.Close()
			p.ln.Close()
			return err
		}
	} else {
		p.printBanner(a.stdout)
	}
	return p.serve(ctx)
}
