package launch

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func setCookies(lines ...string) *http.Response {
	h := http.Header{}
	for _, l := range lines {
		h.Add("Set-Cookie", l)
	}
	return &http.Response{Header: h}
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func names(cs []*http.Cookie) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Name
	}
	return out
}

func TestSite(t *testing.T) {
	cases := map[string]string{
		"https://app.example.com:8443/x": "https://example.com",
		"https://a.b.example.co.uk/":     "https://example.co.uk",
		"http://localhost:3000/login":    "http://localhost",
		"http://127.0.0.1:7357/":         "http://127.0.0.1",
		"http://[::1]:7357/":             "http://::1",
		"http://example.com/":            "http://example.com",
		"https://Tool.Example.COM./":     "https://example.com",
	}
	for raw, want := range cases {
		if got := Site(mustURL(t, raw)); got != want {
			t.Errorf("Site(%s) = %s, want %s", raw, got, want)
		}
	}
	if Site(mustURL(t, "http://example.com/")) == Site(mustURL(t, "https://example.com/")) {
		t.Error("http and https must be different sites")
	}
}

func TestJarSameSite(t *testing.T) {
	clk := &clock{time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)}
	j := NewJar(clk.now)
	tool := mustURL(t, "http://localhost:3000/login")
	notes := j.Store(tool, setCookies(
		"lax=1; Path=/; SameSite=Lax",
		"strict=1; Path=/; SameSite=Strict",
		"none=1; Path=/; SameSite=None; Secure",
		"unset=1; Path=/",
	))
	if len(notes) != 0 {
		t.Fatalf("unexpected notes: %v", notes)
	}
	launchURL := mustURL(t, "http://localhost:3000/launch")

	sameSitePost, held := j.For(Request{URL: launchURL, Method: http.MethodPost, TopLevel: true})
	if got := names(sameSitePost); len(got) != 4 || len(held) != 0 {
		t.Fatalf("same-site POST: sent %v, held %v", got, held)
	}

	get, _ := j.For(Request{URL: launchURL, Method: http.MethodGet, CrossSite: true, TopLevel: true})
	if got := names(get); slices.Contains(got, "strict") || len(got) != 3 {
		t.Fatalf("cross-site GET navigation sent %v, want lax, none and unset", got)
	}

	post, held := j.For(Request{URL: launchURL, Method: http.MethodPost, CrossSite: true, TopLevel: true})
	if got := names(post); !slices.Equal(sortedCopy(got), []string{"none", "unset"}) {
		t.Fatalf("fresh cross-site POST sent %v, want none and unset (Lax allowing unsafe)", got)
	}
	if len(held) != 2 || held[0].Cookie != "lax" || !strings.Contains(held[0].Message, "SameSite=None; Secure") {
		t.Fatalf("held notes: %v", held)
	}

	clk.t = clk.t.Add(3 * time.Minute)
	post, held = j.For(Request{URL: launchURL, Method: http.MethodPost, CrossSite: true, TopLevel: true})
	if got := names(post); !slices.Equal(got, []string{"none"}) {
		t.Fatalf("cross-site POST after 3 minutes sent %v, want only none", got)
	}
	if !slices.ContainsFunc(held, func(n Note) bool {
		return n.Cookie == "unset" && strings.Contains(n.Message, "no SameSite attribute")
	}) {
		t.Fatalf("no note about the unset cookie: %v", held)
	}

	sub, _ := j.For(Request{URL: launchURL, Method: http.MethodGet, CrossSite: true})
	if got := names(sub); !slices.Equal(got, []string{"none"}) {
		t.Fatalf("cross-site subresource sent %v, want only none", got)
	}
}

func sortedCopy(s []string) []string {
	c := slices.Clone(s)
	slices.Sort(c)
	return c
}

func TestJarRefusals(t *testing.T) {
	j := NewJar(nil)
	cases := map[string]struct {
		url, line, want string
	}{
		"None without Secure": {"http://localhost/", "a=1; SameSite=None", "SameSite=None requires Secure"},
		"Secure over http":    {"http://tool.example.com/", "a=1; Secure", "plain http"},
		"public suffix":       {"https://tool.example.co.uk/", "a=1; Domain=co.uk", "public suffix"},
		"other domain":        {"https://tool.example.com/", "a=1; Domain=other.com", "does not match"},
		"domain on IP":        {"http://127.0.0.1/", "a=1; Domain=127.0.0.1.example", "IP address"},
		"__Host- with Domain": {"https://tool.example.com/", "__Host-a=1; Secure; Path=/; Domain=example.com", "__Host-"},
		"__Secure- no Secure": {"https://tool.example.com/", "__Secure-a=1", "__Secure-"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			notes := j.Store(mustURL(t, c.url), setCookies(c.line))
			if len(notes) != 1 || !strings.Contains(notes[0].Message, c.want) || !strings.HasPrefix(notes[0].Message, "refused") {
				t.Fatalf("notes %v, want one refusal mentioning %q", notes, c.want)
			}
		})
	}
}

func TestJarScopeAndExpiry(t *testing.T) {
	clk := &clock{time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)}
	j := NewJar(clk.now)
	j.Store(mustURL(t, "https://app.example.com/lti/login"), setCookies(
		"hostonly=1", // default path /lti, host-only
		"dom=1; Domain=example.com; Path=/",
		"deep=1; Path=/lti/launch",
		"short=1; Path=/; Max-Age=60",
		"sec=1; Path=/; Secure",
	))
	get := func(raw string) []string {
		cs, _ := j.For(Request{URL: mustURL(t, raw), Method: http.MethodGet, TopLevel: true})
		return names(cs)
	}
	if got := get("https://app.example.com/lti/launch"); !slices.Equal(got, []string{"deep", "hostonly", "dom", "short", "sec"}) {
		t.Fatalf("app /lti/launch: %v (want most specific path first, then creation order)", got)
	}
	if got := get("https://www.example.com/lti/x"); !slices.Equal(got, []string{"dom"}) {
		t.Fatalf("sibling host: %v (only the Domain cookie; the others are host-only)", got)
	}
	if got := get("https://app.example.com/ltix"); slices.Contains(got, "hostonly") {
		t.Fatalf("path /lti must not match /ltix: %v", got)
	}
	if got := get("http://app.example.com/"); slices.Contains(got, "sec") {
		t.Fatalf("Secure cookie sent over http: %v", got)
	}
	clk.t = clk.t.Add(2 * time.Minute)
	if got := get("https://app.example.com/"); slices.Contains(got, "short") {
		t.Fatalf("expired cookie sent: %v", got)
	}
	j.Store(mustURL(t, "https://app.example.com/"), setCookies("dom=; Domain=example.com; Path=/; Max-Age=0"))
	if got := get("https://app.example.com/"); slices.Contains(got, "dom") {
		t.Fatalf("deleted cookie sent: %v", got)
	}
}
