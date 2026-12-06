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
	Format  string `json:"format"`
	OK      bool   `json:"ok"`
	Results []struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Reason string `json:"reason"`
	} `json:"results"`
}

func TestBrokenToolFailsExactlyItsFlaws(t *testing.T) {
	ctx := context.Background()
	nw, err := network.New(ctx, network.WithInternal())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = nw.Remove(context.Background()) })

	start(ctx, t, testcontainers.ContainerRequest{
		FromDockerfile: dockerfile("samples/broken-tool/Dockerfile"),
		Networks:       []string{nw.Name},
		NetworkAliases: map[string][]string{nw.Name: {toolHost}},
		Env:            map[string]string{"GREENROOM_ISSUER": issuer, "TOOL_URL": toolURL},
		WaitingFor:     wait.ForLog("broken-tool listening on").WithStartupTimeout(5 * time.Minute),
	})
	greenroom := start(ctx, t, testcontainers.ContainerRequest{
		FromDockerfile: dockerfile("tests/e2e/greenroom.Dockerfile"),
		Networks:       []string{nw.Name},
		NetworkAliases: map[string][]string{nw.Name: {lmsHost}},
		Files: []testcontainers.ContainerFile{{
			HostFilePath: filepath.Join("testdata", "broken.yaml"), ContainerFilePath: "/e2e/greenroom.yaml", FileMode: 0o644,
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
	if state.ExitCode != 1 {
		t.Fatalf("exit code %d, want 1 (a check failed). Logs:\n%s", state.ExitCode, logs)
	}
	rep := parseReport(t, logs)
	want := map[string]string{"SEC-02": "failed", "SEC-06": "failed", "SEC-10": "failed", "SEC-12": "failed"}
	if rep.Format != "greenroom.report" || rep.OK || len(rep.Results) < 21 {
		t.Fatalf("report: %+v", rep)
	}
	for _, r := range rep.Results {
		status := want[r.ID]
		if status == "" {
			status = "passed"
		}
		if r.Status != status {
			t.Errorf("%s: %s, want %s: %s", r.ID, r.Status, status, r.Reason)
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
