package launch

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mghabin/greenroom/internal/core/scenario"
)

func TestClassify(t *testing.T) {
	launched := &scenario.Markers{Accepted: &scenario.Marker{Status: 200, BodyContains: `data-greenroom="launched"`}}
	both := &scenario.Markers{
		Accepted: &scenario.Marker{BodyContains: "Welcome"},
		Rejected: &scenario.Marker{BodyRegex: `(?i)session (expired|invalid)`},
	}
	header := &scenario.Markers{Accepted: &scenario.Marker{Header: "X-Launch: ok"}}
	redirect := &scenario.Markers{Accepted: &scenario.Marker{RedirectTo: "http://localhost:3000/app"}}
	html := http.Header{"Content-Type": {"text/html"}}

	cases := []struct {
		name    string
		markers *scenario.Markers
		resp    Response
		want    Verdict
		reason  string
	}{
		{"no markers, 200", nil, Response{Status: 200}, Accepted, "no markers"},
		{"no markers, 401", nil, Response{Status: 401}, Rejected, "401"},
		{"no markers, 302 at the end", nil, Response{Status: 302}, Inconclusive, "neither"},
		{"marker matches", launched, Response{Status: 200, Body: []byte(`<main data-greenroom="launched">`)}, Accepted, "accepted marker matched"},
		{"200 error page", launched, Response{Status: 200, Body: []byte("Something went wrong")}, Inconclusive, "did not match"},
		{"marker set, 403", launched, Response{Status: 403}, Rejected, "403"},
		{"rejected marker", both, Response{Status: 200, Body: []byte("Your session expired")}, Rejected, "rejected marker matched"},
		{"both match", both, Response{Status: 200, Body: []byte("Welcome! Session invalid")}, Inconclusive, "Both"},
		{"header marker", header, Response{Status: 200, Header: http.Header{"X-Launch": {"ok; v=1"}}}, Accepted, "header X-Launch"},
		{"header missing", header, Response{Status: 200, Header: html}, Inconclusive, "no X-Launch header"},
		{"redirect marker", redirect, Response{Status: 200, Redirects: []string{"http://localhost:3000/app/home"}}, Accepted, "redirected"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := Classify(c.markers, c.resp)
			if o.Verdict != c.want || !strings.Contains(o.Reason, c.reason) {
				t.Fatalf("got %s: %s; want %s mentioning %q", o.Verdict, o.Reason, c.want, c.reason)
			}
		})
	}

	o := Classify(nil, Response{Status: 500})
	if o.Verdict != Rejected || o.Warning == "" {
		t.Fatalf("500 must be rejected with a warning: %+v", o)
	}
}

func TestEvidence(t *testing.T) {
	body := strings.Repeat("a", EvidenceBodyLimit-1) + "é and more"
	o := Classify(nil, Response{
		URL: "http://localhost:3000/launch", Status: 200, Body: []byte(body),
		Header: http.Header{"Set-Cookie": {"session=secret"}, "Content-Type": {"text/html"}},
	})
	e := o.Evidence
	if !e.Truncated || len(e.Body) != EvidenceBodyLimit-1 || !strings.HasSuffix(e.Body, "a") {
		t.Fatalf("body cut badly: truncated %v, %d bytes, ends %q", e.Truncated, len(e.Body), e.Body[len(e.Body)-3:])
	}
	if _, ok := e.Header["Set-Cookie"]; ok || e.Header["Content-Type"] != "text/html" {
		t.Fatalf("headers: %v", e.Header)
	}
}
