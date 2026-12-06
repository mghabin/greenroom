package httpserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/mghabin/greenroom/internal/core/doctor"
	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/core/scenario"
)

// Diagnose judges the setup between Greenroom and one tool, for greenroom
// doctor. It makes one valid launch, which the event log records like any
// other; reads the tool's clock from the tool's answer; and fetches the
// tool's key set when the scenario names one. Every request stays within
// SAFE-03, like a headless launch.
//
// A *BadLaunchError means the scenario cannot make the launch, such as a
// tool it does not have.
func (s *Server) Diagnose(ctx context.Context, tool string) ([]doctor.Diagnosis, error) {
	t, ok := s.sc.Tool(tool)
	if !ok {
		return nil, &BadLaunchError{events.Check{
			Param: "tool", Rule: "the tool is in the scenario", Got: tool,
			Fix: "Use the name of a tool in the scenario.",
		}}
	}
	res, err := s.RunLaunch(ctx, LaunchRequest{Tool: tool})
	var bad *BadLaunchError
	if errors.As(err, &bad) {
		return nil, err
	}
	l := doctor.Launch{Issuer: s.cfg.Issuer, Registration: s.registrationSummary(t), Err: err}
	if res != nil {
		l.Hops, l.ReachedTool, l.Outcome = res.Browser, res.ReachedTool, res.Outcome
		if ex, ok := s.log.Get(res.Exchange); ok {
			l.Title = ex.Title
			for _, st := range ex.Steps {
				if st.Name == stepAuth {
					l.Auth = &st
				}
			}
		}
	}
	ds := doctor.Launches(l)
	if res != nil && res.ReachedTool {
		ds = append(ds, doctor.Clock(res.Evidence.Header["Date"], s.cfg.Now()))
	} else {
		ds = append(ds, doctor.Diagnosis{
			Name: doctor.NameClock, Status: doctor.Skipped,
			Detail: "Not reached: Greenroom reads the tool's clock from its answer to a launch.",
		})
	}
	return append(ds, s.diagnoseKeySet(ctx, t)), nil
}

// stepAuth is the name of the exchange step that checks the tool's
// authentication request.
const stepAuth = "Authentication request"

// diagnoseKeySet fetches the tool's key set, if the scenario names one.
func (s *Server) diagnoseKeySet(ctx context.Context, t *scenario.Tool) doctor.Diagnosis {
	if t.JWKSURL == "" {
		return doctor.KeySet("", 0, nil, nil)
	}
	agent := launch.NewAgent(launch.Options{
		Allow:          s.allowOutbound,
		Timeout:        s.cfg.OutboundTimeout,
		AllowLinkLocal: s.cfg.AllowLinkLocal,
		Now:            s.cfg.Now,
	})
	trace, err := agent.Navigate(ctx, http.MethodGet, t.JWKSURL, nil, "")
	if err != nil {
		return doctor.KeySet(t.JWKSURL, 0, nil, err)
	}
	last := trace.Last()
	if last == nil {
		return doctor.KeySet(t.JWKSURL, 0, nil, errors.New(trace.Stopped))
	}
	return doctor.KeySet(t.JWKSURL, last.Status, last.Body, nil)
}

// registrationSummary is what the tool must have registered for Greenroom,
// in one line, for doctor's advice.
func (s *Server) registrationSummary(t *scenario.Tool) string {
	return fmt.Sprintf("issuer %s, client ID %s, deployment ID %s, auth URL %s/auth, key set URL %s/.well-known/jwks.json",
		s.cfg.Issuer, t.ClientID, strings.Join(t.Deployments, " or "), s.cfg.Issuer, s.cfg.Issuer)
}
