package doctor

import (
	"crypto/x509"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/core/launch"
)

const issuer = "http://localhost:7357"

func statuses(ds []Diagnosis) string {
	var s []string
	for _, d := range ds {
		s = append(s, d.Name+"="+string(d.Status))
	}
	return strings.Join(s, " ")
}

func hop(method, url string, status int) events.Hop {
	return events.Hop{Method: method, URL: url, Status: status, Millis: 3}
}

var authOK = &events.Step{Name: "Authentication request", OK: true, Detail: "All 8 checks passed."}

func TestLaunches(t *testing.T) {
	refused := &launch.UnreachableError{Method: http.MethodGet, URL: "http://localhost:3000/login?iss=x", Err: syscall.ECONNREFUSED}
	untrusted := &launch.UnreachableError{Method: http.MethodGet, URL: "https://tool.test/login", Err: x509.UnknownAuthorityError{}}
	login := hop(http.MethodGet, "http://localhost:3000/login?iss=x&login_hint=rivera", http.StatusFound)
	badAuth := &events.Step{Name: "Authentication request", OK: false, Detail: "Failed: redirect_uri exactly matches a registered redirect URI.",
		Checks: []events.Check{
			{Param: "scope", Rule: "scope includes openid", OK: true},
			{Param: "redirect_uri", Rule: "redirect_uri exactly matches a registered redirect URI", Got: "http://localhost:3000/elsewhere",
				Want: "http://localhost:3000/launch", Fix: "Send a registered redirect URI."},
		}}
	post := events.Hop{Method: http.MethodPost, URL: "http://localhost:3000/launch", Status: http.StatusUnauthorized,
		Notes: []events.CookieNote{{Cookie: "state", Message: "not sent: SameSite=Lax and this is a cross-site form post."}}}

	cases := []struct {
		name string
		l    Launch
		want string
		// in are texts that must appear in the details or fixes, in order of the diagnoses.
		in []string
	}{
		{
			"tool down", Launch{Issuer: issuer, Err: refused},
			"Login URL=problem Auth request=skipped Launch=skipped",
			[]string{"GET http://localhost:3000/login got no answer: connection refused.", "Start your tool"},
		},
		{
			"untrusted certificate", Launch{Issuer: issuer, Err: untrusted},
			"Login URL=problem Auth request=skipped Launch=skipped",
			[]string{"authority this machine does not trust", "mkcert"},
		},
		{
			"login URL answers 404", Launch{Issuer: issuer, Hops: []events.Hop{hop(http.MethodGet, "http://localhost:3000/login", http.StatusNotFound)}},
			"Login URL=problem Auth request=skipped Launch=skipped",
			[]string{"answered 404", "login initiation endpoint"},
		},
		{
			"login page does not redirect", Launch{Issuer: issuer, Hops: []events.Hop{hop(http.MethodGet, "http://localhost:3000/login", http.StatusOK)}},
			"Login URL=ok Auth request=problem Launch=skipped",
			[]string{"did not send the browser to Greenroom's auth URL, http://localhost:7357/auth", "redirect the browser"},
		},
		{
			"Greenroom unreachable", Launch{Issuer: issuer, Hops: []events.Hop{login},
				Err: &launch.UnreachableError{Method: http.MethodGet, URL: issuer + "/auth?client_id=x", Err: syscall.ECONNREFUSED}},
			"Login URL=ok Auth request=problem Launch=skipped",
			[]string{"got no answer there", "--issuer"},
		},
		{
			"unregistered redirect URI", Launch{Issuer: issuer, Hops: []events.Hop{login}, Auth: badAuth},
			"Login URL=ok Auth request=problem Launch=skipped",
			[]string{`redirect_uri: redirect_uri exactly matches a registered redirect URI, but it was "http://localhost:3000/elsewhere"`, "Send a registered redirect URI."},
		},
		{
			"accepted", Launch{Issuer: issuer, Hops: []events.Hop{login}, Auth: authOK, ReachedTool: true, Title: "Dana Rivera in BIO 101 (my-tool)",
				Outcome: launch.Outcome{Verdict: launch.Accepted, Reason: "Status 200 counts as accepted."}},
			"Login URL=ok Auth request=ok Launch=ok",
			[]string{"GET http://localhost:3000/login answered 302 in 3 ms.", "The redirect URI is registered.", "accepted a valid launch: Dana Rivera in BIO 101 (my-tool)."},
		},
		{
			"accepted with a 5xx warning", Launch{Issuer: issuer, Hops: []events.Hop{login}, Auth: authOK, ReachedTool: true,
				Outcome: launch.Outcome{Verdict: launch.Accepted, Warning: "The tool answered 500."}},
			"Login URL=ok Auth request=ok Launch=warning",
			[]string{"The tool answered 500."},
		},
		{
			"rejected", Launch{Issuer: issuer, Hops: []events.Hop{login, post}, Auth: authOK, ReachedTool: true, Registration: "issuer " + issuer + ", client ID my-tool",
				Outcome: launch.Outcome{Verdict: launch.Rejected, Reason: "The tool answered 401."}},
			"Login URL=ok Auth request=ok Launch=problem",
			[]string{"rejected a valid launch. The tool answered 401. Cookie state was not sent: SameSite=Lax", "client ID my-tool"},
		},
		{
			"unclear", Launch{Issuer: issuer, Hops: []events.Hop{login}, Auth: authOK, ReachedTool: true,
				Outcome: launch.Outcome{Verdict: launch.Inconclusive, Reason: "The accepted marker did not match."}},
			"Login URL=ok Auth request=ok Launch=warning",
			[]string{"could not tell", "markers"},
		},
		{
			"launch URL unreachable", Launch{Issuer: issuer, Hops: []events.Hop{login}, Auth: authOK,
				Err: &launch.UnreachableError{Method: http.MethodPost, URL: "http://localhost:3000/launch", Err: syscall.ECONNRESET}},
			"Login URL=ok Auth request=ok Launch=problem",
			[]string{"could not be posted to the tool", "target_link_uri"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ds := Launches(c.l)
			if got := statuses(ds); got != c.want {
				t.Fatalf("got %s\nwant %s\n%+v", got, c.want, ds)
			}
			var all strings.Builder
			for _, d := range ds {
				all.WriteString(d.Detail + "\n" + d.Fix + "\n")
				if d.Status != OK && d.Status != Skipped && d.Fix == "" {
					t.Errorf("%s is %s but says nothing to do", d.Name, d.Status)
				}
				if d.Status == OK && d.Fix != "" {
					t.Errorf("%s is ok but has a fix: %q", d.Name, d.Fix)
				}
			}
			for _, w := range c.in {
				if !strings.Contains(all.String(), w) {
					t.Errorf("missing %q in:\n%s", w, all.String())
				}
			}
			if Healthy(ds) != !strings.Contains(c.want, "problem") {
				t.Errorf("Healthy = %v for %s", Healthy(ds), c.want)
			}
		})
	}
}

func TestClock(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	at := func(d time.Duration) string { return now.Add(d).Format(http.TimeFormat) }
	for _, c := range []struct {
		date string
		want Status
		in   string
	}{
		{"", Skipped, "no Date header"},
		{"yesterday", Skipped, "not an HTTP date"},
		{at(30 * time.Second), OK, "within a minute"},
		{at(-3 * time.Minute), Warning, "3m0s behind"},
		{at(2 * time.Hour), Problem, "2h0m0s ahead of"},
	} {
		d := Clock(c.date, now)
		if d.Name != NameClock || d.Status != c.want || !strings.Contains(d.Detail, c.in) {
			t.Errorf("Clock(%q) = %+v, want %s mentioning %q", c.date, d, c.want, c.in)
		}
	}
}

func TestKeySet(t *testing.T) {
	k, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	good, err := json.Marshal(keys.Set{Keys: []keys.JWK{k.Public()}})
	if err != nil {
		t.Fatal(err)
	}
	const u = "http://localhost:3000/jwks"
	for _, c := range []struct {
		name   string
		url    string
		status int
		body   string
		err    error
		want   Status
		in     string
	}{
		{"no URL", "", 0, "", nil, Skipped, "no jwks_url"},
		{"unreachable", u, 0, "", &launch.UnreachableError{Method: http.MethodGet, URL: u, Err: syscall.ECONNREFUSED}, Problem, "got no answer"},
		{"other error", u, 0, "", errors.New("too many redirects"), Problem, "too many redirects"},
		{"not found", u, http.StatusNotFound, "", nil, Problem, "answered 404"},
		{"not JSON", u, http.StatusOK, "<html>", nil, Problem, "not a JSON Web Key Set"},
		{"no RSA key", u, http.StatusOK, `{"keys":[{"kty":"EC","kid":"e1"},{"kty":"RSA","n":"AQAB","e":"AQAB"}]}`, nil, Problem, "no usable RSA key"},
		{"good", u, http.StatusOK, string(good), nil, OK, "has 1 RSA key: " + k.ID + "."},
	} {
		d := KeySet(c.url, c.status, []byte(c.body), c.err)
		if d.Name != NameKeySet || d.Status != c.want || !strings.Contains(d.Detail, c.in) {
			t.Errorf("%s: %+v, want %s mentioning %q", c.name, d, c.want, c.in)
		}
	}
}

func TestCertificateProblems(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{x509.HostnameError{Certificate: &x509.Certificate{}, Host: "tool.test"}, "not valid for this host name"},
		{x509.CertificateInvalidError{Cert: &x509.Certificate{}, Reason: x509.Expired}, "expired"},
		{x509.CertificateInvalidError{Cert: &x509.Certificate{}, Reason: x509.NotAuthorizedToSign}, "not valid"},
	} {
		if got, ok := certificateProblem(c.err); !ok || !strings.Contains(got, c.want) {
			t.Errorf("certificateProblem(%T) = %q, %v; want %q", c.err, got, ok, c.want)
		}
	}
	if _, ok := certificateProblem(syscall.ECONNREFUSED); ok {
		t.Error("a refused connection is not a certificate problem")
	}
}
