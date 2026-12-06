package httpserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/httpserver"
)

// jwksKids returns the kids the platform's key set publishes, in order.
func jwksKids(t *testing.T, e *env) []string {
	t.Helper()
	resp, err := http.Get(e.platform + "/.well-known/jwks.json")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var set keys.Set
	if err := json.NewDecoder(resp.Body).Decode(&set); err != nil {
		t.Fatal(err)
	}
	var kids []string
	for _, k := range set.Keys {
		kids = append(kids, k.Kid)
	}
	return kids
}

// exchange fetches one exchange through the API.
func exchange(t *testing.T, e *env, id string) events.Exchange {
	t.Helper()
	resp, err := http.Get(e.platform + "/api/exchanges/" + url.PathEscape(id))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var ex events.Exchange
	if err := json.NewDecoder(resp.Body).Decode(&ex); err != nil {
		t.Fatal(err)
	}
	return ex
}

// A rotation signs with a new key at once, the key set keeps publishing the
// replaced key for as long as asked, and the event log records it (KEY-02).
func TestRotateKey(t *testing.T) {
	e := start(t, "get")
	first := jwksKids(t, e)
	if len(first) != 1 {
		t.Fatalf("before any rotation the key set has %v", first)
	}

	rot, err := e.srv.RotateKey(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if rot.Replaced != first[0] || rot.Kid == first[0] || time.Until(rot.PublishedUntil) <= 0 {
		t.Fatalf("rotation: %+v", rot)
	}
	if got := jwksKids(t, e); !slices.Equal(got, []string{rot.Kid, first[0]}) {
		t.Errorf("after the rotation the key set has %v, want the new key, then the replaced one", got)
	}
	ex := exchange(t, e, rot.Exchange)
	if ex.Kind != "KeyRotation" || len(ex.Steps) != 1 || ex.Steps[0].Name != "Rotated" || !strings.Contains(ex.Steps[0].Facts[0].Value, rot.Kid) {
		t.Errorf("the rotation's exchange: %+v", ex)
	}

	// The next launch is signed with the new key, and the tool, which fetches
	// the key set for each launch, accepts it.
	res, err := e.srv.RunLaunch(context.Background(), httpserver.LaunchRequest{Context: "c1", User: "learner"})
	if err != nil || res.Verdict != launch.Accepted {
		t.Fatalf("launch after the rotation: %v %+v", err, res)
	}
	var kid any
	for _, st := range exchange(t, e, res.Exchange).Steps {
		if st.Token != nil {
			kid = st.Token.Header["kid"]
		}
	}
	if kid != rot.Kid {
		t.Errorf("the launch was signed with kid %v, want %s", kid, rot.Kid)
	}

	// Through the API, with keep 0s: the key it replaces leaves at once, and
	// the first key stays until its own time.
	resp, err := http.Post(e.platform+"/api/keys/rotate", "application/json", strings.NewReader(`{"keep": "0s"}`))
	if err != nil {
		t.Fatal(err)
	}
	var now httpserver.KeyRotation
	if err := json.NewDecoder(resp.Body).Decode(&now); err != nil || resp.StatusCode != http.StatusOK || now.Replaced != rot.Kid {
		t.Fatalf("API rotation: %d %v %+v", resp.StatusCode, err, now)
	}
	resp.Body.Close()
	if got := jwksKids(t, e); !slices.Equal(got, []string{now.Kid, first[0]}) {
		t.Errorf("after a rotation with keep 0s the key set has %v", got)
	}
	if steps := exchange(t, e, now.Exchange).Steps; len(steps) != 2 || steps[1].Name != "Retired" {
		t.Errorf("a key retired at once: %+v", steps)
	}
}

// The API and the inspector refuse what they cannot do, and the inspector's
// form takes only same-origin posts (SAFE-02).
func TestRotateKeyRequests(t *testing.T) {
	e := start(t, "get")
	for name, c := range map[string]struct {
		contentType, body string
		status            int
	}{
		"not JSON":       {"text/plain", `{"keep": "0s"}`, http.StatusUnsupportedMediaType},
		"not a duration": {"application/json", `{"keep": "forever"}`, http.StatusBadRequest},
		"too long":       {"application/json", `{"keep": "25h"}`, http.StatusBadRequest},
		"unknown field":  {"application/json", `{"kid": "mine"}`, http.StatusBadRequest},
	} {
		resp, err := http.Post(e.platform+"/api/keys/rotate", c.contentType, strings.NewReader(c.body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != c.status {
			t.Errorf("%s: status %d, want %d", name, resp.StatusCode, c.status)
		}
	}
	if kids := jwksKids(t, e); len(kids) != 1 {
		t.Fatalf("a refused request rotated the key: %v", kids)
	}

	post := func(header map[string]string) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, e.platform+"/keys/rotate", strings.NewReader(url.Values{"keep": {"5m0s"}}.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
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
	if resp, _ := post(map[string]string{"Sec-Fetch-Site": "cross-site"}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a cross-site form post: status %d", resp.StatusCode)
	}
	if resp, _ := post(map[string]string{"Sec-Fetch-Site": "same-origin"}); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/keys" {
		t.Errorf("a plain form post: status %d, location %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, page := post(map[string]string{"Sec-Fetch-Site": "same-origin", "HX-Request": "true", "HX-Target": "detail"})
	kids := jwksKids(t, e)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("HX-Push-Url") != "/keys" || len(kids) != 3 ||
		!strings.Contains(page, "<h2>Retiring</h2>") || !strings.Contains(page, kids[0]) {
		t.Errorf("an htmx form post: status %d, key set %v:\n%s", resp.StatusCode, kids, page)
	}
}
