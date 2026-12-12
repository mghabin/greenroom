package mcpserver_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/httpserver"
	"github.com/mghabin/greenroom/internal/mcpserver"
	"github.com/mghabin/greenroom/internal/testtool"
)

var shared struct {
	once sync.Once
	key  *keys.Key
	err  error
}

func sharedKey(t *testing.T) *keys.Key {
	t.Helper()
	shared.once.Do(func() { shared.key, shared.err = keys.Generate() })
	if shared.err != nil {
		t.Fatal(shared.err)
	}
	return shared.key
}

// connect starts Greenroom and its strict test tool, with the given flaws,
// and returns an MCP client session to Greenroom's MCP server.
func connect(t *testing.T, flaws ...testtool.Flaw) *mcp.ClientSession {
	t.Helper()
	pts := httptest.NewUnstartedServer(nil)
	tts := httptest.NewUnstartedServer(nil)
	pURL := "http://" + pts.Listener.Addr().String()
	tURL := "http://" + tts.Listener.Addr().String()
	sc := &scenario.Scenario{
		Platform: scenario.Platform{Name: "MCP School"},
		Tools: []scenario.Tool{{
			Name: "t1", ClientID: "client-1", LoginURL: tURL + "/login", TargetLinkURI: tURL + "/launch", Deployments: []string{"dep-1"},
			Scopes: []string{"ags.score"},
		}},
		Contexts:    []scenario.Context{{ID: "c1", Title: "Course One", Links: []scenario.Link{{ID: "l1", Title: "Week 1", ScoreMaximum: 10}}}},
		Users:       []scenario.User{{ID: "teacher", Name: "Kim Teacher"}, {ID: "learner", Name: "Pat Learner"}},
		Memberships: []scenario.Membership{{Context: "c1", User: "teacher", Roles: []string{"Instructor"}}, {Context: "c1", User: "learner", Roles: []string{"Learner"}}},
	}
	srv, e := httpserver.New(httpserver.Config{Issuer: pURL, Scenario: sc, Version: "test"}, sharedKey(t))
	if e != nil {
		t.Fatal(e)
	}
	tool := testtool.New(testtool.Config{
		Issuer: pURL, ClientID: "client-1", DeploymentID: "dep-1",
		AuthURL: pURL + "/auth", JWKSURL: pURL + "/.well-known/jwks.json", LaunchURL: tURL + "/launch", Flaws: flaws,
	})
	pts.Config.Handler, tts.Config.Handler = srv.Handler(), tool.Handler()
	pts.Start()
	tts.Start()
	t.Cleanup(pts.Close)
	t.Cleanup(tts.Close)
	t.Cleanup(srv.Close)

	ctx := context.Background()
	clientT, serverT := mcp.NewInMemoryTransports()
	ss, e := mcpserver.New(srv, "test").Connect(ctx, serverT, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, e := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "1"}, nil).Connect(ctx, clientT, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// call calls a tool and decodes its JSON result into out, unless the tool
// reports an error, which it returns with its text.
func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, out any) (isError bool, text string) {
	t.Helper()
	res, e := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if e != nil {
		t.Fatalf("%s: %v", name, e)
	}
	if len(res.Content) == 0 {
		t.Fatalf("%s: no content", name)
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("%s: content is %T", name, res.Content[0])
	}
	if res.IsError {
		return true, tc.Text
	}
	if out != nil {
		if e := json.Unmarshal([]byte(tc.Text), out); e != nil {
			t.Fatalf("%s: %v in %s", name, e, tc.Text)
		}
	}
	return false, tc.Text
}

// MCP-02: the eight tools, each with the annotations an agent's host uses
// to decide what needs the user's approval.
func TestToolsAndAnnotations(t *testing.T) {
	cs := connect(t)
	res, e := cs.ListTools(context.Background(), nil)
	if e != nil {
		t.Fatal(e)
	}
	got := map[string]*mcp.Tool{}
	for _, tl := range res.Tools {
		got[tl.Name] = tl
	}
	for _, name := range []string{"get_registration", "list_exchanges", "get_exchange", "explain_check", "view_gradebook"} {
		if tl := got[name]; tl == nil || tl.Annotations == nil || !tl.Annotations.ReadOnlyHint {
			t.Errorf("%s is missing or not read-only: %+v", name, tl)
		}
	}
	for name, tl := range got {
		if a := tl.Annotations; tl.Title == "" || a == nil || a.Title != tl.Title || a.OpenWorldHint == nil || *a.OpenWorldHint {
			t.Errorf("%s needs a title and must be closed-world: %+v", name, a)
		}
	}
	for _, name := range []string{"launch", "run_checks"} {
		a := got[name].Annotations
		if a == nil || a.ReadOnlyHint || a.DestructiveHint == nil || *a.DestructiveHint || a.OpenWorldHint == nil || *a.OpenWorldHint {
			t.Errorf("%s must be non-destructive and closed-world: %+v", name, a)
		}
	}
	if a := got["rotate_keys"].Annotations; a == nil || a.ReadOnlyHint || a.DestructiveHint == nil || !*a.DestructiveHint {
		t.Errorf("rotate_keys replaces the signing key, so it is destructive: %+v", a)
	}
	if len(got) != 8 {
		t.Errorf("want 8 tools, got %d", len(got))
	}
}

// rotate_keys signs with a new key; the launch after it is signed with that
// key, and the tool, which fetches the key set each time, accepts it (KEY-02).
func TestRotateKeys(t *testing.T) {
	cs := connect(t)
	var rotated struct {
		Summary string
		Data    httpserver.KeyRotation
		Next    []string
	}
	if isErr, text := call(t, cs, "rotate_keys", map[string]any{"keep": "0s"}, &rotated); isErr ||
		!strings.Contains(rotated.Summary, "now signs with kid "+rotated.Data.Kid) || !strings.Contains(rotated.Summary, "left the key set at once") ||
		rotated.Data.Replaced == "" || len(rotated.Next) != 2 {
		t.Fatalf("rotate_keys: %s", text)
	}
	var launched struct{ Summary string }
	if isErr, text := call(t, cs, "launch", map[string]any{"user": "learner"}, &launched); isErr || !strings.Contains(launched.Summary, "accepted") {
		t.Errorf("launch after the rotation: %s", text)
	}
	if isErr, text := call(t, cs, "rotate_keys", map[string]any{"keep": "forever"}, nil); !isErr || !strings.Contains(text, `keep "forever" is not a duration`) {
		t.Errorf("a bad keep: %v %s", isErr, text)
	}
}

func TestLaunchAndExchanges(t *testing.T) {
	cs := connect(t)
	var reg struct {
		Summary string
		Next    []string
	}
	if isErr, text := call(t, cs, "get_registration", nil, &reg); isErr || !strings.Contains(reg.Summary, "client ID client-1") || len(reg.Next) != 1 || reg.Next[0] != "launch" {
		t.Errorf("get_registration: %s", text)
	}

	var launched struct {
		Summary string
		Data    struct {
			Verdict  string
			Exchange string
			Steps    []struct {
				Name string
				OK   bool
			}
		}
		Next []string
	}
	if isErr, text := call(t, cs, "launch", map[string]any{"role": "Learner"}, &launched); isErr || launched.Data.Verdict != "accepted" ||
		launched.Data.Exchange == "" || len(launched.Data.Steps) < 3 || len(launched.Next) != 1 || launched.Next[0] != "run_checks" {
		t.Fatalf("launch: %s", text)
	}
	if !strings.HasPrefix(launched.Summary, "accepted: Pat Learner in") {
		t.Errorf("summary: %q", launched.Summary)
	}

	var list struct {
		Summary string
		Data    struct {
			Exchanges []struct{ ID string }
		}
	}
	if _, text := call(t, cs, "list_exchanges", map[string]any{"limit": 5}, &list); len(list.Data.Exchanges) != 1 || list.Data.Exchanges[0].ID != launched.Data.Exchange {
		t.Errorf("list_exchanges: %s", text)
	}
	// Some agents write every number as a float or with an exponent. An
	// integer argument written so is still an integer (modelcontextprotocol/go-sdk#1573).
	for _, limit := range []string{"5.0", "5e0"} {
		if isErr, text := call(t, cs, "list_exchanges", map[string]any{"limit": json.RawMessage(limit)}, &list); isErr || len(list.Data.Exchanges) != 1 {
			t.Errorf("list_exchanges with limit %s: %s", limit, text)
		}
	}
	var one struct{ Summary string }
	if _, text := call(t, cs, "get_exchange", map[string]any{"id": launched.Data.Exchange}, &one); !strings.Contains(one.Summary, "all succeeded") {
		t.Errorf("get_exchange: %s", text)
	}
	if isErr, text := call(t, cs, "get_exchange", map[string]any{"id": "nope"}, nil); !isErr || !strings.Contains(text, "list_exchanges") {
		t.Errorf("get_exchange nope: %v %s", isErr, text)
	}
	if isErr, text := call(t, cs, "launch", map[string]any{"user": "nobody"}, nil); !isErr || !strings.Contains(text, "nobody") {
		t.Errorf("launch as nobody: %v %s", isErr, text)
	}
	// The scenario's tool has no deep linking URL, so a deep linking request is refused before it starts.
	if isErr, text := call(t, cs, "launch", map[string]any{"message_type": "LtiDeepLinkingRequest"}, nil); !isErr || !strings.Contains(text, "deep_linking_url") {
		t.Errorf("deep linking request: %v %s", isErr, text)
	}
}

func TestRunAndExplainChecks(t *testing.T) {
	type checksResult struct {
		Summary string
		Data    struct {
			OK       bool
			Counts   struct{ Total, Passed, Failed int }
			Failures []struct {
				ID, Fix   string
				Exchanges []string
			}
			Skipped []struct {
				IDs    []string
				Reason string
			}
		}
		Next []string
	}
	var out checksResult
	if _, text := call(t, connect(t), "run_checks", map[string]any{"checks": []string{"SEC-02"}}, &out); !out.Data.OK || out.Data.Counts.Total != 2 || out.Data.Counts.Passed != 2 || len(out.Next) != 0 {
		t.Errorf("run_checks against the strict tool: %s", text)
	}

	var bad checksResult
	_, text := call(t, connect(t, testtool.AllowAlgNone), "run_checks", map[string]any{"suites": []string{"security"}}, &bad)
	f := bad.Data.Failures
	if bad.Data.OK || bad.Data.Counts.Failed != 1 || len(f) != 1 || f[0].ID != "SEC-02" || f[0].Fix == "" || len(f[0].Exchanges) != 1 ||
		!strings.Contains(bad.Summary, "1 failed") || len(bad.Next) != 2 || bad.Next[0] != "explain_check id=SEC-02" || bad.Next[1] != "get_exchange id="+f[0].Exchanges[0] {
		t.Errorf("run_checks against alg none: %s", text)
	}

	// The checks that did not run are named, with why, grouped by reason:
	// an agent cannot otherwise tell what "8 skipped" left out.
	var skipped checksResult
	_, text = call(t, connect(t), "run_checks", map[string]any{"suites": []string{"core"}, "skip": []string{"CORE-03", "CORE-04"}}, &skipped)
	var byChoice []string
	for _, g := range skipped.Data.Skipped {
		if g.Reason == "" || len(g.IDs) == 0 {
			t.Errorf("a skipped group without checks or a reason: %s", text)
		}
		if slices.Contains(g.IDs, "CORE-03") {
			byChoice = g.IDs
		}
	}
	if !slices.Equal(byChoice, []string{"CORE-03", "CORE-04"}) {
		t.Errorf("run_checks with skip: the skipped checks are not grouped by reason: %s", text)
	}

	var explained struct {
		Summary string
		Data    struct {
			Check struct{ ID string }
		}
	}
	cs := connect(t)
	if _, text := call(t, cs, "explain_check", map[string]any{"id": "sec10"}, &explained); explained.Data.Check.ID != "SEC-10" || !strings.HasPrefix(explained.Summary, "SEC-10 rejects a replayed nonce") {
		t.Errorf("explain_check: %s", text)
	}
	if isErr, text := call(t, cs, "explain_check", map[string]any{"id": "SEC-99"}, nil); !isErr || !strings.Contains(text, "Did you mean SEC-09?") {
		t.Errorf("explain_check SEC-99: %v %s", isErr, text)
	}
}

func TestViewGradebook(t *testing.T) {
	cs := connect(t)
	var out struct {
		Summary string
		Data    struct {
			Context   string
			LineItems []struct {
				ID, Label, Tool string
				ScoreMaximum    float64 `json:"score_maximum"`
			} `json:"line_items"`
			Members []struct {
				Name   string
				Grades []any
			}
		}
	}
	if _, text := call(t, cs, "view_gradebook", nil, &out); out.Summary != "Course One: 1 line item; 0 of 2 members have a grade." ||
		len(out.Data.LineItems) != 1 || out.Data.LineItems[0].Label != "Week 1" || out.Data.LineItems[0].ScoreMaximum != 10 ||
		!strings.HasSuffix(out.Data.LineItems[0].ID, "/ags/c1/lineitems/1") || len(out.Data.Members) != 2 || len(out.Data.Members[0].Grades) != 0 {
		t.Errorf("view_gradebook: %s", text)
	}
	if isErr, text := call(t, cs, "view_gradebook", map[string]any{"context": "nope"}, nil); !isErr || !strings.Contains(text, `the scenario has no course "nope"; its courses are c1`) {
		t.Errorf("an unknown course: %v %s", isErr, text)
	}
}

// launch takes claims to set or leave out before Greenroom signs the ID
// token, and its steps say what changed (UI-08).
func TestLaunchClaims(t *testing.T) {
	cs := connect(t)
	var launched struct{ Summary string }
	isErr, text := call(t, cs, "launch", map[string]any{"user": "learner", "claims": map[string]any{"email": nil, "x_note": "hi"}}, &launched)
	if isErr || !strings.HasPrefix(launched.Summary, "accepted") || !strings.Contains(text, "set x_note; removed email") {
		t.Errorf("launch with claims: %s", text)
	}
}
