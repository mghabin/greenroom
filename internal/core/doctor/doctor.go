// Package doctor judges the setup between Greenroom and a tool: whether
// the tool's login URL answers and sends a valid authentication request to
// Greenroom, whether it accepts a valid launch, whether its clock agrees
// with Greenroom's, and whether its key set can be fetched. Each judgement
// comes with what to do about it.
//
// The functions here only judge what was observed; the platform makes the
// launch and the requests (DESIGN section 10).
package doctor

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/core/launch"
)

// Status is how one part of the setup is doing.
type Status string

// The statuses. Only a problem fails doctor; a warning works for now.
const (
	OK      Status = "ok"
	Warning Status = "warning"
	Problem Status = "problem"
	// Skipped means the part could not be judged, usually because an
	// earlier part failed.
	Skipped Status = "skipped"
)

// Diagnosis is the judgement of one part of the setup.
type Diagnosis struct {
	// Name is the part, such as "Login URL".
	Name   string `json:"name"`
	Status Status `json:"status"`
	// Detail says what Greenroom found.
	Detail string `json:"detail"`
	// Fix says what to do; empty when the status is ok.
	Fix string `json:"fix,omitempty"`
}

// Healthy reports whether no diagnosis is a problem.
func Healthy(ds []Diagnosis) bool {
	for _, d := range ds {
		if d.Status == Problem {
			return false
		}
	}
	return true
}

// Names of the parts, in the order doctor checks them.
const (
	NameScenario  = "Scenario"
	NameGreenroom = "Greenroom"
	NameLogin     = "Login URL"
	NameAuth      = "Auth request"
	NameLaunch    = "Launch"
	NameClock     = "Clock"
	NameKeySet    = "Key set"
)

// Launch is what doctor saw of one valid launch.
type Launch struct {
	// Issuer is Greenroom's issuer, to tell its URLs from the tool's.
	Issuer string
	// Registration sums up what the tool must have registered, such as
	// "issuer http://localhost:7357, client ID my-tool, …", for fixes.
	Registration string
	// Hops are the requests the headless browser made, in order.
	Hops []events.Hop
	// Err is what stopped the launch, if anything did.
	Err error
	// Auth is the authentication request step, if the tool sent one.
	Auth *events.Step
	// Title says who launched where, such as "Dana Rivera in BIO 101 (my-tool)".
	Title string
	// ReachedTool is true when the ID token was posted to the tool.
	ReachedTool bool
	Outcome     launch.Outcome
}

// Launches judges the login URL, the authentication request and the launch.
// A part after a problem is skipped, so one cause is reported once.
func Launches(l Launch) []Diagnosis {
	login, auth, lnch := Diagnosis{Name: NameLogin}, Diagnosis{Name: NameAuth}, Diagnosis{Name: NameLaunch}
	notReached := func(d *Diagnosis) {
		d.Status, d.Detail, d.Fix = Skipped, "Not reached: fix the problem above first.", ""
	}

	var ue *launch.UnreachableError
	unreachable := errors.As(l.Err, &ue)
	switch {
	case unreachable && len(l.Hops) == 0:
		login.Status, login.Detail, login.Fix = Problem, unreachableDetail(ue), unreachableFix(ue,
			"Start your tool, or correct login_url in the scenario or with --tool-login-url.")
		notReached(&auth)
		notReached(&lnch)
		return []Diagnosis{login, auth, lnch}
	case len(l.Hops) == 0:
		login.Status, login.Detail = Problem, "The launch did not start: "+errText(l.Err)
		login.Fix = "Run greenroom up and start the launch from the inspector to see what went wrong."
		notReached(&auth)
		notReached(&lnch)
		return []Diagnosis{login, auth, lnch}
	}

	first := l.Hops[0]
	login.Status = OK
	login.Detail = fmt.Sprintf("%s %s answered %d in %s.", first.Method, shortURL(first.URL), first.Status, millis(first.Millis))

	switch {
	case l.Auth == nil && unreachable && sameOrigin(ue.URL, l.Issuer):
		auth.Status, auth.Detail = Problem, "The tool sent the browser to Greenroom, but it got no answer there: "+unreachableDetail(ue)
		auth.Fix = "Greenroom's issuer must be an address this machine reaches. Check --issuer, or the issuer in the scenario."
	case l.Auth == nil:
		if first.Status >= 400 {
			login.Status = Problem
			login.Fix = "login_url must be your tool's OIDC login initiation endpoint: it answers by sending the browser to Greenroom's auth URL."
		}
		last := l.Hops[len(l.Hops)-1]
		auth.Status = Problem
		auth.Detail = fmt.Sprintf("The tool did not send the browser to Greenroom's auth URL, %s/auth. The browser stopped at %s %s, which answered %d.",
			l.Issuer, last.Method, shortURL(last.URL), last.Status)
		auth.Fix = "After the login initiation, redirect the browser to the auth URL you registered for Greenroom, with scope, response_type, client_id, redirect_uri, login_hint, state and nonce."
		if login.Status == Problem {
			notReached(&auth)
		}
	case !l.Auth.OK:
		auth.Status, auth.Detail, auth.Fix = Problem, l.Auth.Detail, ""
		for _, c := range l.Auth.Checks {
			if !c.OK {
				auth.Detail = fmt.Sprintf("%s: %s, but it was %q (want %s).", c.Param, c.Rule, c.Got, c.Want)
				auth.Fix = c.Fix
				break
			}
		}
	default:
		auth.Status = OK
		auth.Detail = l.Auth.Detail + " The redirect URI is registered."
	}
	if auth.Status != OK {
		notReached(&lnch)
		return []Diagnosis{login, auth, lnch}
	}

	switch {
	case unreachable:
		lnch.Status, lnch.Detail = Problem, "The ID token could not be posted to the tool: "+unreachableDetail(ue)
		lnch.Fix = unreachableFix(ue, "Check target_link_uri and redirect_uris in the scenario, and that the tool serves them.")
	case !l.ReachedTool:
		lnch.Status, lnch.Detail = Problem, "The ID token never reached the tool. "+l.Outcome.Reason
		lnch.Fix = "Run greenroom up and start the launch from the inspector to see each step."
	case l.Outcome.Verdict == launch.Accepted:
		lnch.Status, lnch.Detail = OK, "The tool accepted a valid launch: "+l.Title+"."
	case l.Outcome.Verdict == launch.Rejected:
		lnch.Status, lnch.Detail = Problem, "The tool rejected a valid launch. "+l.Outcome.Reason+cookieNotes(l.Hops)
		lnch.Fix = "Make the tool's registration match Greenroom's: " + l.Registration + ". The inspector (greenroom up) shows each step of the exchange."
	default:
		lnch.Status, lnch.Detail = Warning, "Greenroom could not tell whether the tool accepted the launch. "+l.Outcome.Reason+cookieNotes(l.Hops)
		lnch.Fix = "Add markers for the tool to the scenario, such as accepted: { status: 200, body_contains: 'data-greenroom=\"launched\"' }."
	}
	if l.Outcome.Warning != "" && lnch.Status == OK {
		lnch.Status, lnch.Fix = Warning, l.Outcome.Warning
	}
	return []Diagnosis{login, auth, lnch}
}

// Clock compares the tool's clock, from the Date header of its response,
// with Greenroom's. ID tokens are valid for five minutes, so a tool more
// than a few minutes off sees them as expired or not yet valid.
func Clock(date string, now time.Time) Diagnosis {
	d := Diagnosis{Name: NameClock}
	if date == "" {
		d.Status, d.Detail = Skipped, "The tool's response had no Date header, so its clock is unknown."
		return d
	}
	at, err := http.ParseTime(date)
	if err != nil {
		d.Status, d.Detail = Skipped, fmt.Sprintf("The tool's Date header, %q, is not an HTTP date.", date)
		return d
	}
	skew := at.Sub(now)
	abs := skew.Abs()
	how := "ahead of"
	if skew < 0 {
		how = "behind"
	}
	const fix = "Synchronise the clocks of both machines with NTP. If you froze Greenroom's clock with --clock, choose a time near the tool's."
	switch {
	case abs <= time.Minute:
		d.Status, d.Detail = OK, "The tool's clock agrees with Greenroom's to within a minute."
	case abs <= 4*time.Minute:
		d.Status, d.Fix = Warning, fix
		d.Detail = fmt.Sprintf("The tool's clock is %s %s Greenroom's. ID tokens are valid for 5 minutes, which leaves little room.", abs.Round(time.Second), how)
	default:
		d.Status, d.Fix = Problem, fix
		d.Detail = fmt.Sprintf("The tool's clock is %s %s Greenroom's, so ID tokens look expired or not yet valid to it.", abs.Round(time.Second), how)
	}
	return d
}

// KeySet judges a fetch of the tool's JSON Web Key Set from rawURL: the
// status and body it got, or the error. Without a URL there is nothing to
// fetch; Greenroom needs the tool's keys only for services.
func KeySet(rawURL string, status int, body []byte, err error) Diagnosis {
	d := Diagnosis{Name: NameKeySet}
	const fix = "Serve your tool's public keys as a JSON Web Key Set at jwks_url, each RSA key with a kid."
	switch {
	case rawURL == "":
		d.Status, d.Detail = Skipped, "The scenario sets no jwks_url. Greenroom needs the tool's keys only for services, such as grades and rosters."
		return d
	case err != nil:
		var ue *launch.UnreachableError
		if errors.As(err, &ue) {
			d.Status, d.Detail, d.Fix = Problem, unreachableDetail(ue), unreachableFix(ue, fix)
			return d
		}
		d.Status, d.Detail, d.Fix = Problem, fmt.Sprintf("GET %s failed: %v.", rawURL, err), fix
		return d
	case status != http.StatusOK:
		d.Status, d.Detail, d.Fix = Problem, fmt.Sprintf("GET %s answered %d.", rawURL, status), fix
		return d
	}
	var set keys.Set
	if err := json.Unmarshal(body, &set); err != nil {
		d.Status, d.Detail, d.Fix = Problem, fmt.Sprintf("%s is not a JSON Web Key Set: %v.", rawURL, err), fix
		return d
	}
	var kids []string
	for _, k := range set.Keys {
		if k.Kty != "RSA" || k.Kid == "" {
			continue
		}
		if _, err := k.RSA(); err == nil {
			kids = append(kids, k.Kid)
		}
	}
	if len(kids) == 0 {
		d.Status, d.Detail, d.Fix = Problem, fmt.Sprintf("%s has no usable RSA key with a kid.", rawURL), fix
		return d
	}
	noun := "keys"
	if len(kids) == 1 {
		noun = "key"
	}
	d.Status, d.Detail = OK, fmt.Sprintf("%s has %d RSA %s: %s.", rawURL, len(kids), noun, strings.Join(kids, ", "))
	return d
}

// unreachableDetail says which request got no answer, and why.
func unreachableDetail(ue *launch.UnreachableError) string {
	if hint, ok := certificateProblem(ue.Err); ok {
		return fmt.Sprintf("%s %s: %s.", ue.Method, shortURL(ue.URL), hint)
	}
	return fmt.Sprintf("%s %s got no answer: %v.", ue.Method, shortURL(ue.URL), ue.Err)
}

// unreachableFix is fix, unless the trouble is a certificate.
func unreachableFix(ue *launch.UnreachableError, fix string) string {
	if _, ok := certificateProblem(ue.Err); ok {
		return "Use a certificate this machine trusts, for the right host name, and not expired. For local HTTPS, mkcert's local CA works; or use http://localhost."
	}
	return fix
}

// certificateProblem names what is wrong with a server's certificate, if
// that is why a request failed.
func certificateProblem(err error) (string, bool) {
	var (
		unknown  x509.UnknownAuthorityError
		host     x509.HostnameError
		invalid  x509.CertificateInvalidError
		verified *tls.CertificateVerificationError
	)
	switch {
	case errors.As(err, &unknown):
		return "the certificate is signed by an authority this machine does not trust", true
	case errors.As(err, &host):
		return "the certificate is not valid for this host name: " + host.Error(), true
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return "the certificate has expired or is not yet valid: " + invalid.Error(), true
	case errors.As(err, &invalid):
		return "the certificate is not valid: " + invalid.Error(), true
	case errors.As(err, &verified):
		return "the certificate could not be verified: " + verified.Error(), true
	}
	return "", false
}

// cookieNotes adds the headless browser's notes about cookies it held back,
// which explain many rejected launches.
func cookieNotes(hops []events.Hop) string {
	var b strings.Builder
	for _, h := range hops {
		for _, n := range h.Notes {
			fmt.Fprintf(&b, " Cookie %s was %s.", n.Cookie, strings.TrimSuffix(n.Message, "."))
		}
	}
	return b.String()
}

// shortURL drops the query, which holds long launch parameters.
func shortURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.RawQuery, u.Fragment = "", ""
	return u.String()
}

func sameOrigin(a, b string) bool {
	ua, err1 := url.Parse(a)
	ub, err2 := url.Parse(b)
	return err1 == nil && err2 == nil && strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Host, ub.Host)
}

func millis(ms float64) string {
	if ms < 1 {
		return "under 1 ms"
	}
	return fmt.Sprintf("%.0f ms", ms)
}

func errText(err error) string {
	if err == nil {
		return "no request was made."
	}
	return err.Error() + "."
}
