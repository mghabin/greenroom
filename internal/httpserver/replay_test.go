package httpserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/httpserver"
)

const rolesClaim = "https://purl.imsglobal.org/spec/lti/claim/roles"

// A launch request may set and remove ID token claims; Greenroom signs the
// token with them, and the step says what changed (UI-08).
func TestLaunchWithClaims(t *testing.T) {
	e := start(t, "get")
	body := `{"context": "c1", "user": "learner", "claims": {"email": null, "x_note": "hi", "` + rolesClaim + `": ["http://purl.imsglobal.org/vocab/lis/v2/membership#Instructor"]}}`
	resp, err := http.Post(e.platform+"/api/launches", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var res httpserver.LaunchResult
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil || resp.StatusCode != http.StatusOK || res.Verdict != launch.Accepted {
		t.Fatalf("launch with claims: %d %v %+v", resp.StatusCode, err, res)
	}
	resp.Body.Close()
	ex, _ := e.srv.Exchange(res.Exchange)
	claims := claimsOf(t, ex)
	if _, ok := claims["email"]; ok || claims["x_note"] != "hi" || strs(claims[rolesClaim])[0] != "http://purl.imsglobal.org/vocab/lis/v2/membership#Instructor" {
		t.Errorf("claims: %v", claims)
	}
	for _, st := range ex.Steps {
		if st.Name == "ID token" && !strings.Contains(st.Detail, "Signed by Greenroom with the claims changed: set roles, x_note; removed email.") {
			t.Errorf("the ID token step: %q", st.Detail)
		}
	}

	resp, err = http.Post(e.platform+"/api/launches", "application/json", strings.NewReader(`{"claims": {"": 1}}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("a claim with no name: status %d", resp.StatusCode)
	}
}

// The inspector replays a launch with the claims as edited: headless, with
// the new exchange in the pane, or in a browser tab, once. The token carries
// exactly the edited claims, with a fresh nonce, iat and exp (UI-08).
func TestReplay(t *testing.T) {
	e := start(t, "get")
	first, err := e.srv.RunLaunch(context.Background(), httpserver.LaunchRequest{Context: "c1", User: "learner"})
	if err != nil || first.Verdict != launch.Accepted {
		t.Fatalf("first launch: %v %+v", err, first)
	}
	firstEx, _ := e.srv.Exchange(first.Exchange)
	original := claimsOf(t, firstEx)
	edited := map[string]any{}
	for k, v := range original {
		edited[k] = v
	}
	edited["name"] = "Pat Replayed"
	delete(edited, "email")
	claims, _ := json.Marshal(edited)

	post := func(id string, header map[string]string, f url.Values) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, e.platform+"/exchanges/"+id+"/replay", strings.NewReader(f.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		for k, v := range header {
			req.Header.Set(k, v)
		}
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp, body(t, resp)
	}

	// Headless, through htmx: the new exchange comes back in the pane.
	resp, page := post(first.Exchange, map[string]string{"HX-Request": "true", "HX-Target": "detail"}, url.Values{"claims": {string(claims)}, "mode": {"headless"}})
	pushed := resp.Header.Get("HX-Push-Url")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(pushed, "/exchanges/") || !strings.Contains(page, "Replay of "+first.Exchange) {
		t.Fatalf("headless replay: %d %q\n%s", resp.StatusCode, pushed, page)
	}
	replay, _ := e.srv.Exchange(strings.TrimPrefix(pushed, "/exchanges/"))
	got := claimsOf(t, replay)
	if got["name"] != "Pat Replayed" || got["email"] != nil || got["nonce"] == original["nonce"] || got["sub"] != original["sub"] {
		t.Errorf("replayed claims: %v", got)
	}
	for _, st := range replay.Steps {
		if st.Name == "ID token" && !strings.Contains(st.Detail, "changed name; removed email") {
			t.Errorf("the replay's ID token step: %q", st.Detail)
		}
		if st.Name == "Tool response" && !st.OK {
			t.Errorf("the tool did not accept the replay: %+v", st)
		}
	}

	// In a tab: a page sends the browser on to /launch, which makes the
	// replay once. Not a redirect: the inspector's form-action 'self' would
	// stop the form's redirects at the tool.
	resp, page = post(first.Exchange, nil, url.Values{"claims": {string(claims)}, "mode": {"tab"}})
	m := regexp.MustCompile(`<meta http-equiv="refresh" content="0; url=(/launch\?replay=rp_[0-9a-f]+)"`).FindStringSubmatch(page)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Location") != "" || m == nil {
		t.Fatalf("tab replay: %d %q\n%s", resp.StatusCode, resp.Header.Get("Location"), page)
	}
	where := m[1]
	if !strings.Contains(page, `<a href="`+where+`">`) {
		t.Errorf("the tab replay's page has no link to %s:\n%s", where, page)
	}
	before := len(e.srv.Exchanges())
	if resp, _ := e.browse(t, where); resp.StatusCode != http.StatusOK {
		t.Errorf("the tab's launch: status %d", resp.StatusCode)
	}
	list := e.srv.Exchanges()
	if len(list) != before+1 || claimsOf(t, list[0])["name"] != "Pat Replayed" || !strings.HasPrefix(list[0].Title, "Replay of "+first.Exchange) {
		t.Errorf("the tab's replay: %+v", list[0])
	}
	if resp, _ := e.browse(t, where); resp.StatusCode != http.StatusNotFound {
		t.Errorf("a replay used twice: status %d", resp.StatusCode)
	}

	// What cannot be replayed.
	for name, c := range map[string]struct {
		id     string
		claims string
		status int
	}{
		"not JSON":         {first.Exchange, "{nope", http.StatusBadRequest},
		"not an object":    {first.Exchange, "[1]", http.StatusBadRequest},
		"no such exchange": {"ex_missing", string(claims), http.StatusNotFound},
	} {
		if resp, _ := post(c.id, nil, url.Values{"claims": {c.claims}}); resp.StatusCode != c.status {
			t.Errorf("%s: status %d, want %d", name, resp.StatusCode, c.status)
		}
	}
	if resp, _ := post(first.Exchange, map[string]string{"Sec-Fetch-Site": "cross-site"}, url.Values{"claims": {string(claims)}}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a cross-site replay: status %d", resp.StatusCode)
	}
}
