package services

import (
	"encoding/json"
	"fmt"
	"math"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/scenario"
)

// Grade passback scopes and media types (AGS 2.0).
const (
	ScopeLineItem         = "https://purl.imsglobal.org/spec/lti-ags/scope/lineitem"
	ScopeLineItemReadOnly = "https://purl.imsglobal.org/spec/lti-ags/scope/lineitem.readonly"
	ScopeResultReadOnly   = "https://purl.imsglobal.org/spec/lti-ags/scope/result.readonly"
	ScopeScore            = "https://purl.imsglobal.org/spec/lti-ags/scope/score"

	MediaLineItem          = "application/vnd.ims.lis.v2.lineitem+json"
	MediaLineItemContainer = "application/vnd.ims.lis.v2.lineitemcontainer+json"
	MediaScore             = "application/vnd.ims.lis.v1.score+json"
	MediaResultContainer   = "application/vnd.ims.lis.v2.resultcontainer+json"
)

// AGSScopes are the grade passback scopes.
var AGSScopes = []string{ScopeLineItem, ScopeLineItemReadOnly, ScopeResultReadOnly, ScopeScore}

// maxPage is the most line items or results one response holds.
const maxPage = 100

// LineItem is a column in a context's gradebook, owned by one tool.
type LineItem struct {
	ID string
	// URL is the line item's URL, which is also its id in AGS.
	URL            string
	Tool           string
	Context        string
	Label          string
	ScoreMaximum   float64
	ResourceLinkID string
	ResourceID     string
	Tag            string
	StartDateTime  string
	EndDateTime    string
	GradesReleased *bool
	// Scores holds every score accepted for each user, oldest first.
	Scores map[string][]Score
}

// Score is one score update a tool posted for a user (AGS score service).
type Score struct {
	UserID           string          `json:"userId"`
	ScoreGiven       *float64        `json:"scoreGiven,omitempty"`
	ScoreMaximum     *float64        `json:"scoreMaximum,omitempty"`
	Comment          string          `json:"comment,omitempty"`
	Timestamp        string          `json:"timestamp"`
	ActivityProgress string          `json:"activityProgress"`
	GradingProgress  string          `json:"gradingProgress"`
	ScoringUserID    string          `json:"scoringUserId,omitempty"`
	Submission       json.RawMessage `json:"submission,omitempty"`
	// At is Timestamp, parsed.
	At time.Time `json:"-"`
}

// Latest returns the user's last accepted score.
func (li *LineItem) Latest(user string) (Score, bool) {
	h := li.Scores[user]
	if len(h) == 0 {
		return Score{}, false
	}
	return h[len(h)-1], true
}

// lineItemJSON is the line item representation (application/vnd.ims.lis.v2.lineitem+json).
type lineItemJSON struct {
	ID             string   `json:"id,omitempty"`
	ScoreMaximum   *float64 `json:"scoreMaximum"`
	Label          string   `json:"label"`
	ResourceLinkID string   `json:"resourceLinkId,omitempty"`
	ResourceID     string   `json:"resourceId,omitempty"`
	Tag            string   `json:"tag,omitempty"`
	StartDateTime  string   `json:"startDateTime,omitempty"`
	EndDateTime    string   `json:"endDateTime,omitempty"`
	GradesReleased *bool    `json:"gradesReleased,omitempty"`
}

// resultJSON is one result (application/vnd.ims.lis.v2.resultcontainer+json).
type resultJSON struct {
	ID            string   `json:"id"`
	ScoreOf       string   `json:"scoreOf"`
	UserID        string   `json:"userId"`
	ResultScore   *float64 `json:"resultScore,omitempty"`
	ResultMaximum float64  `json:"resultMaximum"`
	Comment       string   `json:"comment,omitempty"`
}

// Gradebook holds the line items and scores of every context (AGS-01 to
// AGS-05). It is safe for concurrent use.
type Gradebook struct {
	sc   *scenario.Scenario
	base string // where the AGS endpoints are: base + "/{context}/lineitems"
	// added holds the resource links tools added through deep linking,
	// which line items may belong to as the scenario's links do.
	added *AddedLinks

	mu    sync.Mutex
	items []*LineItem
	next  int
}

// NewGradebook returns a gradebook with a line item for each graded link
// and each tool that has a grade passback scope. base is the URL the
// endpoints sit under; added, which may be nil, holds the resource links
// tools added through deep linking.
func NewGradebook(sc *scenario.Scenario, base string, added *AddedLinks) *Gradebook {
	g := &Gradebook{sc: sc, base: strings.TrimRight(base, "/"), added: added}
	for _, t := range sc.Tools {
		if !hasAny(t.ScopeURIs(), AGSScopes) {
			continue
		}
		for _, c := range sc.Contexts {
			for _, l := range c.Links {
				if l.ScoreMaximum > 0 {
					g.add(&LineItem{Tool: t.Name, Context: c.ID, Label: l.Title, ScoreMaximum: l.ScoreMaximum, ResourceLinkID: l.ID})
				}
			}
		}
	}
	return g
}

func (g *Gradebook) add(li *LineItem) {
	g.next++
	li.ID = strconv.Itoa(g.next)
	li.URL = g.LineItemsURL(li.Context) + "/" + li.ID
	li.Scores = map[string][]Score{}
	g.items = append(g.items, li)
}

// Declare creates the line item a tool declared with a resource link it
// added through deep linking (DL-03), and returns its URL. Its label is the
// declared one or, as Deep Linking 2.0 says, the resource link's title.
func (g *Gradebook) Declare(tool, context, link, title string, d DeclaredLineItem) string {
	li := &LineItem{
		Tool: tool, Context: context, Label: d.Label, ResourceLinkID: link,
		ResourceID: d.ResourceID, Tag: d.Tag, GradesReleased: d.GradesReleased,
	}
	if strings.TrimSpace(li.Label) == "" {
		li.Label = title
	}
	if d.ScoreMaximum != nil {
		li.ScoreMaximum = *d.ScoreMaximum
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.add(li)
	return li.URL
}

// LineItemsURL is the line item container of a context.
func (g *Gradebook) LineItemsURL(context string) string {
	return g.base + "/" + url.PathEscape(context) + "/lineitems"
}

// LinkLineItem returns the URL of the tool's only line item for a resource
// link, for the launch's endpoint claim; "" when there is none or several.
func (g *Gradebook) LinkLineItem(tool, context, link string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var found *LineItem
	for _, li := range g.items {
		if li.Tool == tool && li.Context == context && li.ResourceLinkID == link {
			if found != nil {
				return ""
			}
			found = li
		}
	}
	if found == nil {
		return ""
	}
	return found.URL
}

// Snapshot is a copy of a context's line items, for the gradebook view.
func (g *Gradebook) Snapshot(context string) []LineItem {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []LineItem
	for _, li := range g.items {
		if li.Context != context {
			continue
		}
		c := *li
		c.Scores = make(map[string][]Score, len(li.Scores))
		for u, h := range li.Scores {
			c.Scores[u] = slices.Clone(h)
		}
		out = append(out, c)
	}
	return out
}

// AGSCall is one call to the grade passback endpoints, after its token
// passed (TOK-04).
type AGSCall struct {
	Tool    string
	Context string
	// Item is the line item's ID, empty for the line item container.
	Item string
	// Op is "", "scores" or "results".
	Op          string
	Method      string
	Query       url.Values
	Accept      string
	ContentType string
	Body        []byte
	// URL is the URL called, without its query, for paging links.
	URL string
	// URLQuery, when set, is a query added to every service URL the reply
	// gives the tool, such as greenroom=4f2a (SVC-06).
	URLQuery string
}

// Reply is what a service call led to: the response, a title and summary
// for the event log, and every rule applied.
type Reply struct {
	Status      int
	ContentType string
	// Body is marshalled as JSON; nil means no body.
	Body any
	// Next is the URL of the next page, for a Link header.
	Next   string
	Title  string
	Detail string
	Checks []events.Check
	// Applied is false when the call changed nothing it should have, such
	// as a score older than the last one.
	Applied bool
}

// Scopes returns the scopes that allow a call: reading line items needs
// lineitem or lineitem.readonly, changing them lineitem, posting scores
// score, and reading results result.readonly.
func (c AGSCall) Scopes() []string {
	switch {
	case c.Op == "scores":
		return []string{ScopeScore}
	case c.Op == "results":
		return []string{ScopeResultReadOnly}
	case c.Method == http.MethodGet:
		return []string{ScopeLineItem, ScopeLineItemReadOnly}
	default:
		return []string{ScopeLineItem}
	}
}

// Serve handles one call.
func (g *Gradebook) Serve(call AGSCall, now time.Time) Reply {
	ctx, ok := g.sc.Context(call.Context)
	if !ok {
		return Reply{Status: http.StatusNotFound, Title: "Grade passback in an unknown context", Body: problem("There is no context " + call.Context + "."),
			Checks: []events.Check{unknownContext(call.Context)}}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	var li *LineItem
	if call.Item != "" {
		for _, it := range g.items {
			if it.ID == call.Item && it.Context == ctx.ID && it.Tool == call.Tool {
				li = it
			}
		}
		if li == nil {
			return Reply{
				Status: http.StatusNotFound, Title: fmt.Sprintf("%s line item %s", call.Method, call.Item),
				Body: problem("The tool has no line item " + call.Item + " in " + ctx.ID + "."),
				Checks: []events.Check{rule("line item", "is one of the tool's line items in this context", call.Item, "an id from the line item container", false,
					"Use the line item URLs Greenroom gave: the lineitem claim of a launch, or the id of an item from the lineitems URL.")},
			}
		}
	}
	switch {
	case call.Op == "scores" && call.Method == http.MethodPost:
		return g.postScore(call, ctx, li, now)
	case call.Op == "results" && call.Method == http.MethodGet:
		return g.getResults(call, li)
	case call.Op != "":
		return methodNotAllowed(call)
	case call.Item == "" && call.Method == http.MethodGet:
		return g.listItems(call, ctx)
	case call.Item == "" && call.Method == http.MethodPost:
		return g.writeItem(call, ctx, nil)
	case call.Method == http.MethodGet:
		r := Reply{Status: http.StatusOK, ContentType: MediaLineItem, Body: g.render(li, call.URLQuery), Applied: true,
			Title: "GET line item " + li.Label, Detail: "Answered the line item."}
		r.Checks = append(r.Checks, accepts(call.Accept, MediaLineItem))
		return r
	case call.Method == http.MethodPut:
		return g.writeItem(call, ctx, li)
	case call.Method == http.MethodDelete:
		g.items = slices.DeleteFunc(g.items, func(it *LineItem) bool { return it == li })
		return Reply{Status: http.StatusNoContent, Applied: true, Title: "DELETE line item " + li.Label, Detail: "Deleted the line item and its scores."}
	}
	return methodNotAllowed(call)
}

func methodNotAllowed(call AGSCall) Reply {
	return Reply{Status: http.StatusMethodNotAllowed, Title: call.Method + " on a grade passback endpoint", Body: problem("This endpoint does not take " + call.Method + ".")}
}

func problem(msg string) map[string]string { return map[string]string{"error": msg} }

// unknownContext is the rule a call to a context Greenroom does not have breaks.
func unknownContext(context string) events.Check {
	return rule("context", "is a context Greenroom has", context, "the context of a launch", false,
		"Use the service URLs from the launch's claims as they are, instead of building them.")
}

// WithQuery adds a query to a URL, after any query it has.
func WithQuery(u, query string) string {
	switch {
	case query == "":
		return u
	case strings.Contains(u, "?"):
		return u + "&" + query
	default:
		return u + "?" + query
	}
}

// render is a line item as the tool sees it, its id with the query a call
// adds to service URLs.
func (g *Gradebook) render(li *LineItem, query string) lineItemJSON {
	maximum := li.ScoreMaximum
	return lineItemJSON{
		ID: WithQuery(li.URL, query), ScoreMaximum: &maximum, Label: li.Label, ResourceLinkID: li.ResourceLinkID,
		ResourceID: li.ResourceID, Tag: li.Tag, StartDateTime: li.StartDateTime, EndDateTime: li.EndDateTime, GradesReleased: li.GradesReleased,
	}
}

// listItems answers GET on the line item container: the tool's line items in
// the context, filtered and paged (AGS-01).
func (g *Gradebook) listItems(call AGSCall, ctx *scenario.Context) Reply {
	q := call.Query
	var matched []lineItemJSON
	for _, li := range g.items {
		if li.Context != ctx.ID || li.Tool != call.Tool ||
			(q.Get("resource_link_id") != "" && li.ResourceLinkID != q.Get("resource_link_id")) ||
			(q.Get("resource_id") != "" && li.ResourceID != q.Get("resource_id")) ||
			(q.Get("tag") != "" && li.Tag != q.Get("tag")) {
			continue
		}
		matched = append(matched, g.render(li, call.URLQuery))
	}
	page, next, checks := paginate(matched, call.Query, call.URL, 0)
	r := Reply{
		Status: http.StatusOK, ContentType: MediaLineItemContainer, Body: page, Next: next, Applied: true,
		Title:  "GET line items in " + ctx.ID,
		Detail: fmt.Sprintf("Answered %d of %d line items.", len(page), len(matched)),
	}
	r.Checks = append(append(r.Checks, accepts(call.Accept, MediaLineItemContainer)), checks...)
	return r
}

// paginate cuts items to the limit and page in a call's query, and returns
// the URL of the next page: base with the call's query, filters included,
// and the next page number. A page holds at most most items, whatever limit
// asks for; zero means 100.
func paginate[T any](items []T, query url.Values, base string, most int) (page []T, next string, checks []events.Check) {
	if most <= 0 || most > maxPage {
		most = maxPage
	}
	limit := most
	if raw := query.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			checks = append(checks, rule("limit", "is a positive whole number", raw, "such as 10", false, "Send limit as a whole number above 0, or leave it out."))
		} else {
			limit = min(n, most)
		}
	}
	p := 1
	if raw := query.Get("page"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			p = n
		}
	}
	from := min((p-1)*limit, len(items))
	to := min(from+limit, len(items))
	page = items[from:to]
	if page == nil {
		page = []T{}
	}
	if to < len(items) {
		q := url.Values{}
		for k, v := range query {
			q[k] = v
		}
		q.Set("page", strconv.Itoa(p+1))
		q.Set("limit", strconv.Itoa(limit))
		next = base + "?" + q.Encode()
	}
	return page, next, checks
}

// maxIdentifier is the longest resourceId or tag a line item may have, in
// characters (AGS 2.0, sections 3.2.10 and 3.2.11).
const maxIdentifier = 256

// writeItem creates a line item (POST on the container) or replaces one (PUT).
func (g *Gradebook) writeItem(call AGSCall, ctx *scenario.Context, li *LineItem) Reply {
	verb := "POST line item"
	if li != nil {
		verb = "PUT line item " + li.Label
	}
	r := Reply{Title: verb + " in " + ctx.ID}
	add := func(c events.Check) bool { r.Checks = append(r.Checks, c); return c.OK }
	r.Checks = append(r.Checks, contentType(call.ContentType, MediaLineItem))

	var in lineItemJSON
	err := json.Unmarshal(call.Body, &in)
	if !add(rule("body", "is a line item in JSON", errText(err), "a JSON object with label and scoreMaximum", err == nil,
		"Send the line item as a JSON object, such as {\"label\": \"Quiz 1\", \"scoreMaximum\": 10}.")) {
		return r.refuse(http.StatusBadRequest, "The body is not a line item in JSON.")
	}
	add(rule("label", "is not blank", in.Label, "a name for the gradebook column", strings.TrimSpace(in.Label) != "",
		"Give every line item a label: it is the column's name in the gradebook."))
	add(rule("scoreMaximum", "is a number above 0", number(in.ScoreMaximum), "above 0", in.ScoreMaximum != nil && *in.ScoreMaximum > 0 && !math.IsInf(*in.ScoreMaximum, 0),
		"Set scoreMaximum to the most points the activity gives, such as 10."))
	// Greenroom answers with the line item as the tool sent it, so what it
	// keeps must fit 1EdTech's schema for line items (AGS-06).
	for _, f := range []struct{ name, value string }{{"startDateTime", in.StartDateTime}, {"endDateTime", in.EndDateTime}} {
		_, err := time.Parse(time.RFC3339Nano, f.value)
		add(rule(f.name, "is left out or is a date and time with a time zone", f.value, "such as 2026-12-01T09:00:00Z", f.value == "" || err == nil,
			"Write "+f.name+" as an ISO 8601 date and time with a time zone, such as 2026-12-01T09:00:00Z, or leave it out."))
	}
	for _, f := range []struct{ name, value string }{{"resourceId", in.ResourceID}, {"tag", in.Tag}} {
		n := utf8.RuneCountInString(f.value)
		add(rule(f.name, "is at most 256 characters", fmt.Sprintf("%d characters", n), "256 characters or fewer", n <= maxIdentifier,
			"Shorten "+f.name+" to 256 characters or fewer, as AGS allows."))
	}
	if in.ResourceLinkID != "" {
		_, known := ctx.Link(in.ResourceLinkID)
		if l, ok := g.added.ResourceLink(ctx.ID, in.ResourceLinkID); ok && l.Tool == call.Tool {
			known = true // a link the tool added through deep linking
		}
		if !add(rule("resourceLinkId", "is a resource link in this context", in.ResourceLinkID, "a resource_link id from a launch in "+ctx.ID, known,
			"Use the resource link ID from a launch in this context, or leave resourceLinkId out.")) {
			return r.refuse(http.StatusNotFound, "There is no resource link "+in.ResourceLinkID+" in "+ctx.ID+".")
		}
	}
	if li != nil {
		add(rule("id", "is left out or is the line item's URL", in.ID, li.URL, in.ID == "" || in.ID == li.URL || in.ID == WithQuery(li.URL, call.URLQuery),
			"Leave id out of a PUT, or send the URL you PUT to."))
		add(rule("resourceLinkId", "does not change", in.ResourceLinkID, li.ResourceLinkID, in.ResourceLinkID == "" || in.ResourceLinkID == li.ResourceLinkID,
			"Send the resourceLinkId the line item has, or leave it out: a tool must not move a line item to another link."))
	}
	for _, c := range r.Checks {
		if !c.OK && c.Param != "Content-Type" {
			return r.refuse(http.StatusBadRequest, "The line item was refused: "+c.Param+" "+c.Rule+".")
		}
	}
	created := li == nil
	if created {
		li = &LineItem{Tool: call.Tool, Context: ctx.ID}
		g.add(li)
	}
	li.Label, li.ScoreMaximum, li.ResourceID, li.Tag = in.Label, *in.ScoreMaximum, in.ResourceID, in.Tag
	li.StartDateTime, li.EndDateTime, li.GradesReleased = in.StartDateTime, in.EndDateTime, in.GradesReleased
	if in.ResourceLinkID != "" {
		li.ResourceLinkID = in.ResourceLinkID
	}
	r.Status, r.ContentType, r.Body, r.Applied = http.StatusOK, MediaLineItem, g.render(li, call.URLQuery), true
	r.Detail = "Replaced the line item " + li.Label + "."
	if created {
		r.Status, r.Detail = http.StatusCreated, "Created the line item "+li.Label+" as "+li.URL+"."
	}
	return r
}

func (r Reply) refuse(status int, msg string) Reply {
	r.Status, r.Body, r.Detail = status, problem(msg), "Refused: "+msg
	return r
}

// RuleNewerScore is the rule that a score is newer than the user's last one.
// A platform ignores a score that is not, by design: a tool may send the
// same score again safely. So SVC-04 does not count it against the tool.
const RuleNewerScore = "is later than the last score accepted for this user"

// Score progress values (AGS 2.0, sections 3.4.7 and 3.4.8).
var (
	activityProgress = []string{"Initialized", "Started", "InProgress", "Submitted", "Completed"}
	gradingProgress  = []string{"FullyGraded", "Pending", "PendingManual", "Failed", "NotReady"}
)

// postScore accepts a score for a user (AGS-03).
func (g *Gradebook) postScore(call AGSCall, ctx *scenario.Context, li *LineItem, now time.Time) Reply {
	r := Reply{Title: "POST score to " + li.Label}
	add := func(c events.Check) bool { r.Checks = append(r.Checks, c); return c.OK }
	r.Checks = append(r.Checks, contentType(call.ContentType, MediaScore))

	var sc Score
	err := json.Unmarshal(call.Body, &sc)
	if !add(rule("body", "is a score in JSON", errText(err), "a JSON object with userId, timestamp, activityProgress and gradingProgress", err == nil,
		"Send the score as a JSON object with userId, timestamp, activityProgress and gradingProgress, and scoreGiven with scoreMaximum for a grade.")) {
		return r.refuse(http.StatusBadRequest, "The body is not a score in JSON.")
	}
	if u, ok := g.sc.User(sc.UserID); ok {
		r.Title = "POST score for " + u.Name + " to " + li.Label
	}
	_, member := g.sc.Membership(ctx.ID, sc.UserID)
	add(rule("userId", "is a member of the context", sc.UserID, "the sub of a launch in "+ctx.ID, member,
		"Set userId to the user's LTI user ID: the sub claim of their launch, or user_id from the roster."))
	at, precise, terr := timestamp(sc.Timestamp)
	add(rule("timestamp", "is an ISO 8601 time with a time zone", sc.Timestamp, "such as 2026-12-01T09:00:00.000Z", terr == nil,
		"Set timestamp to when the score changed, with a time zone, such as 2026-12-01T09:00:00.000Z."))
	add(rule("activityProgress", "is one of the AGS values", sc.ActivityProgress, strings.Join(activityProgress, ", "), slices.Contains(activityProgress, sc.ActivityProgress),
		"Set activityProgress to one of "+strings.Join(activityProgress, ", ")+"."))
	add(rule("gradingProgress", "is one of the AGS values", sc.GradingProgress, strings.Join(gradingProgress, ", "), slices.Contains(gradingProgress, sc.GradingProgress),
		"Set gradingProgress to one of "+strings.Join(gradingProgress, ", ")+"."))
	if sc.ScoreGiven != nil {
		add(rule("scoreGiven", "is 0 or more", number(sc.ScoreGiven), "0 or more", *sc.ScoreGiven >= 0 && !math.IsInf(*sc.ScoreGiven, 0),
			"Send a score of 0 or more; scores above scoreMaximum are allowed, as extra credit."))
		add(rule("scoreMaximum", "is above 0 when scoreGiven is set", number(sc.ScoreMaximum), "above 0", sc.ScoreMaximum != nil && *sc.ScoreMaximum > 0 && !math.IsInf(*sc.ScoreMaximum, 0),
			"Send scoreMaximum with every scoreGiven: it is the denominator."))
	}
	for _, c := range r.Checks {
		if !c.OK && c.Param != "Content-Type" {
			return r.refuse(http.StatusBadRequest, "The score was refused: "+c.Param+" "+c.Rule+".")
		}
	}
	// Rules that do not stop the score.
	if terr == nil {
		add(rule("timestamp", "has sub-second precision", sc.Timestamp, "such as 2026-12-01T09:00:00.000Z", precise,
			"Send the timestamp with milliseconds or finer, as AGS requires, so two updates in one second keep their order."))
	}
	if last, ok := li.Latest(sc.UserID); ok && !at.After(last.At) {
		add(rule("timestamp", RuleNewerScore, sc.Timestamp, "after "+last.Timestamp, false,
			"Send a later timestamp with every update: Greenroom, like any platform, ignores a score that is not newer than the last one."))
		r.Status, r.Detail = http.StatusNoContent, "Ignored: the score is not newer than the last one accepted, at "+last.Timestamp+"."
		return r
	}
	sc.At = at
	li.Scores[sc.UserID] = append(li.Scores[sc.UserID], sc)
	r.Status, r.Applied = http.StatusNoContent, true
	r.Detail = "Accepted: " + describeScore(sc, li) + "."
	return r
}

func describeScore(sc Score, li *LineItem) string {
	if sc.ScoreGiven == nil {
		return fmt.Sprintf("no score (%s, %s); a score held before is cleared", sc.ActivityProgress, sc.GradingProgress)
	}
	v, _ := li.Scaled(sc)
	return fmt.Sprintf("%s of %s, which is %s of %s in the gradebook (%s, %s)",
		trim(*sc.ScoreGiven), trim(*sc.ScoreMaximum), trim(v), trim(li.ScoreMaximum), sc.ActivityProgress, sc.GradingProgress)
}

// Scaled returns a score on the line item's scale, as the gradebook shows
// it, or false when the score has no scoreGiven.
func (li *LineItem) Scaled(sc Score) (float64, bool) {
	if sc.ScoreGiven == nil || sc.ScoreMaximum == nil || *sc.ScoreMaximum <= 0 {
		return 0, false
	}
	return *sc.ScoreGiven / *sc.ScoreMaximum * li.ScoreMaximum, true
}

// getResults answers GET on a line item's results: each user's current
// result on the line item's scale (AGS-04).
func (g *Gradebook) getResults(call AGSCall, li *LineItem) Reply {
	users := make([]string, 0, len(li.Scores))
	for u := range li.Scores {
		users = append(users, u)
	}
	slices.Sort(users)
	var results []resultJSON
	for _, u := range users {
		if f := call.Query.Get("user_id"); f != "" && f != u {
			continue
		}
		sc, _ := li.Latest(u)
		v, ok := li.Scaled(sc)
		if !ok {
			continue // AGS 3.3.5: users with an empty result may be left out
		}
		results = append(results, resultJSON{
			ID: WithQuery(li.URL+"/results/"+url.PathEscape(u), call.URLQuery), ScoreOf: WithQuery(li.URL, call.URLQuery), UserID: u,
			ResultScore: &v, ResultMaximum: li.ScoreMaximum, Comment: sc.Comment,
		})
	}
	page, next, checks := paginate(results, call.Query, call.URL, 0)
	r := Reply{
		Status: http.StatusOK, ContentType: MediaResultContainer, Body: page, Next: next, Applied: true,
		Title:  "GET results of " + li.Label,
		Detail: fmt.Sprintf("Answered %d of %d results.", len(page), len(results)),
	}
	r.Checks = append(append(r.Checks, accepts(call.Accept, MediaResultContainer)), checks...)
	return r
}

// accepts records whether the Accept header asks for the media type. It does
// not stop the call (SVC-03 reports it).
func accepts(header, media string) events.Check {
	ok := false
	for _, part := range strings.Split(header, ",") {
		if mt, _, err := mime.ParseMediaType(strings.TrimSpace(part)); err == nil && (mt == media || mt == "*/*") {
			ok = true
		}
	}
	return rule("Accept", "asks for "+media, header, media, ok, "Send Accept: "+media+".")
}

// contentType records whether the body has the media type. Other JSON is
// still read (SVC-03 reports it).
func contentType(header, media string) events.Check {
	mt, _, _ := mime.ParseMediaType(header)
	return rule("Content-Type", "is "+media, header, media, mt == media, "Send Content-Type: "+media+".")
}

// timestamp parses an AGS timestamp: ISO 8601 with a time zone, such as
// 2017-04-16T18:54:36.736+00:00, ...Z or ...+00. precise reports whether it
// has sub-second precision.
func timestamp(s string) (t time.Time, precise bool, err error) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999-07"} {
		if t, err = time.Parse(layout, s); err == nil {
			return t, strings.Contains(s, "."), nil
		}
	}
	return time.Time{}, false, err
}

func number(v *float64) string {
	if v == nil {
		return "missing"
	}
	return trim(*v)
}

func trim(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func hasAny(have, want []string) bool {
	for _, w := range want {
		if slices.Contains(have, w) {
			return true
		}
	}
	return false
}
