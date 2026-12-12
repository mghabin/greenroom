package httpserver_test

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mghabin/greenroom/internal/core/checks"
	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/core/lti"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/core/services"
	"github.com/mghabin/greenroom/internal/httpserver"
	"github.com/mghabin/greenroom/internal/testtool"
)

const (
	ltiClaim = "https://purl.imsglobal.org/spec/lti/claim/"
	dlClaim  = "https://purl.imsglobal.org/spec/lti-dl/claim/"
	agsClaim = "https://purl.imsglobal.org/spec/lti-ags/claim/endpoint"
	// dlLaunch starts a deep linking request as the teacher of Course Two.
	dlLaunch = "/launch?message_type=LtiDeepLinkingRequest&context=c2&user=teacher"
)

var reLaunchHref = regexp.MustCompile(`href="(/launch\?[^"]+)"`)

// deepLinkingTool gives the scenario's tool a deep linking URL and the test
// tool's key set.
func deepLinkingTool(sc *scenario.Scenario) {
	base := strings.TrimSuffix(sc.Tools[0].TargetLinkURI, "/launch")
	sc.Tools[0].DeepLinkingURL = base + "/deep-link"
	sc.Tools[0].JWKSURL = base + "/jwks"
}

// startDeepLinking runs the test environment with a tool that answers deep
// linking requests, at once unless configure says otherwise.
func startDeepLinking(t *testing.T, configure func(*testtool.Config)) *env {
	t.Helper()
	key := toolKey(t)
	return startEnv(t, envOpts{loginMethod: "post", scenario: deepLinkingTool, tool: func(c *testtool.Config) {
		c.Key = key
		if configure != nil {
			configure(c)
		}
	}})
}

// dlStep finds the step that recorded a deep linking response.
func dlStep(t *testing.T, ex events.Exchange) events.Step {
	t.Helper()
	for _, s := range ex.Steps {
		if s.Name == "Deep linking response" {
			return s
		}
	}
	t.Fatalf("no deep linking response in %+v", ex.Steps)
	return events.Step{}
}

func TestDeepLinking(t *testing.T) {
	e := startDeepLinking(t, nil)
	resp, page := e.browse(t, dlLaunch)
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, "t1 added 2 items to Course Two") {
		t.Fatalf("return page: status %d:\n%s", resp.StatusCode, page)
	}
	ex := e.onlyExchange(t)
	if ex.Kind != lti.MessageDeepLinkingRequest || ex.Title != "Kim Teacher adds content in Course Two (t1)" || !ex.OK() {
		t.Errorf("exchange: %s %q, ok %v", ex.Kind, ex.Title, ex.OK())
	}

	// The request (DL-01): the deep linking URL as target, no resource link,
	// and settings with a return URL of its own.
	c := claimsOf(t, ex)
	settings, _ := c[dlClaim+"deep_linking_settings"].(map[string]any)
	ret, _ := settings["deep_link_return_url"].(string)
	data, _ := settings["data"].(string)
	if c[ltiClaim+"message_type"] != "LtiDeepLinkingRequest" || c[ltiClaim+"target_link_uri"] != e.tool+"/deep-link" || c[ltiClaim+"resource_link"] != nil ||
		!strings.HasPrefix(ret, e.platform+"/deep-linking/dl_") || data == "" || settings["accept_lineitem"] != true || settings["accept_multiple"] != true ||
		strings.Join(strs(settings["accept_types"]), ",") != "ltiResourceLink,link" {
		t.Errorf("deep linking request: %v", c)
	}
	if ags, _ := c[agsClaim].(map[string]any); ags["lineitems"] == nil || ags["lineitem"] != nil {
		t.Errorf("a deep linking request's grade passback claim: %v", ags)
	}

	// The response (DL-02 to DL-04): every check, the tool's message, and what was added.
	st := dlStep(t, ex)
	if !st.OK || len(st.Checks) < 10 || st.Token == nil || !strings.Contains(st.Detail, "Added 2 items to Course Two: Cell quiz, Reading.") {
		t.Errorf("response step: %+v", st)
	}
	if len(st.Facts) != 3 || st.Facts[0] != (events.Fact{Label: "Message (msg)", Value: "Added 2 items"}) ||
		st.Facts[1].Label != "Resource link" || !strings.Contains(st.Facts[1].Value, "graded out of 20") || st.Facts[2].Label != "Link" {
		t.Errorf("facts: %+v", st.Facts)
	}
	if st.Request == nil || len(st.Request.Params["JWT"]) != 1 || !strings.Contains(st.Request.Params["JWT"][0], "…") {
		t.Errorf("the response's JWT is not shortened in the request: %+v", st.Request)
	}

	// The new resource link launches (DL-03) with its own URL, text and
	// custom parameters, in the deployment it was added in.
	m := reLaunchHref.FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no launch on the return page:\n%s", page)
	}
	launchPath := html.UnescapeString(m[1])
	q, err := url.ParseQuery(strings.TrimPrefix(launchPath, "/launch?"))
	if err != nil || !strings.HasPrefix(q.Get("link"), "rl_") || q.Get("user") != "teacher" {
		t.Fatalf("launch on the return page: %s", launchPath)
	}
	link := q.Get("link")
	if resp, page := e.browse(t, launchPath); resp.StatusCode != http.StatusOK || !strings.Contains(page, "Launch verified") {
		t.Fatalf("launching the new link: status %d: %s", resp.StatusCode, page)
	}
	lc := claimsOf(t, e.srv.Exchanges()[0])
	rl, _ := lc[ltiClaim+"resource_link"].(map[string]any)
	custom, _ := lc[ltiClaim+"custom"].(map[string]any)
	if rl["id"] != link || rl["title"] != "Cell quiz" || rl["description"] != "Ten questions on cells" ||
		lc[ltiClaim+"target_link_uri"] != e.tool+"/launch?quiz=7" || custom["quiz"] != "7" || custom["theme"] != "dark" || lc[ltiClaim+"deployment_id"] != "dep-1" {
		t.Errorf("launch of the new link: %v", lc)
	}

	// Its declared line item is in the gradebook, and in its launches.
	items, _ := e.srv.Gradebook("c2")
	i := slices.IndexFunc(items, func(li services.LineItem) bool { return li.ResourceLinkID == link })
	if i < 0 || items[i].Label != "Cell quiz" || items[i].ScoreMaximum != 20 || items[i].ResourceID != "quiz-7" || items[i].Tag != "grade" {
		t.Fatalf("declared line item of %s in %+v", link, items)
	}
	if ags, _ := lc[agsClaim].(map[string]any); ags["lineitem"] != items[i].URL {
		t.Errorf("the new link's grade passback claim: %v, want lineitem %s", ags, items[i].URL)
	}

	// A return URL takes one response.
	resp, err = http.PostForm(ret, url.Values{"JWT": {"x"}})
	if err != nil {
		t.Fatal(err)
	}
	if page := body(t, resp); resp.StatusCode != http.StatusBadRequest || !strings.Contains(page, "has no response yet") {
		t.Errorf("a second response: status %d:\n%s", resp.StatusCode, page)
	}
}

func TestDeepLinkingRefusedResponse(t *testing.T) {
	e := startDeepLinking(t, func(c *testtool.Config) {
		c.EditResponse = func(claims map[string]any) {
			claims["aud"] = "https://elsewhere.example"
			claims[dlClaim+"errormsg"] = "Could not save the quiz"
		}
	})
	resp, page := e.browse(t, dlLaunch)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(page, "Greenroom did not take this deep linking response") ||
		!strings.Contains(page, "Could not save the quiz") || !strings.Contains(page, "aud") || reLaunchHref.MatchString(page) {
		t.Fatalf("return page: status %d:\n%s", resp.StatusCode, page)
	}
	ex := e.onlyExchange(t)
	st := dlStep(t, ex)
	if st.OK || ex.OK() || !strings.Contains(st.Detail, "nothing was added: aud names the platform.") || st.Data != nil {
		t.Errorf("refused response: %+v", st)
	}
	if !slices.Contains(st.Facts, events.Fact{Label: "Error message (errormsg)", Value: "Could not save the quiz", Problem: true}) {
		t.Errorf("facts: %+v", st.Facts)
	}
	if items, _ := e.srv.Gradebook("c2"); len(items) != 1 { // the scenario's quiz only
		t.Errorf("a refused response added line items: %+v", items)
	}

	// A post to a return URL Greenroom never issued.
	resp, err := http.PostForm(e.platform+"/deep-linking/dl_unknown", url.Values{"JWT": {"x"}})
	if err != nil {
		t.Fatal(err)
	}
	if page := body(t, resp); resp.StatusCode != http.StatusBadRequest || !strings.Contains(page, "has no response yet") || len(e.srv.Exchanges()) != 1 {
		t.Errorf("unknown return URL: status %d:\n%s", resp.StatusCode, page)
	}
}

func TestDeepLinkingResponseTooLate(t *testing.T) {
	var mu sync.Mutex
	at := time.Now()
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return at }
	e := startEnv(t, envOpts{loginMethod: "post", scenario: deepLinkingTool, now: clock, tool: func(c *testtool.Config) {
		c.Key, c.PickManually = toolKey(t), true
	}})
	if resp, page := e.browse(t, dlLaunch); resp.StatusCode != http.StatusOK || !strings.Contains(page, "Pick content") {
		t.Fatalf("the tool's picker: status %d:\n%s", resp.StatusCode, page)
	}
	settings, _ := claimsOf(t, e.onlyExchange(t))[dlClaim+"deep_linking_settings"].(map[string]any)
	ret, _ := settings["deep_link_return_url"].(string)

	mu.Lock()
	at = at.Add(61 * time.Minute)
	mu.Unlock()
	resp, err := http.PostForm(ret, url.Values{"JWT": {"x"}})
	if err != nil {
		t.Fatal(err)
	}
	if page := body(t, resp); resp.StatusCode != http.StatusBadRequest || !strings.Contains(page, "is answered within an hour") {
		t.Fatalf("late response: status %d:\n%s", resp.StatusCode, page)
	}
	if st := dlStep(t, e.onlyExchange(t)); st.OK || len(st.Checks) != 1 || st.Checks[0].Got != "1h1m0s" {
		t.Errorf("late response step: %+v", st)
	}
}

func TestDeepLinkingChoices(t *testing.T) {
	plain := start(t, "post") // its tool has no deep linking URL
	dl := startDeepLinking(t, nil)
	two := startEnv(t, envOpts{loginMethod: "post", tool: func(c *testtool.Config) { c.Key = toolKey(t) }, scenario: func(sc *scenario.Scenario) {
		deepLinkingTool(sc)
		other := sc.Tools[0]
		other.Name, other.ClientID = "t2", "client-2"
		sc.Tools = append(sc.Tools, other)
	}})
	res, err := two.srv.RunLaunch(context.Background(), httpserver.LaunchRequest{MessageType: lti.MessageDeepLinkingRequest, Context: "c2", User: "teacher"})
	if err != nil || res.DeepLinking == nil || len(res.DeepLinking.Added) != 2 {
		t.Fatalf("deep linking in a scenario with two tools: %v %+v", err, res)
	}
	added := res.DeepLinking.Added[0].ID

	cases := []struct {
		name string
		e    *env
		path string
		want string
	}{
		{"unknown message type", plain, "/launch?message_type=LtiSubmissionReviewRequest", "the message type is one Greenroom sends"},
		{"tool without a deep linking URL", plain, "/launch?message_type=LtiDeepLinkingRequest", "the tool has a deep_linking_url"},
		{"deep linking with a link", dl, dlLaunch + "&link=quiz", "a deep linking request launches no resource link"},
		{"added link, another tool", two, "/launch?tool=t2&context=c2&user=teacher&link=" + added, "the link belongs to the tool"},
		{"added link, another course", two, "/launch?context=c1&user=learner&link=" + added, "the link is in the context"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resp, err := http.Get(c.e.platform + c.path)
			if err != nil {
				t.Fatal(err)
			}
			if page := body(t, resp); resp.StatusCode != http.StatusBadRequest || !strings.Contains(page, c.want) {
				t.Errorf("status %d:\n%s", resp.StatusCode, page)
			}
		})
	}
	// The added link launches with the tool that added it when the request names none.
	res, err = two.srv.RunLaunch(context.Background(), httpserver.LaunchRequest{Context: "c2", User: "teacher", Link: added})
	if err != nil || res.Verdict != launch.Accepted || res.Tool != "t1" {
		t.Errorf("launch of the added link: %v %+v", err, res)
	}
}

func TestHeadlessDeepLinking(t *testing.T) {
	ctx := context.Background()
	req := httpserver.LaunchRequest{MessageType: lti.MessageDeepLinkingRequest, Context: "c2", User: "teacher"}

	e := startDeepLinking(t, nil)
	res, err := e.srv.RunLaunch(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	dl := res.DeepLinking
	if res.Verdict != launch.Accepted || dl == nil || !dl.Responded || !dl.OK || len(dl.Added) != 2 || dl.Added[0].ID == "" || dl.Added[1].ID != "" ||
		!strings.Contains(res.Reason, "passed every check. Added 2 items to Course Two") {
		t.Fatalf("headless deep linking: %+v %+v", res, dl)
	}
	res, err = e.srv.RunLaunch(ctx, httpserver.LaunchRequest{Context: "c2", User: "teacher", Link: dl.Added[0].ID})
	if err != nil || res.Verdict != launch.Accepted || res.DeepLinking != nil {
		t.Fatalf("headless launch of the new link: %v %+v", err, res)
	}

	// A response that fails a check: the tool answered, but nothing was added.
	f := startDeepLinking(t, func(c *testtool.Config) {
		c.EditResponse = func(claims map[string]any) { delete(claims, "nonce") }
	})
	res, err = f.srv.RunLaunch(ctx, req)
	if err != nil || res.DeepLinking == nil || !res.DeepLinking.Responded || res.DeepLinking.OK ||
		strings.Join(res.DeepLinking.Failed, "; ") != "nonce is present" || len(res.DeepLinking.Added) != 0 {
		t.Fatalf("a failing response: %v %+v %+v", err, res, res.DeepLinking)
	}

	// A tool that waits for the user to pick: nothing comes back.
	p := startDeepLinking(t, func(c *testtool.Config) { c.PickManually = true })
	res, err = p.srv.RunLaunch(ctx, req)
	if err != nil || res.Verdict != launch.Accepted || res.DeepLinking == nil || res.DeepLinking.Responded ||
		!strings.Contains(res.Reason, "No deep linking response came back") {
		t.Fatalf("a tool with a picker: %v %+v", err, res)
	}

	// A tool with no key to sign a response refuses the request.
	k := startEnv(t, envOpts{loginMethod: "post", scenario: deepLinkingTool})
	res, err = k.srv.RunLaunch(ctx, req)
	if err != nil || res.Verdict != launch.Rejected || res.DeepLinking == nil || res.DeepLinking.Responded {
		t.Fatalf("a tool without a key: %v %+v", err, res)
	}

	var bad *httpserver.BadLaunchError
	if _, err := e.srv.RunLaunch(ctx, httpserver.LaunchRequest{MessageType: "Nope"}); !errors.As(err, &bad) || bad.Param != "message_type" {
		t.Errorf("unknown message type: %v", err)
	}
}

func TestInspectorDeepLinking(t *testing.T) {
	e := startDeepLinking(t, nil)
	_, page := get(t, e.platform+"/", nil)
	for _, want := range []string{"Add content", "message_type=LtiDeepLinkingRequest", `name="message_type" value="LtiDeepLinkingRequest"`} {
		if !strings.Contains(page, want) {
			t.Errorf("home lacks %q", want)
		}
	}

	// Run headless, as the inspector's button does: the exchange shows the response.
	form := url.Values{"context": {"c2"}, "user": {"teacher"}, "message_type": {lti.MessageDeepLinkingRequest}}
	req, err := http.NewRequest(http.MethodPost, e.platform+"/launches/run", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("HX-Request", "true")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if page := body(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(page, "Deep linking response") || !strings.Contains(page, "Message (msg)") {
		t.Fatalf("headless deep linking from the inspector: %d\n%s", resp.StatusCode, page)
	}

	// The course now lists what the tool added, with launches for the resource link.
	_, page = get(t, e.platform+"/", nil)
	for _, want := range []string{"Cell quiz", "added through deep linking", "graded out of 20", `href="https://example.com/reading"`, "link=rl_"} {
		if !strings.Contains(page, want) {
			t.Errorf("home after deep linking lacks %q", want)
		}
	}
}

// runOn runs checks against the test tool through a server's check launcher.
func runOn(t *testing.T, srv *httpserver.Server, ids ...string) *checks.Report {
	t.Helper()
	p, err := checks.Select(checks.Selection{Checks: ids})
	if err != nil {
		t.Fatal(err)
	}
	return (&checks.Runner{Launcher: srv.CheckLauncher(), Tool: "t1"}).Run(context.Background(), p)
}

// outcome lists each result's check and status.
func outcome(rep *checks.Report) string {
	var parts []string
	for _, r := range rep.Results {
		parts = append(parts, r.ID+" "+string(r.Status))
	}
	return strings.Join(parts, ", ")
}

// CORE-05 and CORE-06 when they cannot judge, and when the tool signs with
// a key it does not publish; TestEachFlawFailsExactlyItsCheck covers the rest.
func TestDeepLinkingChecks(t *testing.T) {
	// A tool that shows a content picker cannot be judged headless: skipped, which does not fail the run.
	picker := startDeepLinking(t, func(c *testtool.Config) { c.PickManually = true })
	if rep := runOn(t, picker.srv, "CORE-05", "CORE-06"); outcome(rep) != "CORE-05 skipped, CORE-06 skipped" ||
		!strings.Contains(rep.Results[0].Reason, "does not pick content") || !rep.OK() {
		t.Errorf("a tool with a picker: %s: %s", outcome(rep), rep.Results[0].Reason)
	}
	if rep := runOn(t, start(t, "post").srv, "CORE-05", "CORE-06"); outcome(rep) != "CORE-05 skipped, CORE-06 skipped" ||
		!strings.Contains(rep.Results[0].Reason, "t1 has no deep_linking_url") {
		t.Errorf("a tool without deep linking: %s: %s", outcome(rep), rep.Results[0].Reason)
	}
	inline := startEnv(t, envOpts{loginMethod: "post", tool: func(c *testtool.Config) { c.Key = toolKey(t) }, scenario: func(sc *scenario.Scenario) {
		deepLinkingTool(sc)
		sc.Tools[0].JWKSURL, sc.Tools[0].PublicKey = "", toolPublicKey(t)
	}})
	rep := runOn(t, inline.srv, "CORE-05", "CORE-06")
	if outcome(rep) != "CORE-05 passed, CORE-06 skipped" || !strings.Contains(rep.Results[1].Reason, "no jwks_url") {
		t.Errorf("a key given inline: %s: %s", outcome(rep), rep.Results[1].Reason)
	}
	// A check's response is judged in full but adds nothing to the course:
	// each run of the checks would otherwise add its links again.
	if !strings.Contains(rep.Results[0].Reason, "Check CORE-05 made the request, so nothing was added to the course.") {
		t.Errorf("CORE-05's reason: %s", rep.Results[0].Reason)
	}
	if ex, ok := inline.srv.Exchange(rep.Results[0].Attempts[0].Exchange); !ok || !strings.Contains(ex.Steps[len(ex.Steps)-1].Detail, "nothing was added to the course") {
		t.Errorf("CORE-05's deep linking response step: %+v", ex.Steps)
	}
	if _, page := inline.browse(t, "/"); strings.Contains(page, "link=rl_") {
		t.Errorf("a check's deep linking response joined the course:\n%s", page)
	}

	// The key set at jwks_url lacks the key the tool signs with: both fail,
	// and the exchange shows the key set's audit.
	wrong := startHeadless(t, headlessOpts{ownJWKS: true}) // Greenroom's own key set
	rep = runChecks(t, wrong, checks.Selection{Checks: []string{"CORE-05", "CORE-06"}})
	if outcome(rep) != "CORE-05 failed, CORE-06 failed" || !strings.Contains(rep.Results[0].Reason, "signature is signed by the tool's key") ||
		!strings.Contains(rep.Results[1].Reason, "kid names exactly one key in the key set") {
		t.Fatalf("%s: %s / %s", outcome(rep), rep.Results[0].Reason, rep.Results[1].Reason)
	}
	ex, ok := wrong.srv.Exchange(rep.Results[1].Attempts[0].Exchange)
	if !ok || ex.Steps[len(ex.Steps)-1].Name != "Key set" || ex.Steps[len(ex.Steps)-1].OK || ex.OK() {
		t.Errorf("the key set's audit is not in the exchange: %+v", ex.Steps)
	}
}
