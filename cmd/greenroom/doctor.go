package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/mghabin/greenroom/internal/console"
	"github.com/mghabin/greenroom/internal/core/doctor"
	"github.com/mghabin/greenroom/internal/logging"
	"github.com/mghabin/greenroom/internal/report"
)

type doctorFlags struct {
	platform platformFlags
	tool     string
}

func newDoctorCmd(a *app) *cobra.Command {
	var f doctorFlags
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check that Greenroom and your tool work together",
		Long: `Check the setup between Greenroom and your tool before running checks: that
the tool's login URL answers and sends a valid authentication request back,
that the tool accepts a valid launch, that its clock agrees with Greenroom's,
and that its key set, if the scenario names one, can be fetched and read.
Doctor makes one valid launch, and says what to fix first.

Exit codes: 0 Greenroom and the tool work together, perhaps with warnings; 2 a
usage or scenario error; 3 a problem was found; 130 interrupted.`,
		Example: `  greenroom doctor --scenario greenroom.yaml

  # The demo platform, with your tool's URLs
  greenroom doctor --tool-login-url http://localhost:3000/login --tool-launch-url http://localhost:3000/launch`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runDoctor(cmd.Context(), a, &f) },
	}
	fs := cmd.Flags()
	fs.SortFlags = false
	fs.StringVar(&f.tool, "tool", "", "the tool to check, by name (default: the scenario's only tool)")
	f.platform.register(cmd, "the checked tool's")
	return cmd
}

func runDoctor(ctx context.Context, a *app, f *doctorFlags) error {
	key := f.platform.signingKey()
	sc, source, err := f.platform.loadScenario()
	if err != nil {
		return err
	}
	tool, err := pickTool("greenroom doctor", sc, f.tool)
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
	p, err := f.platform.start("greenroom doctor", sc, source, key, logger, a.stderr)
	if err != nil {
		return err
	}
	stop := p.background()
	ds := []doctor.Diagnosis{
		{Name: doctor.NameScenario, Status: doctor.OK, Detail: fmt.Sprintf("%s: %s.", source, sc)},
		{Name: doctor.NameGreenroom, Status: doctor.OK, Detail: fmt.Sprintf("Listening at %s. Your tool fetches Greenroom's keys from %s/.well-known/jwks.json.", p.issuer, p.issuer)},
	}
	found, err := p.srv.Diagnose(ctx, tool.Name)
	stop()
	if err != nil {
		return usage("greenroom doctor: " + err.Error())
	}
	ds = append(ds, found...)
	healthy := doctor.Healthy(ds)

	if a.json {
		if err := writeJSON(a.stdout, struct {
			OK        bool               `json:"ok"`
			Diagnoses []doctor.Diagnosis `json:"diagnoses"`
		}{healthy, ds}); err != nil {
			return err
		}
	} else {
		report.Doctor(a.stdout, report.Run{Version: version, Scenario: source, Tool: tool.Name, ToolURL: tool.LoginURL}, ds,
			f.nextCommand(), report.PrettyOptions{Color: console.Color(a.stdout, a.noColor), Width: console.Width(a.stdout)})
	}
	switch {
	case ctx.Err() != nil:
		return &exitError{exitInterrupted, "greenroom doctor: interrupted."}
	case !healthy:
		return &exitError{code: exitEnvironment}
	}
	return nil
}

// nextCommand is the greenroom test command for the same scenario, tool
// and address: the address is the issuer's port, which the tool trusts.
func (f *doctorFlags) nextCommand() string {
	addr := f.platform.addr
	if addr == defaultAddr || f.platform.sc != nil && f.platform.sc.Options["addr"] != nil {
		addr = "" // greenroom test finds it on its own
	}
	cmd := []string{"greenroom test"}
	for _, fl := range []struct{ name, value string }{
		{"--scenario", f.platform.scenario}, {"--tool", f.tool},
		{"--tool-login-url", f.platform.login}, {"--tool-launch-url", f.platform.launch},
		{"--addr", addr},
	} {
		if fl.value != "" {
			cmd = append(cmd, fl.name, fl.value)
		}
	}
	return strings.Join(cmd, " ")
}
