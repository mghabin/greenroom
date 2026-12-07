package services

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/mghabin/greenroom/internal/core/scenario"
)

const agsBase = "http://localhost:7357/ags"

func gradebook(t *testing.T) *Gradebook {
	t.Helper()
	sc := &scenario.Scenario{
		Tools: []scenario.Tool{
			{Name: "t1", ClientID: "c-1", Scopes: []string{"ags.lineitem", "ags.score", "ags.result.readonly"}},
			{Name: "t2", ClientID: "c-2", Scopes: []string{"ags.score"}},
			{Name: "t3", ClientID: "c-3"}, // no grade passback: no line items
		},
		Contexts: []scenario.Context{{ID: "bio", Title: "Biology", Links: []scenario.Link{
			{ID: "quiz", Title: "Quiz 1", ScoreMaximum: 10},
			{ID: "reading", Title: "Reading"},
		}}},
		Users: []scenario.User{{ID: "noor", Name: "Noor Haddad"}, {ID: "rivera", Name: "Dana Rivera"}, {ID: "stranger", Name: "Sam Stranger"}},
		Memberships: []scenario.Membership{
			{Context: "bio", User: "noor", Roles: []string{"Learner"}},
			{Context: "bio", User: "rivera", Roles: []string{"Instructor"}},
		},
	}
	return NewGradebook(sc, agsBase, nil)
}

func call(tool, method, item, op, body string, query url.Values) AGSCall {
	u := agsBase + "/bio/lineitems"
	if item != "" {
		u += "/" + item
	}
	if op != "" {
		u += "/" + op
	}
	if query == nil {
		query = url.Values{}
	}
	return AGSCall{Tool: tool, Context: "bio", Item: item, Op: op, Method: method, Query: query, URL: u,
		Accept:      "application/json, " + MediaLineItemContainer + ", " + MediaLineItem + ", " + MediaResultContainer,
		ContentType: map[string]string{"": MediaLineItem, "scores": MediaScore}[op], Body: []byte(body)}
}

// decode turns a reply body into JSON values.
func decode(t *testing.T, body any) any {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestGradebookSeedsAndLinks(t *testing.T) {
	g := gradebook(t)
	// One line item per graded link, for each tool with a grade passback scope.
	if got := g.LinkLineItem("t1", "bio", "quiz"); got != agsBase+"/bio/lineitems/1" {
		t.Errorf("t1's quiz line item %q", got)
	}
	if got := g.LinkLineItem("t2", "bio", "quiz"); got != agsBase+"/bio/lineitems/2" {
		t.Errorf("t2's quiz line item %q", got)
	}
	if g.LinkLineItem("t3", "bio", "quiz") != "" || g.LinkLineItem("t1", "bio", "reading") != "" {
		t.Error("a line item for a tool with no scope, or for a link with no grade")
	}
	// A second line item on the link: the launch can no longer name one.
	if r := g.Serve(call("t1", http.MethodPost, "", "", `{"label":"Quiz 1 (originality)","scoreMaximum":100,"resourceLinkId":"quiz","tag":"originality"}`, nil), start); r.Status != http.StatusCreated {
		t.Fatalf("POST: %+v", r)
	}
	if got := g.LinkLineItem("t1", "bio", "quiz"); got != "" {
		t.Errorf("two line items on a link, yet the launch names %q", got)
	}
	if snap := g.Snapshot("bio"); len(snap) != 3 || g.Snapshot("other") != nil {
		t.Errorf("snapshot: %+v", snap)
	}
	if (AGSCall{Op: "scores"}).Scopes()[0] != ScopeScore || (AGSCall{Op: "results"}).Scopes()[0] != ScopeResultReadOnly ||
		len((AGSCall{Method: http.MethodGet}).Scopes()) != 2 || (AGSCall{Method: http.MethodDelete}).Scopes()[0] != ScopeLineItem {
		t.Error("scopes")
	}
}

// AGS-01, AGS-02: the line items container and each line item, created,
// read, replaced and deleted.
func TestLineItems(t *testing.T) {
	g := gradebook(t)
	r := g.Serve(call("t1", http.MethodPost, "", "", `{"label":"Essay","scoreMaximum":20,"resourceId":"essay-1","tag":"`+strings.Repeat("é", 256)+`",`+
		`"startDateTime":"2026-12-01T09:00:00Z","endDateTime":"2026-12-08T17:00:00.5+02:00"}`, nil), start)
	item := decode(t, r.Body).(map[string]any)
	if r.Status != http.StatusCreated || r.ContentType != MediaLineItem || item["id"] != agsBase+"/bio/lineitems/3" || item["scoreMaximum"] != 20.0 || !r.Applied ||
		item["endDateTime"] != "2026-12-08T17:00:00.5+02:00" {
		t.Fatalf("POST: %+v", r)
	}
	if r := g.Serve(call("t1", http.MethodPut, "3", "", `{"label":"Essay","scoreMaximum":20,"resourceId":"essay-1","tag":"grade"}`, nil), start); r.Status != http.StatusOK {
		t.Fatalf("PUT back to a short tag: %+v", r)
	}

	// The container lists only the tool's own items, filtered and paged.
	r = g.Serve(call("t1", http.MethodGet, "", "", "", nil), start)
	if list := decode(t, r.Body).([]any); r.Status != http.StatusOK || r.ContentType != MediaLineItemContainer || len(list) != 2 || r.Next != "" {
		t.Errorf("GET all: %+v", r)
	}
	r = g.Serve(call("t1", http.MethodGet, "", "", "", url.Values{"tag": {"grade"}, "resource_id": {"essay-1"}}), start)
	if list := decode(t, r.Body).([]any); len(list) != 1 || list[0].(map[string]any)["label"] != "Essay" {
		t.Errorf("GET filtered: %+v", r.Body)
	}
	r = g.Serve(call("t1", http.MethodGet, "", "", "", url.Values{"resource_link_id": {"quiz"}, "limit": {"1"}}), start)
	if list := decode(t, r.Body).([]any); len(list) != 1 || r.Next != "" {
		t.Errorf("GET by link: %+v", r)
	}
	r = g.Serve(call("t1", http.MethodGet, "", "", "", url.Values{"limit": {"1"}}), start)
	next, _ := url.Parse(r.Next)
	if list := decode(t, r.Body).([]any); len(list) != 1 || next == nil || next.Query().Get("page") != "2" || next.Query().Get("limit") != "1" {
		t.Fatalf("GET page 1: %+v", r)
	}
	r = g.Serve(call("t1", http.MethodGet, "", "", "", next.Query()), start)
	if list := decode(t, r.Body).([]any); len(list) != 1 || list[0].(map[string]any)["label"] != "Essay" || r.Next != "" {
		t.Errorf("GET page 2: %+v", r)
	}
	if r = g.Serve(call("t1", http.MethodGet, "", "", "", url.Values{"limit": {"none"}}), start); failedRules(r) != "limit is a positive whole number" {
		t.Errorf("a bad limit: %q", failedRules(r))
	}

	// PUT replaces; id and resourceLinkId cannot change.
	r = g.Serve(call("t1", http.MethodPut, "3", "", `{"label":"Essay (final)","scoreMaximum":25}`, nil), start)
	if item := decode(t, r.Body).(map[string]any); r.Status != http.StatusOK || item["label"] != "Essay (final)" || item["resourceId"] != nil {
		t.Errorf("PUT: %+v", r)
	}
	r = g.Serve(call("t1", http.MethodPut, "1", "", `{"label":"Quiz","scoreMaximum":10,"resourceLinkId":"reading"}`, nil), start)
	if r.Status != http.StatusBadRequest || failedRules(r) != "resourceLinkId does not change" {
		t.Errorf("PUT moving the link: %d %q", r.Status, failedRules(r))
	}

	for name, c := range map[string]struct {
		body, failed string
		status       int
	}{
		"not JSON":     {"label=Quiz", "body is a line item in JSON", 400},
		"no label":     {`{"scoreMaximum":5}`, "label is not blank", 400},
		"zero maximum": {`{"label":"Quiz","scoreMaximum":0}`, "scoreMaximum is a number above 0", 400},
		"no maximum":   {`{"label":"Quiz"}`, "scoreMaximum is a number above 0", 400},
		"unknown link": {`{"label":"Quiz","scoreMaximum":5,"resourceLinkId":"nope"}`, "resourceLinkId is a resource link in this context", 404},
		// Greenroom echoes these, so they must fit 1EdTech's schema (AGS-06).
		"not a date":    {`{"label":"Quiz","scoreMaximum":5,"startDateTime":"next week"}`, "startDateTime is left out or is a date and time with a time zone", 400},
		"no time zone":  {`{"label":"Quiz","scoreMaximum":5,"endDateTime":"2026-12-08T17:00:00"}`, "endDateTime is left out or is a date and time with a time zone", 400},
		"long tag":      {`{"label":"Quiz","scoreMaximum":5,"tag":"` + strings.Repeat("é", 257) + `"}`, "tag is at most 256 characters", 400},
		"long resource": {`{"label":"Quiz","scoreMaximum":5,"resourceId":"` + strings.Repeat("r", 257) + `"}`, "resourceId is at most 256 characters", 400},
	} {
		if r := g.Serve(call("t1", http.MethodPost, "", "", c.body, nil), start); r.Status != c.status || failedRules(r) != c.failed || r.Applied {
			t.Errorf("%s: %d %q", name, r.Status, failedRules(r))
		}
	}

	// Another tool's line item does not exist for this one; a deleted one is gone.
	if r := g.Serve(call("t2", http.MethodGet, "3", "", "", nil), start); r.Status != http.StatusNotFound {
		t.Errorf("another tool's item: %+v", r)
	}
	if r := g.Serve(call("t1", http.MethodDelete, "3", "", "", nil), start); r.Status != http.StatusNoContent || r.Body != nil {
		t.Errorf("DELETE: %+v", r)
	}
	if r := g.Serve(call("t1", http.MethodGet, "3", "", "", nil), start); r.Status != http.StatusNotFound {
		t.Errorf("GET a deleted item: %+v", r)
	}
	if r := (&Gradebook{sc: &scenario.Scenario{}}).Serve(call("t1", http.MethodGet, "", "", "", nil), start); r.Status != http.StatusNotFound {
		t.Errorf("an unknown context: %+v", r)
	}
}

// failedRules joins the rules a reply failed.
func failedRules(r Reply) string { return strings.Join(failed(r.Checks), "; ") }

// The URLs a reply gives the tool carry the call's URL query (SVC-06), and a
// PUT may send the id back as it was given.
func TestLineItemURLsWithQuery(t *testing.T) {
	g := gradebook(t)
	get := call("t1", http.MethodGet, "1", "", "", nil)
	get.URLQuery = "greenroom=q1"
	r := g.Serve(get, start)
	if item := decode(t, r.Body).(map[string]any); r.Status != http.StatusOK || item["id"] != agsBase+"/bio/lineitems/1?greenroom=q1" {
		t.Fatalf("GET: %+v", r)
	}
	put := call("t1", http.MethodPut, "1", "", `{"id":"`+agsBase+`/bio/lineitems/1?greenroom=q1","label":"Quiz 1","scoreMaximum":10,"resourceLinkId":"quiz"}`, nil)
	put.URLQuery = "greenroom=q1"
	if r := g.Serve(put, start); r.Status != http.StatusOK || failedRules(r) != "" {
		t.Errorf("PUT with the id as given: %d %s", r.Status, failedRules(r))
	}
	results := call("t1", http.MethodGet, "1", "results", "", nil)
	results.URLQuery = "greenroom=q1"
	if r := g.Serve(results, start); r.Status != http.StatusOK || r.Next != "" {
		t.Errorf("GET results: %+v", r)
	}
	if r := g.Serve(call("t1", http.MethodGet, "", "", "", nil), start); r.Status != http.StatusOK || strings.Contains(fmt.Sprint(r.Body), "greenroom") {
		t.Errorf("without a query: %+v", r.Body)
	}
	if r := g.Serve(AGSCall{Tool: "t1", Context: "nope", Method: http.MethodGet}, start); r.Status != http.StatusNotFound || failedRules(r) != "context is a context Greenroom has" {
		t.Errorf("an unknown context: %+v", r)
	}
	for _, c := range []struct{ in, query, want string }{
		{"http://p/ags/c/lineitems", "", "http://p/ags/c/lineitems"},
		{"http://p/ags/c/lineitems", "greenroom=1", "http://p/ags/c/lineitems?greenroom=1"},
		{"http://p/ags/c/lineitems?type_id=2", "greenroom=1", "http://p/ags/c/lineitems?type_id=2&greenroom=1"},
	} {
		if got := WithQuery(c.in, c.query); got != c.want {
			t.Errorf("WithQuery(%q, %q) = %q, want %q", c.in, c.query, got, c.want)
		}
	}
}

func TestScoresAndResults(t *testing.T) {
	g := gradebook(t)
	post := func(body string) Reply {
		return g.Serve(call("t1", http.MethodPost, "1", "scores", body, nil), start)
	}
	score := func(user string, given, maximum float64, ts string) string {
		return `{"userId":"` + user + `","scoreGiven":` + trim(given) + `,"scoreMaximum":` + trim(maximum) +
			`,"timestamp":"` + ts + `","activityProgress":"Completed","gradingProgress":"FullyGraded","comment":"Good work"}`
	}

	if r := post(score("noor", 4, 5, "2026-12-01T09:00:00.100Z")); r.Status != http.StatusNoContent || !r.Applied || failedRules(r) != "" ||
		!strings.Contains(r.Detail, "4 of 5, which is 8 of 10 in the gradebook") || r.Title != "POST score for Noor Haddad to Quiz 1" {
		t.Fatalf("a score: %+v", r)
	}
	// A score without sub-second precision is taken, and flagged.
	if r := post(score("rivera", 1, 1, "2026-12-01T09:00:01+00:00")); !r.Applied || failedRules(r) != "timestamp has sub-second precision" {
		t.Errorf("seconds only: %+v", r)
	}
	// A score no newer than the last is ignored, and flagged.
	if r := post(score("noor", 5, 5, "2026-12-01T09:00:00.100+00")); r.Status != http.StatusNoContent || r.Applied ||
		failedRules(r) != "timestamp is later than the last score accepted for this user" {
		t.Errorf("an old score: %+v", r)
	}

	r := g.Serve(call("t1", http.MethodGet, "1", "results", "", nil), start)
	results := decode(t, r.Body).([]any)
	if r.Status != http.StatusOK || r.ContentType != MediaResultContainer || len(results) != 2 {
		t.Fatalf("results: %+v", r)
	}
	first := results[0].(map[string]any)
	if first["userId"] != "noor" || first["resultScore"] != 8.0 || first["resultMaximum"] != 10.0 || first["comment"] != "Good work" ||
		first["scoreOf"] != agsBase+"/bio/lineitems/1" || first["id"] != agsBase+"/bio/lineitems/1/results/noor" {
		t.Errorf("Noor's result: %v", first)
	}
	if r := g.Serve(call("t1", http.MethodGet, "1", "results", "", url.Values{"user_id": {"rivera"}}), start); len(decode(t, r.Body).([]any)) != 1 {
		t.Errorf("one user's result: %+v", r.Body)
	}
	if r := g.Serve(call("t1", http.MethodGet, "1", "results", "", url.Values{"limit": {"1"}}), start); r.Next == "" {
		t.Errorf("results are paged: %+v", r)
	}

	// A score with no scoreGiven clears the result.
	if r := post(`{"userId":"noor","timestamp":"2026-12-01T09:05:00.000Z","activityProgress":"Initialized","gradingProgress":"NotReady"}`); !r.Applied ||
		!strings.Contains(r.Detail, "no score (Initialized, NotReady)") {
		t.Errorf("a cleared score: %+v", r)
	}
	if r := g.Serve(call("t1", http.MethodGet, "1", "results", "", nil), start); len(decode(t, r.Body).([]any)) != 1 {
		t.Errorf("results after clearing: %+v", r.Body)
	}
	if snap := g.Snapshot("bio"); len(snap[0].Scores["noor"]) != 2 {
		t.Errorf("the history keeps every accepted score: %+v", snap[0].Scores)
	}

	for name, c := range map[string]struct{ body, failed string }{
		"not a member":  {score("stranger", 1, 1, "2026-12-01T10:00:00.000Z"), "userId is a member of the context"},
		"bad timestamp": {score("noor", 1, 1, "yesterday"), "timestamp is an ISO 8601 time with a time zone"},
		"no time zone":  {score("noor", 1, 1, "2026-12-01T10:00:00.000"), "timestamp is an ISO 8601 time with a time zone"},
		"negative":      {score("noor", -1, 1, "2026-12-01T10:00:00.000Z"), "scoreGiven is 0 or more"},
		"zero maximum":  {score("noor", 1, 0, "2026-12-01T10:00:00.000Z"), "scoreMaximum is above 0 when scoreGiven is set"},
		"bad progress":  {strings.Replace(score("noor", 1, 1, "2026-12-01T10:00:00.000Z"), "Completed", "Done", 1), "activityProgress is one of the AGS values"},
		"bad grading":   {strings.Replace(score("noor", 1, 1, "2026-12-01T10:00:00.000Z"), "FullyGraded", "Graded", 1), "gradingProgress is one of the AGS values"},
		"not JSON":      {"score=1", "body is a score in JSON"},
	} {
		if r := post(c.body); r.Status != http.StatusBadRequest || failedRules(r) != c.failed || r.Applied {
			t.Errorf("%s: %d %q", name, r.Status, failedRules(r))
		}
	}

	// Media types are checked without stopping the call.
	c := call("t1", http.MethodPost, "1", "scores", score("noor", 1, 1, "2026-12-01T11:00:00.000Z"), nil)
	c.ContentType = "application/json"
	if r := g.Serve(c, start); !r.Applied || failedRules(r) != "Content-Type is "+MediaScore {
		t.Errorf("a plain JSON score: %+v", r)
	}
	c = call("t1", http.MethodGet, "1", "results", "", nil)
	c.Accept = "text/html"
	if r := g.Serve(c, start); r.Status != http.StatusOK || failedRules(r) != "Accept asks for "+MediaResultContainer {
		t.Errorf("an HTML Accept: %+v", r)
	}
	if r := g.Serve(call("t1", http.MethodGet, "1", "scores", "", nil), start); r.Status != http.StatusMethodNotAllowed {
		t.Errorf("GET scores: %+v", r)
	}
}
