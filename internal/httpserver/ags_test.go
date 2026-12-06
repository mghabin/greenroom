package httpserver_test

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mghabin/greenroom/internal/core/jws"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/core/services"
	"github.com/mghabin/greenroom/internal/httpserver"
)

// startAGS starts Greenroom with two tools that share a public key: t1 may
// manage line items, post scores and read results; t2 may only post scores.
func startAGS(t *testing.T) (*httpserver.Server, string) {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(&toolKey(t).Private.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	public := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	pts := httptest.NewUnstartedServer(nil)
	platform := "http://" + pts.Listener.Addr().String()
	tool := func(name string, scopes ...string) scenario.Tool {
		return scenario.Tool{Name: name, ClientID: name, LoginURL: "http://localhost:9/login", TargetLinkURI: "http://localhost:9/launch",
			Deployments: []string{"dep-1"}, Scopes: scopes, PublicKey: public}
	}
	sc := &scenario.Scenario{
		Platform:    scenario.Platform{Name: "Grade School"},
		Tools:       []scenario.Tool{tool("t1", "ags.lineitem", "ags.score", "ags.result.readonly"), tool("t2", "ags.score")},
		Contexts:    []scenario.Context{{ID: "c1", Title: "Course One", Links: []scenario.Link{{ID: "quiz", Title: "Quiz", ScoreMaximum: 10}}}},
		Users:       []scenario.User{{ID: "u1", Name: "Pat Learner"}},
		Memberships: []scenario.Membership{{Context: "c1", User: "u1", Roles: []string{"Learner"}}},
	}
	srv, err := httpserver.New(httpserver.Config{Issuer: platform, Scenario: sc, Version: "test"}, sharedKey(t))
	if err != nil {
		t.Fatal(err)
	}
	pts.Config.Handler = srv.Handler()
	pts.Start()
	t.Cleanup(pts.Close)
	t.Cleanup(srv.Close)
	return srv, platform
}

// accessToken gets an access token for a tool from the token endpoint.
func accessToken(t *testing.T, platform, client string, scopes ...string) string {
	t.Helper()
	now := time.Now()
	assertion, err := jws.SignRS256(toolKey(t).ID, map[string]any{
		"iss": client, "sub": client, "aud": platform + "/token", "iat": now.Unix(), "exp": now.Add(time.Minute).Unix(),
		"jti": fmt.Sprintf("jti-%d", jtiSeq.Add(1)),
	}, toolKey(t).Private)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"grant_type": {"client_credentials"}, "client_assertion_type": {services.AssertionType},
		"client_assertion": {assertion}, "scope": {strings.Join(scopes, " ")}}
	resp, err := http.PostForm(platform+"/token", form)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("token for %s: %d %v", client, resp.StatusCode, err)
	}
	return out.AccessToken
}

// do sends a service call and returns the response and its body.
func do(t *testing.T, method, rawURL, bearer, contentType, body string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, rawURL, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", strings.Join([]string{services.MediaLineItemContainer, services.MediaLineItem, services.MediaResultContainer, services.MediaMembershipContainer}, ", "))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(b)
}

func TestGradePassback(t *testing.T) {
	srv, platform := startAGS(t)
	items := platform + "/ags/c1/lineitems"
	bearer := accessToken(t, platform, "t1", services.ScopeLineItem, services.ScopeScore, services.ScopeResultReadOnly)

	resp, body := do(t, http.MethodGet, items, bearer, "", "")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != services.MediaLineItemContainer ||
		!strings.Contains(body, `"id": "`+items+`/1"`) || !strings.Contains(body, `"resourceLinkId": "quiz"`) {
		t.Fatalf("line items: %d %s", resp.StatusCode, body)
	}
	score := `{"userId":"u1","scoreGiven":3,"scoreMaximum":5,"timestamp":"` + time.Now().UTC().Format(time.RFC3339Nano) +
		`","activityProgress":"Completed","gradingProgress":"FullyGraded"}`
	if resp, body = do(t, http.MethodPost, items+"/1/scores", bearer, services.MediaScore, score); resp.StatusCode != http.StatusNoContent || body != "" {
		t.Fatalf("score: %d %s", resp.StatusCode, body)
	}
	if resp, body = do(t, http.MethodGet, items+"/1/results", bearer, "", ""); resp.StatusCode != http.StatusOK ||
		!strings.Contains(body, `"resultScore": 6`) || !strings.Contains(body, `"resultMaximum": 10`) {
		t.Fatalf("results: %d %s", resp.StatusCode, body)
	}
	if resp, body = do(t, http.MethodPost, items, bearer, services.MediaLineItem, `{"label":"Bonus","scoreMaximum":5}`); resp.StatusCode != http.StatusCreated ||
		resp.Header.Get("Content-Type") != services.MediaLineItem || !strings.Contains(body, `"id": "`+items+`/3"`) {
		t.Fatalf("new line item: %d %s", resp.StatusCode, body)
	}
	resp, _ = do(t, http.MethodGet, items+"?limit=1", bearer, "", "")
	if link := resp.Header.Get("Link"); !strings.HasPrefix(link, "<"+items+"?") || !strings.HasSuffix(link, `>; rel="next"`) {
		t.Errorf("paging Link header %q", link)
	}

	// The gradebook view shows the line items and the score, with its history (AGS-05).
	resp, page := do(t, http.MethodGet, platform+"/gradebook/c1", "", "", "")
	for _, want := range []string{"Gradebook: Course One", "Quiz", "t1 · out of 10", "Bonus", "Pat Learner", "<strong>6 / 10</strong>", "Completed · FullyGraded"} {
		if resp.StatusCode != http.StatusOK || !strings.Contains(page, want) {
			t.Errorf("gradebook page lacks %q (status %d)", want, resp.StatusCode)
		}
	}
	if items, ok := srv.Gradebook("c1"); !ok || len(items) != 3 || len(items[0].Scores["u1"]) != 1 {
		t.Errorf("Gradebook: %+v", items)
	}
	if resp, _ = do(t, http.MethodGet, platform+"/gradebook/nope", "", "", ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("an unknown course's gradebook: %d", resp.StatusCode)
	}

	ex := srv.Exchanges()[0]
	if ex.Kind != "AGS" || ex.Title != "GET line items in c1 (t1)" || len(ex.Steps) != 2 || ex.Steps[0].Name != "Service call" ||
		ex.Steps[0].Checks[0].Param != "Authorization" || !ex.Steps[0].Checks[0].OK || !strings.Contains(ex.Steps[0].Request.Header["Authorization"][0], "…") ||
		ex.Steps[1].Response.Header["Link"] == nil {
		t.Errorf("exchange: %+v", ex)
	}

	// Refused calls: no token, a token without the scope, another tool's line item.
	resp, _ = do(t, http.MethodGet, items, "", "", "")
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != `Bearer realm="greenroom"` {
		t.Errorf("no token: %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
	scoreOnly := accessToken(t, platform, "t1", services.ScopeScore)
	resp, _ = do(t, http.MethodGet, items, scoreOnly, "", "")
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(resp.Header.Get("WWW-Authenticate"), `error="insufficient_scope"`) {
		t.Errorf("score scope reading line items: %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
	if ex := srv.Exchanges()[0]; ex.OK() || ex.Title != "GET /ags/c1/lineitems refused (t1)" || ex.Steps[0].Checks[0].OK || ex.Steps[0].Checks[0].Fix == "" {
		t.Errorf("refused exchange: %+v", ex)
	}
	other := accessToken(t, platform, "t2", services.ScopeScore)
	if resp, _ = do(t, http.MethodPost, items+"/1/scores", other, services.MediaScore, score); resp.StatusCode != http.StatusNotFound {
		t.Errorf("t2 posting to t1's line item: %d", resp.StatusCode)
	}
	if resp, _ = do(t, http.MethodPost, items+"/2/scores", other, services.MediaScore, score); resp.StatusCode != http.StatusNoContent {
		t.Errorf("t2 posting to its own line item: %d", resp.StatusCode)
	}
}

// A launch tells the tool where to post grades: the scopes it may ask for,
// the course's line items, and the link's line item when it has one.
func TestLaunchAdvertisesGradePassback(t *testing.T) {
	const claim = "https://purl.imsglobal.org/spec/lti-ags/claim/endpoint"
	e := start(t, "get")
	e.browse(t, "/launch?context=c2&user=teacher&link=quiz")
	ep, ok := claimsOf(t, e.onlyExchange(t))[claim].(map[string]any)
	if !ok || strings.Join(strs(ep["scope"]), " ") != services.ScopeScore+" "+services.ScopeLineItemReadOnly ||
		ep["lineitems"] != e.platform+"/ags/c2/lineitems" || ep["lineitem"] != e.platform+"/ags/c2/lineitems/1" {
		t.Fatalf("endpoint claim on a graded link: %v", ep)
	}

	e = start(t, "get")
	e.browse(t, "/launch")
	ep = claimsOf(t, e.onlyExchange(t))[claim].(map[string]any)
	if _, has := ep["lineitem"]; has || ep["lineitems"] != e.platform+"/ags/c1/lineitems" {
		t.Errorf("endpoint claim on a link with no grade: %v", ep)
	}
}
