package httpserver_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mghabin/greenroom/internal/core/doctor"
	"github.com/mghabin/greenroom/internal/httpserver"
)

func diagnoses(ds []doctor.Diagnosis) map[string]doctor.Diagnosis {
	m := map[string]doctor.Diagnosis{}
	for _, d := range ds {
		m[d.Name] = d
	}
	return m
}

func TestDiagnoseHealthyTool(t *testing.T) {
	e := startHeadless(t, headlessOpts{ownJWKS: true})
	ds, err := e.srv.Diagnose(context.Background(), "t1")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range ds {
		names = append(names, d.Name)
		if d.Status != doctor.OK {
			t.Errorf("%s: %s: %s (%s)", d.Name, d.Status, d.Detail, d.Fix)
		}
	}
	if got := strings.Join(names, ", "); got != "Login URL, Auth request, Launch, Clock, Key set" {
		t.Errorf("diagnoses in order: %s", got)
	}
	m := diagnoses(ds)
	if !strings.Contains(m[doctor.NameLaunch].Detail, "Pat Learner") || !strings.Contains(m[doctor.NameKeySet].Detail, "has 1 RSA key") {
		t.Errorf("details: %+v", ds)
	}
	// The launch is in the event log like any other.
	if ex := e.srv.Exchanges(); len(ex) != 1 || !ex[0].OK() {
		t.Errorf("exchanges: %+v", ex)
	}
}

func TestDiagnoseProblems(t *testing.T) {
	t.Run("unregistered redirect URI", func(t *testing.T) {
		e := startHeadless(t, headlessOpts{badRedir: true})
		ds, err := e.srv.Diagnose(context.Background(), "t1")
		if err != nil {
			t.Fatal(err)
		}
		m := diagnoses(ds)
		auth := m[doctor.NameAuth]
		// The launch and the clock wait for the problem to be fixed; the key set does not depend on them.
		if doctor.Healthy(ds) || auth.Status != doctor.Problem || !strings.Contains(auth.Detail, "redirect_uri") ||
			m[doctor.NameLaunch].Status != doctor.Skipped || m[doctor.NameClock].Status != doctor.Skipped || m[doctor.NameKeySet].Status != doctor.OK {
			t.Errorf("%+v", ds)
		}
	})
	t.Run("tool down", func(t *testing.T) {
		e := startHeadless(t, headlessOpts{})
		e.tool.Close()
		ds, err := e.srv.Diagnose(context.Background(), "t1")
		if err != nil {
			t.Fatal(err)
		}
		if login := diagnoses(ds)[doctor.NameLogin]; login.Status != doctor.Problem || !strings.Contains(login.Detail, "got no answer") {
			t.Errorf("%+v", ds)
		}
	})
	t.Run("rejected launch", func(t *testing.T) {
		e := startHeadless(t, headlessOpts{crossSite: true}) // the SameSite=Lax state cookie stays behind
		ds, err := e.srv.Diagnose(context.Background(), "t1")
		if err != nil {
			t.Fatal(err)
		}
		l := diagnoses(ds)[doctor.NameLaunch]
		if l.Status != doctor.Problem || !strings.Contains(l.Detail, "Cookie tt_state was not sent") || !strings.Contains(l.Fix, "client ID client-1") {
			t.Errorf("%+v", l)
		}
	})
	t.Run("unknown tool", func(t *testing.T) {
		e := startHeadless(t, headlessOpts{})
		_, err := e.srv.Diagnose(context.Background(), "nope")
		var bad *httpserver.BadLaunchError
		if !errors.As(err, &bad) || bad.Param != "tool" {
			t.Errorf("err = %v", err)
		}
	})
}
