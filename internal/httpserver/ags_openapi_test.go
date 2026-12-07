package httpserver_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/mghabin/greenroom/internal/core/services"
	"github.com/mghabin/greenroom/internal/specs"
)

// beyondDescription are the error statuses Greenroom's grade passback
// answers with on purpose where 1EdTech's description lists no such
// response for the operation. OpenAPI does not ask a description to list
// every status, so these do not break it; no other status may appear.
var beyondDescription = map[int]string{
	http.StatusForbidden: "a token without the scope the call needs (TOK-04, RFC 6750 section 3.1); " +
		"the description lists 403 only for Scores.POST",
	http.StatusMethodNotAllowed:      "a method the endpoint does not take",
	http.StatusRequestEntityTooLarge: "a body over 64 KB",
}

// agsDescription loads 1EdTech's OpenAPI description of AGS 2.0 and returns
// its operations by operationId. Outside CI, a description that has not been
// downloaded skips the test; in CI it fails it, so the gate cannot pass by
// not running (AGS-06).
func agsDescription(t *testing.T) map[string]*openapi3.Operation {
	t.Helper()
	data, err := specs.AGSOpenAPI.Load(filepath.Join("..", "..", specs.Dir))
	if errors.Is(err, specs.ErrMissing) && os.Getenv("GITHUB_ACTIONS") != "true" {
		t.Skipf("AGS-06: %v. Run go run ./internal/tools/specs at the repository's root to download it.", err)
	}
	if err != nil {
		t.Fatalf("AGS-06: %v", err)
	}
	doc, err := openapi3.NewLoader().LoadFromData(data)
	if err != nil {
		t.Fatalf("AGS-06: %s does not load: %v", specs.AGSOpenAPI.Title, err)
	}
	ops := map[string]*openapi3.Operation{}
	for _, item := range doc.Paths.Map() {
		for _, op := range item.Operations() {
			ops[op.OperationID] = op
		}
	}
	return ops
}

// agsCall is one call to Greenroom's grade passback, and the operation of
// 1EdTech's description it is.
type agsCall struct {
	op          string // the operation's operationId
	method, url string
	bearer      string
	contentType string
	body        string
	// invalid marks a request that breaks the description on purpose, to
	// see Greenroom refuse it.
	invalid bool
	// status is what Greenroom must answer.
	status int
}

// conformance makes calls and checks each against its operation in the
// description: the request the test sends, then the status Greenroom
// answers with, its media type and its body.
type conformance struct {
	t   *testing.T
	ops map[string]*openapi3.Operation
	// seen counts the calls made to each operation.
	seen map[string]int
}

// do makes a call, checks it, and returns the response's body.
func (c *conformance) do(call agsCall) string {
	c.t.Helper()
	name := call.method + " " + call.url
	op := c.ops[call.op]
	if op == nil {
		c.t.Fatalf("%s: the description has no operation %s", name, call.op)
	}
	c.seen[call.op]++
	if !call.invalid {
		for _, p := range requestProblems(op, call) {
			c.t.Errorf("%s (%s): the test's request: %s", name, call.op, p)
		}
	}
	resp, body := do(c.t, call.method, call.url, call.bearer, call.contentType, call.body)
	if resp.StatusCode != call.status {
		c.t.Fatalf("%s: status %d, want %d: %s", name, resp.StatusCode, call.status, body)
	}
	for _, p := range responseProblems(op, resp, body) {
		c.t.Errorf("%s (%s): %s", name, call.op, p)
	}
	return body
}

// requestProblems checks a request's body against its operation.
func requestProblems(op *openapi3.Operation, call agsCall) []string {
	if call.body == "" || op.RequestBody == nil || op.RequestBody.Value == nil {
		return nil
	}
	mt := op.RequestBody.Value.Content.Get(call.contentType)
	if mt == nil {
		return []string{fmt.Sprintf("Content-Type %q is not one the description takes: %v", call.contentType, slices.Sorted(maps.Keys(op.RequestBody.Value.Content)))}
	}
	return schemaProblems(mt, call.body, openapi3.VisitAsRequest())
}

// responseProblems checks a response against its operation: a status the
// description gives for it (or, for an error, one of beyondDescription),
// then a media type and a body it gives for that status.
func responseProblems(op *openapi3.Operation, resp *http.Response, body string) []string {
	ref := op.Responses.Status(resp.StatusCode)
	if ref == nil {
		ref = op.Responses.Default()
	}
	if ref == nil || ref.Value == nil {
		if _, ok := beyondDescription[resp.StatusCode]; ok && resp.StatusCode >= 400 {
			return nil
		}
		return []string{fmt.Sprintf("status %d is not one the description gives", resp.StatusCode)}
	}
	content := ref.Value.Content
	if len(content) == 0 {
		return nil // the description gives no body for this status
	}
	ct := resp.Header.Get("Content-Type")
	mt := content.Get(ct)
	if mt == nil {
		return []string{fmt.Sprintf("Content-Type %q is not one the description gives for status %d: %v", ct, resp.StatusCode, slices.Sorted(maps.Keys(content)))}
	}
	return schemaProblems(mt, body, openapi3.VisitAsResponse())
}

// schemaProblems checks a JSON body against a media type's schema.
func schemaProblems(mt *openapi3.MediaType, body string, as openapi3.SchemaValidationOption) []string {
	if mt.Schema == nil || mt.Schema.Value == nil {
		return nil
	}
	var v any
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		return []string{"the body is not JSON: " + err.Error()}
	}
	if err := mt.Schema.Value.VisitJSON(v, openapi3.MultiErrors(), as, formats); err != nil {
		return []string{"the body does not match the description's schema: " + err.Error()}
	}
	return nil
}

// formats checks the string formats the description uses as OpenAPI 3.0
// defines them, whatever kin-openapi checks by default: date-time is RFC
// 3339's date-time, a real one, and uri an absolute URI.
var formats = openapi3.WithStringFormatValidators(map[string]openapi3.StringFormatValidator{
	"date-time": openapi3.NewCallbackValidator(func(s string) error {
		_, err := time.Parse(time.RFC3339Nano, s)
		return err
	}),
	"uri": openapi3.NewCallbackValidator(func(s string) error {
		u, err := url.Parse(s)
		if err == nil && !u.IsAbs() {
			err = fmt.Errorf("%q is not an absolute URI", s)
		}
		return err
	}),
})

// Greenroom's grade passback answers as 1EdTech's OpenAPI description of
// AGS 2.0 says (AGS-06): every operation, with the statuses, media types and
// bodies the description gives, for calls that succeed and calls Greenroom
// refuses. The description's paths are illustrations, so each call names
// its operation.
func TestAGSMatchesOpenAPI(t *testing.T) {
	ops := agsDescription(t)
	_, platform := startAGS(t)
	items := platform + "/ags/c1/lineitems"
	full := accessToken(t, platform, "t1", services.ScopeLineItem, services.ScopeScore, services.ScopeResultReadOnly)
	lineItemsOnly := accessToken(t, platform, "t1", services.ScopeLineItem)
	scoresOnly := accessToken(t, platform, "t2", services.ScopeScore)
	c := &conformance{t: t, ops: ops, seen: map[string]int{}}

	// Line items: the container, filtered and paged; one created, read,
	// replaced and deleted.
	c.do(agsCall{op: "LineItems.GET", method: http.MethodGet, url: items, bearer: full, status: http.StatusOK})
	c.do(agsCall{op: "LineItems.GET", method: http.MethodGet, url: items + "?limit=1", bearer: full, status: http.StatusOK})
	c.do(agsCall{op: "LineItems.GET", method: http.MethodGet, url: items + "?resource_link_id=quiz&tag=grade&resource_id=quiz-1", bearer: full, status: http.StatusOK})
	created := c.do(agsCall{
		op: "LineItems.POST", method: http.MethodPost, url: items, bearer: full, contentType: services.MediaLineItem, status: http.StatusCreated,
		body: `{"label":"Essay","scoreMaximum":20,"resourceId":"essay-1","tag":"grade","startDateTime":"2026-12-01T09:00:00Z","endDateTime":"2026-12-08T17:00:00.000+02:00"}`,
	})
	var item struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(created), &item); err != nil || !strings.HasPrefix(item.ID, items+"/") {
		t.Fatalf("the new line item's id: %v %q", err, created)
	}
	c.do(agsCall{op: "LineItem.GET", method: http.MethodGet, url: item.ID, bearer: full, status: http.StatusOK})
	c.do(agsCall{
		op: "LineItems.PUT", method: http.MethodPut, url: item.ID, bearer: full, contentType: services.MediaLineItem, status: http.StatusOK,
		body: `{"label":"Essay (final)","scoreMaximum":25,"resourceId":"essay-1","tag":"grade"}`,
	})

	// Scores, the second older than the first, which Greenroom ignores; then
	// results, all, one user's and paged.
	now := time.Now().UTC()
	score := func(at time.Time) string {
		return `{"userId":"u1","scoreGiven":18,"scoreMaximum":25,"activityProgress":"Completed","gradingProgress":"FullyGraded",` +
			`"comment":"Well argued.","timestamp":"` + at.Format("2006-01-02T15:04:05.000Z07:00") + `"}`
	}
	for _, at := range []time.Time{now, now.Add(-time.Hour)} {
		c.do(agsCall{op: "Scores.POST", method: http.MethodPost, url: item.ID + "/scores", bearer: full, contentType: services.MediaScore, body: score(at), status: http.StatusNoContent})
	}
	for _, q := range []string{"", "?user_id=u1", "?limit=1"} {
		c.do(agsCall{op: "Results.GET", method: http.MethodGet, url: item.ID + "/results" + q, bearer: full, status: http.StatusOK})
	}
	c.do(agsCall{op: "LineItem.DELETE", method: http.MethodDelete, url: item.ID, bearer: full, status: http.StatusNoContent})

	// What Greenroom refuses.
	for _, call := range []agsCall{
		{op: "LineItems.GET", method: http.MethodGet, url: items, status: http.StatusUnauthorized},
		{op: "LineItems.GET", method: http.MethodGet, url: items, bearer: scoresOnly, status: http.StatusForbidden},
		{op: "LineItem.GET", method: http.MethodGet, url: item.ID, bearer: full, status: http.StatusNotFound},
		{op: "LineItems.POST", method: http.MethodPost, url: items, bearer: full, contentType: services.MediaLineItem, status: http.StatusBadRequest, invalid: true,
			body: `{"scoreMaximum":5}`},
		{op: "LineItems.POST", method: http.MethodPost, url: items, bearer: full, contentType: services.MediaLineItem, status: http.StatusBadRequest, invalid: true,
			body: `{"label":"Quiz","scoreMaximum":5,"startDateTime":"next week"}`},
		{op: "LineItems.POST", method: http.MethodPost, url: items, bearer: full, contentType: services.MediaLineItem, status: http.StatusNotFound,
			body: `{"label":"Quiz","scoreMaximum":5,"resourceLinkId":"no-such-link"}`},
		{op: "Scores.POST", method: http.MethodPost, url: items + "/1/scores", bearer: lineItemsOnly, contentType: services.MediaScore, body: score(now), status: http.StatusForbidden},
		{op: "Scores.POST", method: http.MethodPost, url: items + "/1/scores", bearer: full, contentType: services.MediaScore, status: http.StatusBadRequest, invalid: true,
			body: `{"userId":"u1"}`},
	} {
		c.do(call)
	}

	// Every operation in the description was called, so none goes unchecked.
	for _, id := range slices.Sorted(maps.Keys(ops)) {
		if c.seen[id] == 0 {
			t.Errorf("the test does not call %s", id)
		}
	}
}

// The check catches what it is there to catch: a gate that cannot fail
// proves nothing. Each response breaks 1EdTech's description of
// LineItem.GET in one way, except those Greenroom may send.
func TestAGSCheckCatchesMistakes(t *testing.T) {
	op := agsDescription(t)["LineItem.GET"]
	if op == nil {
		t.Fatal("the description has no LineItem.GET")
	}
	const item = `"id":"http://localhost:7357/ags/c1/lineitems/1","label":"Quiz","scoreMaximum":10`
	for name, c := range map[string]struct {
		status      int
		contentType string
		body        string
		want        string // in the problem; empty for none
	}{
		"conforms":          {200, services.MediaLineItem, `{` + item + `,"startDateTime":"2026-12-01T09:00:00Z"}`, ""},
		"no id":             {200, services.MediaLineItem, `{"label":"Quiz","scoreMaximum":10}`, "is missing"},
		"zero maximum":      {200, services.MediaLineItem, `{"id":"http://localhost:7357/ags/c1/lineitems/1","label":"Quiz","scoreMaximum":0}`, "scoreMaximum"},
		"no such day":       {200, services.MediaLineItem, `{` + item + `,"startDateTime":"2026-02-30T09:00:00Z"}`, "startDateTime"},
		"relative id":       {200, services.MediaLineItem, `{"id":"/ags/c1/lineitems/1","label":"Quiz","scoreMaximum":10}`, "^https?://"},
		"long tag":          {200, services.MediaLineItem, `{` + item + `,"tag":"` + strings.Repeat("t", 257) + `"}`, "tag"},
		"plain JSON":        {200, "application/json", `{` + item + `}`, `Content-Type "application/json"`},
		"unlisted success":  {202, "", "", "status 202"},
		"a missing scope":   {403, "application/json", `{"error":"x"}`, ""},
		"an unlisted error": {418, "application/json", `{"error":"x"}`, "status 418"},
	} {
		resp := &http.Response{StatusCode: c.status, Header: http.Header{}}
		if c.contentType != "" {
			resp.Header.Set("Content-Type", c.contentType)
		}
		problems := strings.Join(responseProblems(op, resp, c.body), "; ")
		switch {
		case c.want == "" && problems != "":
			t.Errorf("%s: %s", name, problems)
		case c.want != "" && !strings.Contains(problems, c.want):
			t.Errorf("%s: problems %q, want one about %s", name, problems, c.want)
		}
	}
}
