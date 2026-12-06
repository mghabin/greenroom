package httpserver

import (
	"context"
	"errors"

	"github.com/mghabin/greenroom/internal/core/checks"
)

// CheckLauncher returns the platform as a checks.Launcher: each launch a
// check asks for runs headless, like RunLaunch, with the check's mutation.
func (s *Server) CheckLauncher() checks.Launcher { return checkLauncher{s} }

type checkLauncher struct{ s *Server }

func (l checkLauncher) Launch(ctx context.Context, req checks.LaunchRequest) (checks.Observation, error) {
	res, err := l.s.runLaunch(ctx,
		LaunchRequest{Tool: req.Tool, Role: string(req.As)},
		checkRun{id: req.Check, mutation: req.Mutation, expect: req.Expect})
	var bad *BadLaunchError
	if errors.As(err, &bad) && bad.Param == "role" {
		return checks.Observation{}, &checks.UnavailableError{
			Reason: "the scenario has no " + string(req.As) + " to launch as. " + bad.Fix,
		}
	}
	if res == nil {
		return checks.Observation{}, err
	}
	return checks.Observation{Exchange: res.Exchange, ReachedTool: res.ReachedTool, Outcome: res.Outcome}, err
}
