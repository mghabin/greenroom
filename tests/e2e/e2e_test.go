//go:build e2e

// Package e2e runs Greenroom and sample tools in containers, on a Docker
// network with no internet access (CMP-03, CMP-05, SAFE-05). Run it with
//
//	go test -tags e2e ./tests/e2e
//
// Docker must be running. The images are built from this repository.
package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
)

// Greenroom and the tool share the site e2e.test, so the tool's
// SameSite=Lax state cookie comes back with the launch.
const (
	lmsHost  = "lms.e2e.test"
	toolHost = "tool.e2e.test"
	issuer   = "http://" + lmsHost + ":7357"
	toolURL  = "http://" + toolHost + ":3000"
)

// report is the part of Greenroom's JSON report these tests read.
type report struct {
	Format     string  `json:"format"`
	OK         bool    `json:"ok"`
	DurationMS float64 `json:"duration_ms"`
	Results    []struct {
		ID       string `json:"id"`
		Status   string `json:"status"`
		Reason   string `json:"reason"`
		Attempts []struct {
			Change   string `json:"change"`
			Evidence struct {
				Status int    `json:"status"`
				Body   string `json:"body"`
			} `json:"evidence"`
		} `json:"attempts"`
	} `json:"results"`
}

func TestBrokenToolFailsExactlyItsFlaws(t *testing.T) {
	code, rep, logs := runChecks(t, "samples/broken-tool/Dockerfile", "broken-tool listening on", "broken.yaml")
	if code != 1 {
		t.Fatalf("exit code %d, want 1 (a check failed). Logs:\n%s", code, logs)
	}
	expect(t, rep, map[string]string{"SEC-02": "failed", "SEC-06": "failed", "SEC-10": "failed", "SEC-12": "failed",
		"SVC-01": "skipped", "SVC-02": "skipped", "SVC-03": "skipped", "SVC-04": "skipped", "SVC-05": "skipped", "SVC-06": "skipped"})
}

// The .NET reference tool, built on LtiAdvantage, passes every check (CMP-05)
// it can: it does no deep linking yet, so CORE-05 and CORE-06 are skipped,
// and calls no service yet, so the services suite is (M4-6).
func TestDotnetToolPassesEveryCheck(t *testing.T) {
	code, rep, logs := runChecks(t, "samples/dotnet-tool/Dockerfile", "Now listening on", "dotnet.yaml")
	expect(t, rep, map[string]string{"CORE-05": "skipped", "CORE-06": "skipped",
		"SVC-01": "skipped", "SVC-02": "skipped", "SVC-03": "skipped", "SVC-04": "skipped", "SVC-05": "skipped", "SVC-06": "skipped"})
	if code != 0 {
		t.Fatalf("exit code %d, want 0. Logs:\n%s", code, logs)
	}
	// PERF-04: every suite against the .NET reference tool in 10 s.
	took := time.Duration(rep.DurationMS * float64(time.Millisecond))
	if took > 10*time.Second {
		t.Errorf("PERF-04: the suites took %v against the .NET tool, over the budget of 10 s", took)
	} else {
		t.Logf("PERF-04: the suites took %v against the .NET tool, within the budget of 10 s", took.Round(time.Millisecond))
	}
}

// The Python reference tool, built on PyLTI1p3, passes every check (CMP-05),
// the services suite and deep linking included: its actions read the roster
// and post a grade.
func TestPythonToolPassesEveryCheck(t *testing.T) {
	code, rep, logs := runChecks(t, "samples/python-tool/Dockerfile", "Listening at:", "python.yaml")
	expect(t, rep, nil)
	if code != 0 {
		t.Fatalf("exit code %d, want 0. Logs:\n%s", code, logs)
	}
}

// runChecks starts a tool from its Dockerfile, waits for its ready line, and
// runs greenroom test against it with the scenario from testdata, all on an
// internal network. It returns Greenroom's exit code, report and output.
func runChecks(t *testing.T, toolDockerfile, ready, scenario string) (int, report, string) {
	t.Helper()
	ctx := context.Background()
	nw, err := network.New(ctx, network.WithInternal())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = nw.Remove(context.Background()) })

	start(ctx, t, testcontainers.ContainerRequest{
		FromDockerfile: dockerfile(toolDockerfile),
		Networks:       []string{nw.Name},
		NetworkAliases: map[string][]string{nw.Name: {toolHost}},
		Env:            map[string]string{"GREENROOM_ISSUER": issuer, "TOOL_URL": toolURL},
		WaitingFor:     wait.ForLog(ready).WithStartupTimeout(10 * time.Minute),
	})
	greenroom := start(ctx, t, testcontainers.ContainerRequest{
		FromDockerfile: dockerfile("tests/e2e/greenroom.Dockerfile"),
		Networks:       []string{nw.Name},
		NetworkAliases: map[string][]string{nw.Name: {lmsHost}},
		Files: []testcontainers.ContainerFile{{
			HostFilePath: filepath.Join("testdata", scenario), ContainerFilePath: "/e2e/greenroom.yaml", FileMode: 0o644,
		}},
		Cmd: []string{
			"test", "--scenario", "/e2e/greenroom.yaml", "--json", "--github=false",
			"--addr", "0.0.0.0:7357", "--allow-host", lmsHost + ":7357",
		},
		WaitingFor: wait.ForExit().WithExitTimeout(5 * time.Minute),
	})
	state, err := greenroom.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	logs := containerLogs(ctx, t, greenroom)
	return state.ExitCode, parseReport(t, logs), logs
}

// expect checks each result: the checks in want have that status, and every
// other check passed.
func expect(t *testing.T, rep report, want map[string]string) {
	t.Helper()
	if rep.Format != "greenroom.report" || len(rep.Results) < 21 {
		t.Fatalf("report: %+v", rep)
	}
	for _, r := range rep.Results {
		status := want[r.ID]
		if status == "" {
			status = "passed"
		}
		if r.Status != status {
			// One line per check, with what the tool answered, so CI's summary shows it.
			var answers []string
			for _, a := range r.Attempts {
				body := strings.Join(strings.Fields(a.Evidence.Body), " ")
				if len(body) > 160 {
					body = body[:160] + "…"
				}
				answers = append(answers, fmt.Sprintf("[%s] %d %s", a.Change, a.Evidence.Status, body))
			}
			t.Errorf("%s: %s, want %s: %s Answers: %s", r.ID, r.Status, status, r.Reason, strings.Join(answers, "; "))
		}
	}
}

// dockerfile builds an image from this repository with the given Dockerfile.
func dockerfile(path string) testcontainers.FromDockerfile {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		panic(err)
	}
	return testcontainers.FromDockerfile{Context: root, Dockerfile: path, PrintBuildLog: true}
}

// start runs a container until its wait strategy is met, and removes it at the end of the test.
func start(ctx context.Context, t *testing.T, req testcontainers.ContainerRequest) testcontainers.Container {
	t.Helper()
	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{ContainerRequest: req, Started: true})
	if c != nil {
		t.Cleanup(func() {
			if t.Failed() {
				t.Logf("logs of %s:\n%s", req.FromDockerfile.Dockerfile, containerLogs(context.Background(), t, c))
			}
			_ = c.Terminate(context.Background())
		})
	}
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func containerLogs(ctx context.Context, t *testing.T, c testcontainers.Container) string {
	t.Helper()
	rc, err := c.Logs(ctx)
	if err != nil {
		return "(no logs: " + err.Error() + ")"
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		return "(logs cut short: " + err.Error() + ")"
	}
	return string(b)
}

// parseReport finds the JSON report in the container's output, after any
// warnings Greenroom wrote to stderr.
func parseReport(t *testing.T, logs string) report {
	t.Helper()
	i := strings.Index(logs, "{\n")
	if i < 0 {
		t.Fatalf("no JSON report in:\n%s", logs)
	}
	var rep report
	if err := json.NewDecoder(strings.NewReader(logs[i:])).Decode(&rep); err != nil {
		t.Fatalf("%v in:\n%s", err, logs)
	}
	return rep
}
