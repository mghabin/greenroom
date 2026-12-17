package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mghabin/greenroom/internal/core/scenario"
)

func TestDoctorHealthy(t *testing.T) {
	e := startTool(t)
	code, out, errb := runCmd("doctor", "--scenario", e.scenario, "--addr", e.addr, "--key", e.key)
	if code != exitOK {
		t.Fatalf("code %d\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}
	for _, want := range []string{
		"  ✓ Scenario      " + e.scenario + ": ",
		"  ✓ Greenroom     Listening at http://localhost:",
		"  ✓ Login URL     GET " + e.toolURL + "/login answered 302 in ",
		"  ✓ Auth request  All 8 checks passed. The redirect URI is registered.\n",
		"  ✓ Launch        The tool accepted a valid launch: ",
		"  ✓ Clock         The tool's clock agrees with Greenroom's",
		"  - Key set       The scenario sets no jwks_url.",
		"\nGreenroom and your tool work together. Next: greenroom test --scenario " + e.scenario + " --addr " + e.addr + "\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout does not contain %q:\n%s", want, out)
		}
	}
}

func TestDoctorFindsProblems(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "false")
	key, _ := keyFile(t)
	down := "http://localhost:" + strings.Split(freeAddr(t), ":")[1]
	scenarioFile := writeScenario(t, down)
	code, out, errb := runCmd("doctor", "--scenario", scenarioFile, "--addr", freeAddr(t), "--key", key)
	if code != exitEnvironment {
		t.Fatalf("code %d, want %d\nstdout:\n%s\nstderr:\n%s", code, exitEnvironment, out, errb)
	}
	for _, want := range []string{
		"  ✗ Login URL     GET " + down + "/login got no answer: ",
		"fix  Start your tool, or correct login_url",
		"  - Auth request  Not reached: fix the problem above first.\n",
		"\n1 problem. Fix the first one first",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout does not contain %q:\n%s", want, out)
		}
	}

	code, out, _ = runCmd("doctor", "--json", "--scenario", scenarioFile, "--addr", freeAddr(t), "--key", key)
	var doc struct {
		OK        bool `json:"ok"`
		Diagnoses []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
			Fix    string `json:"fix"`
		} `json:"diagnoses"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != exitEnvironment || doc.OK || len(doc.Diagnoses) != 7 ||
		doc.Diagnoses[2].Name != "Login URL" || doc.Diagnoses[2].Status != "problem" || doc.Diagnoses[2].Fix == "" {
		t.Errorf("doctor --json: code %d, %v, %+v", code, err, doc)
	}
}

func TestDoctorNextCommand(t *testing.T) {
	f := doctorFlags{tool: "my-tool"}
	f.platform.login, f.platform.launch = "http://localhost:3000/login", "http://localhost:3000/launch"
	want := "greenroom test --tool my-tool --tool-login-url http://localhost:3000/login --tool-launch-url http://localhost:3000/launch"
	if got := f.nextCommand(); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	// Another address carries over: the issuer's port is part of what the tool trusts.
	f.platform.addr = "127.0.0.1:7410"
	if got := f.nextCommand(); got != want+" --addr 127.0.0.1:7410" {
		t.Errorf("another address: got %q", got)
	}
	f.platform.sc = &scenario.Scenario{Options: map[string]any{"addr": "127.0.0.1:7410"}}
	if got := f.nextCommand(); got != want {
		t.Errorf("an address the scenario sets: got %q", got)
	}
	f.platform.sc, f.platform.addr = nil, defaultAddr
	if got := f.nextCommand(); got != want {
		t.Errorf("the default address: got %q", got)
	}
}
