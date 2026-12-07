package inspector

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"io/fs"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/a-h/templ"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/lti"
	"github.com/mghabin/greenroom/internal/core/scenario"
)

func render(t *testing.T, c templ.Component) string {
	t.Helper()
	var b bytes.Buffer
	if err := c.Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func sampleExchange() events.Exchange {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	return events.Exchange{
		ID: "ex_1", Kind: "LtiResourceLinkRequest", Title: "Noor Haddad in BIO 101 (my-tool)", Started: at,
		Steps: []events.Step{
			{At: at, Name: "Authentication request", OK: false, Detail: "Failed: nonce is present.",
				Request: &events.Message{Method: "GET", URL: "http://localhost:7357/auth", Params: map[string][]string{"nonce": {""}, "state": {"<s>"}}},
				Checks:  []events.Check{{Param: "nonce", Rule: "nonce is present", Want: "a fresh random value", Fix: "Generate a random nonce."}}},
			{At: at, Name: "ID token", OK: true,
				Token: &events.Token{Compact: "aaa.bbb.ccc", Header: map[string]any{"alg": "RS256", "kid": "k1"},
					Claims: map[string]any{"exp": float64(1796115600), lti.ClaimPrefix + "roles": []any{"http://purl.imsglobal.org/vocab/lis/v2/membership#Learner"}}}},
			{At: at, Name: "Tool response", OK: false, Detail: "Rejected. The tool answered 401.",
				Browser: []events.Hop{{Method: "POST", URL: "http://127.0.0.1:3000/launch", Via: "form", CrossSite: true, Status: 401,
					Notes: []events.CookieNote{{Cookie: "state", Message: "not sent: SameSite=Lax"}}}}},
		},
	}
}

func TestExchangeView(t *testing.T) {
	out := render(t, ExchangeView(sampleExchange()))
	for _, want := range []string{
		`data-exchange-detail="ex_1"`, "Noor Haddad in BIO 101 (my-tool)", "✗ Failed",
		"nonce is present", "Generate a random nonce.", "&lt;s&gt;", // checks, fix, escaped params
		"roles", "https://www.imsglobal.org/spec/lti/v1p3/#roles-claim", "membership#Learner", // claims with spec links
		"RS256", "2026-", // header and a readable exp
		"cross-site", "SameSite=Lax", "/api/exchanges/ex_1",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("exchange view lacks %q", want)
		}
	}
	if strings.Contains(out, "<s>") {
		t.Error("a parameter value was not escaped")
	}
}

func shell() Shell {
	return Shell{
		Title: "Launches", Version: "test", Platform: "Test School", Section: SectionLaunches,
		Nav: []NavItem{
			{Section: SectionLaunches, Label: "Launches", Href: "/", Key: "l"}, {Section: SectionRoster, Label: "Roster", Href: "/roster/c1", Key: "r"},
			{Section: SectionKeys, Label: "Keys", Href: "/keys", Key: "k"}, {Section: SectionScenario, Label: "Scenario", Href: "/scenario", Key: "c"},
		},
		Timeline: []events.Exchange{sampleExchange()},
		Palette:  []PaletteItem{{Label: "SEC-10 rejects a replayed nonce", Group: "Check", Href: "/tests/SEC-10"}},
	}
}

func home() Home {
	return Home{
		Platform: "Test School", Tool: "t1",
		Courses: []Course{{ID: "c1", Title: "Course One", RosterHref: "/roster/c1", Links: []CourseLink{{
			ID: "l1", Title: "Week 1",
			Launches: []Launch{{Name: "Pat Learner", Roles: "Learner", BrowserHref: "/launch?context=c1&user=learner", Tool: "t1", Context: "c1", User: "learner", Link: "l1"}},
		}}}},
		Regs: []Registration{{Tool: "t1", Issuer: "http://localhost:7357", ClientID: "client-1", DeploymentIDs: []string{"dep-1"}}},
	}
}

func TestPage(t *testing.T) {
	out := render(t, Page(shell(), HomeView(home())))
	for _, want := range []string{
		"<!doctype html>", "<title>Launches · Greenroom</title>", `aria-current="page"`,
		`integrity="` + HTMXIntegrity + `"`, `id="timeline"`, `hx-trigger="gr:exchange from:body, gr:filter delay:120ms"`,
		"Open in a tab as Pat Learner", `src="/assets/app.js"`, `hx-post="/launches/run"`, `name="user" value="learner"`, "client-1",
	} {
		if !strings.Contains(strings.ToLower(out), strings.ToLower(want)) {
			t.Errorf("page lacks %q", want)
		}
	}
	// UI-11: nothing is loaded from another origin.
	if m := regexp.MustCompile(`(?i)<(script|link|img|iframe)[^>]+(src|href)="(https?:)?//`).FindString(out); m != "" {
		t.Errorf("page loads an outside resource: %s", m)
	}
}

func TestFragment(t *testing.T) {
	out := render(t, Fragment(shell(), KeysView(Keys{Kid: "k1", Alg: "RS256", JWKSURL: "http://localhost:7357/.well-known/jwks.json", JWK: "{}"})))
	if strings.Contains(out, "<html") || !strings.Contains(out, `hx-swap-oob="true"`) || !strings.Contains(out, "k1") {
		t.Fatalf("fragment: %s", out)
	}
}

func TestOtherViews(t *testing.T) {
	sc := scenario.Demo()
	withBaseline := *sc
	withBaseline.Baseline = []scenario.BaselineEntry{{Check: "SEC-10", Tool: "my-tool", Reason: "The nonce store ships in March.", Until: "2027-03-31"}}
	withBaseline.Options = map[string]any{"token-lifetime": "30s"}
	checks := map[string]struct {
		c    templ.Component
		want []string
	}{
		"scenario": {ScenarioPage(ScenarioView{Source: "demo", Issuer: "http://localhost:7357", Scenario: sc}), []string{"Greenroom Academy", "my-tool", "bio-101", "Dana Rivera"}},
		"baseline": {ScenarioPage(ScenarioView{Source: "s.yaml", Issuer: "http://localhost:7357", Scenario: &withBaseline}), []string{
			"<h2>Baseline</h2>", `href="/tests/SEC-10?tool=my-tool"`, "2027-03-31", "The nonce store ships in March.", "token-lifetime",
		}},
		"roster": {RosterView(Roster{Course: Course{Title: "Course One"}, Members: []Member{{ID: "u1", Name: "Pat", Roles: []string{"Learner"},
			RoleURIs: []string{"http://purl.imsglobal.org/vocab/lis/v2/membership#Learner"}}}}), []string{"Roster: Course One", "membership#Learner"}},
		"error":     {LaunchError("Stopped", events.Check{Param: "nonce", Rule: "nonce is present", Fix: "Send one."}), []string{"Stopped", "nonce", "Send one.", "<em>nothing</em>"}},
		"autopost":  {AutoPost("http://localhost:3000/launch", []Field{{"id_token", "a.b.c"}}, "n0nce"), []string{`action="http://localhost:3000/launch"`, `name="id_token" value="a.b.c"`, `nonce="n0nce"`, "submit()"}},
		"not found": {NotFound("No exchange ex_9."), []string{"No exchange ex_9."}},
		"keys": {KeysView(Keys{
			Kid: "k2", Alg: "RS256", JWKSURL: "http://localhost:7357/.well-known/jwks.json", JWK: "{}", DefaultKeep: "5m0s",
			Retiring: []RetiringKey{{Kid: "k1", Until: time.Date(2026, 12, 6, 9, 5, 0, 0, time.UTC)}},
		}), []string{"<code>k2</code>", "<h2>Retiring</h2>", "k1", "09:05:00 UTC", `hx-post="/keys/rotate"`, `<option value="5m0s" selected>`, `<option value="0s">`}},
		"timeline": {Timeline(nil, false), []string{"No exchanges yet"}},
		"filtered": {Timeline(nil, true), []string{"No exchange matches.", `hx-include="#timeline-search, #timeline-failures"`, `hx-sync="this:replace"`}},
	}
	for name, c := range checks {
		out := render(t, c.c)
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("%s lacks %q", name, w)
			}
		}
	}
}

// TestVendoredAssets checks that the embedded htmx is the published release
// (SAFE-07) and that the JavaScript budget holds (PERF-05).
func TestVendoredAssets(t *testing.T) {
	a := Assets()
	// Every vendored file comes with its project's licence (LGL-04).
	for _, v := range Vendored {
		for _, p := range []string{v.File, v.License} {
			if b, err := fs.ReadFile(a, p); err != nil || len(b) == 0 {
				t.Errorf("%s %s: %s is missing or empty (%v); run scripts/vendor-assets.sh", v.Name, v.Version, p, err)
			}
		}
	}
	b, err := fs.ReadFile(a, "vendor/htmx.min.js")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha512.Sum384(b)
	if got := "sha384-" + base64.StdEncoding.EncodeToString(sum[:]); got != HTMXIntegrity {
		t.Fatalf("vendored htmx is %s, want %s; run scripts/vendor-assets.sh", got, HTMXIntegrity)
	}
	total := 0
	err = fs.WalkDir(a, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(a, p)
		if err != nil {
			return err
		}
		if strings.HasSuffix(p, ".js") {
			total += len(data)
		}
		if !strings.HasPrefix(p, "vendor/") && regexp.MustCompile(`(?i)(url\(|import |fetch\(|src=)["']?https?://`).Match(data) {
			t.Errorf("%s refers to an outside resource", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if total > 150<<10 { // about 50 KB gzipped
		t.Errorf("JavaScript is %d bytes uncompressed", total)
	}
}
