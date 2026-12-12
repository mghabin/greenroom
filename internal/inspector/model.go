package inspector

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/lti"
	"github.com/mghabin/greenroom/internal/core/scenario"
)

// Section is one of the inspector's sections (UI-02).
type Section string

// The sections, in the order the navigation lists them.
const (
	SectionLaunches  Section = "launches"
	SectionServices  Section = "services"
	SectionTests     Section = "tests"
	SectionRoster    Section = "roster"
	SectionGradebook Section = "gradebook"
	SectionKeys      Section = "keys"
	SectionScenario  Section = "scenario"
)

// NavItem is one entry in the section list.
type NavItem struct {
	Section Section
	Label   string
	Href    string
	// Key is the letter that, after g, switches to the section (UI-05).
	Key string
}

// Shell is what every full page shares: the top bar, the sections and the
// timeline of exchanges.
type Shell struct {
	// Title names the page, as in "Keys" or an exchange's title.
	Title    string
	Version  string
	Platform string
	Nav      []NavItem
	// Section is the active section; empty when showing an exchange.
	Section Section
	// Timeline lists exchanges, newest first.
	Timeline []events.Exchange
	// Palette is where the command palette can go besides the sections, the
	// exchanges in the timeline and its own actions. Only full pages carry
	// it (UI-05).
	Palette []PaletteItem
}

// PaletteItem is a place the command palette can go.
type PaletteItem struct {
	Label string
	// Group says what kind of place it is, as in "Course" or "Check".
	Group string
	Href  string
}

// Home is the Launches section: launch buttons, registration values and the
// last exchange (UI-01).
type Home struct {
	Platform string
	// Tools lets the user pick a tool when the scenario has more than one.
	Tools   []Choice
	Tool    string
	Courses []Course
	Regs    []Registration
	Last    *events.Exchange
	// LastRun is the last run of the checks from the inspector, if any.
	LastRun *TestRun
	// DeepLinkingHint says how to turn deep linking on; empty when the tool
	// takes deep linking requests.
	DeepLinkingHint string
}

// Services is the Services section for one tool: how it gets an access
// token, the scopes it may ask for, where each course's services are, and
// the tokens and calls in the event log (UI-02).
type Services struct {
	// Tools, when the scenario has several, picks the tool to show.
	Tools []Choice
	Tool  string
	// TokenURL is the token endpoint; the client assertion's aud names it.
	TokenURL      string
	AssertionType string
	// ClientID is the client assertion's iss and sub.
	ClientID string
	// Key says which key verifies the tool's client assertions; empty when
	// the scenario gives none, and every token request fails.
	Key      string
	Lifetime time.Duration
	Scopes   []ServiceScope
	Courses  []ServiceCourse
	// Tokens are the latest access tokens issued to the tool, the latest
	// first; MoreTokens counts the older ones left out.
	Tokens     []ServiceToken
	MoreTokens int
	// Calls are the latest token requests and service calls from the tool,
	// or from callers Greenroom could not tell, the latest first.
	Calls []events.Exchange
}

// ServiceScope is a scope the tool is registered for.
type ServiceScope struct {
	URI string
	// Alias is the scope's short name in the scenario; empty when the
	// scenario gives the full URI.
	Alias string
	// Allows says what the scope lets the tool do.
	Allows string
}

// ServiceCourse is where one course's services are for the tool. A URL is
// empty when the tool's scopes leave it out of launches.
type ServiceCourse struct {
	Title       string
	LineItems   string
	Memberships string
}

// ServiceToken is an access token Greenroom issued to the tool.
type ServiceToken struct {
	Issued  time.Time
	Expires time.Time
	Expired bool
	Scopes  []string
	// Calls counts the service calls made with the token that the event log
	// still holds.
	Calls int
	// Request is the exchange of the token request that issued the token;
	// empty once the event log no longer holds it.
	Request string
}

// Tests is the Tests section: the check catalogue by suite, the latest
// result of each check against the tool, and buttons to run them (UI-02).
type Tests struct {
	// Tools, when the scenario has several, picks the tool the checks run against.
	Tools []Choice
	Tool  string
	// Run is the run in progress, or the last one; nil before the first.
	Run *TestRun
	// Busy names the tool another run is checking, which keeps a new run from starting.
	Busy   string
	Suites []TestSuite
}

// Running reports whether a run is in progress, of this tool or another.
func (t Tests) Running() bool { return t.Busy != "" || (t.Run != nil && !t.Run.Done) }

// TestSuite is one suite of checks.
type TestSuite struct {
	// ID names the suite in the run form, as in "core".
	ID     string
	Name   string
	Intro  string
	Checks []TestCheck
}

// TestCheck is one check and its latest result against the tool.
type TestCheck struct {
	ID       string
	Title    string
	Severity string
	// Status is the latest result: passed, failed, inconclusive, skipped or
	// error; running or queued while a run includes it; empty before any.
	Status string
	// Blocks reports whether the result fails a run without --strict.
	Blocks bool
	// Warning marks a failed or inconclusive check of severity warning,
	// which fails a run only with --strict.
	Warning bool
	// Expected marks a failed or inconclusive result the scenario's
	// baseline expects, which does not fail a run (CHK-06).
	Expected bool
	Reason   string
	// Baseline is what the baseline says of the result, such as that it
	// expects the failure until a date, or that its entry can go.
	Baseline string
	// Exchanges are the event log entries of the check's launches.
	Exchanges []string
	// At is when the result came; zero for none.
	At time.Time
}

// TestRun is a run of the checks against one tool.
type TestRun struct {
	Tool    string
	Started time.Time
	Done    bool
	// Finished and Total count the checks.
	Finished, Total int
	// Summary is the run's summary line, as the command line prints it, once done.
	Summary string
	// OK reports whether the run passed, once done.
	OK bool
}

// TestDetail is one check's page: what it does, why, how to pass it, and
// its latest result against the tool.
type TestDetail struct {
	Tool string
	// Tools, when the scenario has several, picks the tool.
	Tools    []Choice
	Check    TestCheck
	Suite    string
	What     string
	Why      string
	Fix      string
	Basis    []BasisLink
	Launches []string
	// Running is set while any run is in progress.
	Running bool
}

// BasisLink is a public rule a check comes from.
type BasisLink struct {
	Name, Title, URL string
}

// Choice is a link that selects one of several things, such as a tool or a course.
type Choice struct {
	Name     string
	Href     string
	Selected bool
}

// Course is a context with its resource links and who can launch them.
type Course struct {
	ID         string
	Label      string
	Title      string
	RosterHref string
	Links      []CourseLink
	// DeepLinking is a deep linking request for each member, when the tool
	// takes them (DL-01).
	DeepLinking []Launch
}

// CourseLink is a resource link with one launch per member: one of the
// scenario's, or one the tool added through deep linking (DL-03).
type CourseLink struct {
	ID       string
	Title    string
	Launches []Launch
	// Added says where a link came from when it is not the scenario's, and
	// Graded names the line item it came with.
	Added, Graded string
	// URL is set for a plain link a tool added, which opens rather than launches.
	URL string
}

// Launch is one person launching one link, in a browser tab or headless.
type Launch struct {
	Name  string
	Roles string
	// BrowserHref starts the launch in a new tab.
	BrowserHref string
	// Tool, Context, User, Link and MessageType are the headless launch
	// form's fields.
	Tool, Context, User, Link, MessageType string
	// WithActions offers a headless launch that also runs the tool's
	// after_launch actions (CFG-08).
	WithActions bool
}

// Registration is what a tool needs to know about Greenroom.
type Registration struct {
	Tool          string
	Issuer        string
	ClientID      string
	DeploymentIDs []string
	AuthURL       string
	JWKSURL       string
	TokenURL      string
	LoginURL      string
	LoginMethod   string
	LaunchURL     string
	RedirectURIs  []string
}

// Roster is one context's members (the Roster section).
type Roster struct {
	Courses []Choice // one link per context; Selected marks this one
	Course  Course
	Members []Member
}

// Member is a person in a context with their roles, short and as URIs.
type Member struct {
	ID       string
	Name     string
	Email    string
	Roles    []string
	RoleURIs []string
}

// Gradebook is one context's line items and the grades tools posted to them
// (the Gradebook section, AGS-05).
type Gradebook struct {
	Courses []Choice // one link per context; Selected marks this one
	Course  Course
	Columns []GradeColumn
	Rows    []GradeRow
}

// GradeColumn is a line item.
type GradeColumn struct {
	Label string
	Tool  string
	URL   string
	// Maximum is the line item's scoreMaximum, written out.
	Maximum string
	// Link is the resource link the line item belongs to, if any.
	Link string
}

// GradeRow is one member's grades, one cell per column.
type GradeRow struct {
	Name   string
	UserID string
	Cells  []GradeCell
}

// GradeCell is a member's result in one line item: the latest score and
// every score before it, oldest first.
type GradeCell struct {
	// Score is the latest score on the line item's scale, such as "8 / 10";
	// empty when the latest update holds no score.
	Score    string
	Progress string
	History  []GradeEvent
}

// GradeEvent is one score a tool posted.
type GradeEvent struct {
	At       string
	Score    string
	Progress string
	Comment  string
}

// Keys is the platform's signing key (the Keys section).
type Keys struct {
	// Kid is the key that signs.
	Kid     string
	Alg     string
	JWKSURL string
	// JWK is the key set as published, pretty-printed.
	JWK string
	// Retiring are the keys a rotation replaced that the key set still
	// publishes, newest first (KEY-02).
	Retiring []RetiringKey
	// DefaultKeep is how long a rotation keeps the replaced key unless told
	// otherwise, such as "5m0s".
	DefaultKeep string
}

// RunReport is a run of the checks as one self-contained HTML page, for a
// bug report (UI-07).
type RunReport struct {
	Version string
	// Scenario is where the scenario came from, such as its file.
	Scenario string
	Tool     string
	// ToolURL is the tool's login URL.
	ToolURL string
	Started time.Time
	// Summary is the run's summary line, as the command line prints it.
	Summary string
	OK      bool
	// Registration are the values the tool is registered with, labelled.
	Registration []Fact
	Results      []ReportResult
}

// Fact is a labelled value.
type Fact struct{ Label, Value string }

// ReportResult is one check's result in a report, with, when it did not
// pass, why it matters, how to fix it and the exchanges of its launches.
type ReportResult struct {
	Check     TestCheck
	Why, Fix  string
	Exchanges []events.Exchange
	// Details is set for a result the report explains in its own section.
	Details bool
}

// reportCSS is the inspector's stylesheet, which a report carries inline.
func reportCSS() string {
	css, err := fs.ReadFile(Assets(), "app.css")
	if err != nil {
		panic(err) // the embedded stylesheet always exists
	}
	return "<style>" + string(css) + "</style>"
}

// RetiringKey is a replaced key, published until Until.
type RetiringKey struct {
	Kid   string
	Until time.Time
}

// keepChoices are the rotate form's choices for how long to keep publishing
// the replaced key, as durations and labels.
var keepChoices = []struct{ Value, Label string }{
	{"0s", "No time: retire it now"},
	{"1m0s", "1 minute"},
	{"5m0s", "5 minutes, as long as an ID token lasts"},
	{"1h0m0s", "1 hour"},
}

// ScenarioView is the loaded scenario (the Scenario section).
type ScenarioView struct {
	Source   string
	Issuer   string
	Scenario *scenario.Scenario
}

// Field is a hidden input of an auto-submitting form.
type Field struct{ Name, Value string }

// DeepLinkingReturn is the page a tool's deep linking response lands on:
// what Greenroom added to the course, or why it added nothing (DL-02 to DL-04).
type DeepLinkingReturn struct {
	OK     bool
	Tool   string
	Course string
	// ExchangeHref opens the request's exchange in the inspector.
	ExchangeHref string
	// Messages are the tool's msg and errormsg, which are for the user.
	Messages []events.Fact
	// Failed are the checks the response failed.
	Failed []events.Check
	Added  []AddedItem
}

// Heading is the page's title.
func (v DeepLinkingReturn) Heading() string {
	switch {
	case !v.OK:
		return "Greenroom did not take this deep linking response"
	case len(v.Added) == 0:
		return v.Tool + " added nothing to " + v.Course
	}
	return fmt.Sprintf("%s added %s to %s", v.Tool, count(len(v.Added), "item"), v.Course)
}

// Lead says what the outcome means.
func (v DeepLinkingReturn) Lead() string {
	switch {
	case !v.OK:
		return fmt.Sprintf("The response failed %s, so nothing was added to %s.", count(len(v.Failed), "check"), v.Course)
	case len(v.Added) == 0:
		return "The response passed every check and had no content items: the user picked nothing."
	}
	return "The response passed every check. Members of the course can launch the new resource links."
}

// AddedItem is a content item Greenroom added to a course.
type AddedItem struct {
	// Kind is "Resource link" or "Link".
	Kind  string
	Title string
	URL   string
	// LaunchHref launches a new resource link in a tab, as the user who added it.
	LaunchHref string
	// Graded names the line item it came with, such as "graded out of 20".
	Graded string
}

// count writes a count and a noun, adding an s for more than one.
func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

// claimRow is one row of a decoded JWT header or payload.
type claimRow struct {
	Name    string
	Short   string
	Value   string
	Meaning string
	Spec    string
}

func claimRows(m map[string]any, header bool) []claimRow {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	slices.Sort(names)
	rows := make([]claimRow, 0, len(names))
	for _, n := range names {
		var c lti.Claim
		if header {
			c, _ = lti.DescribeHeader(n)
		} else {
			c, _ = lti.DescribeClaim(n)
		}
		rows = append(rows, claimRow{Name: n, Short: c.Short, Value: valueText(n, m[n]), Meaning: c.Meaning, Spec: c.Spec})
	}
	return rows
}

// valueText shows a claim value: strings as they are, times with a readable
// date, everything else as indented JSON.
func valueText(name string, v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if name == "exp" || name == "iat" || name == "nbf" {
			return fmt.Sprintf("%.0f (%s)", x, time.Unix(int64(x), 0).UTC().Format(time.RFC3339))
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return pretty(v)
}

func pretty(v any) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Sprintf("(cannot show: %v)", err)
	}
	return string(b)
}

func clock(t time.Time) string { return t.Format("15:04:05.000") }

func okClass(b bool) string {
	if b {
		return "ok"
	}
	return "fail"
}

// exchangeResult is a timeline entry's data-result: ok, fail or wait.
func exchangeResult(e events.Exchange) string {
	if e.Waiting() {
		return "wait"
	}
	return okClass(e.OK())
}

func exchangeURL(id string) string { return "/exchanges/" + url.PathEscape(id) }

func sortedKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func messageLine(m events.Message) string {
	var parts []string
	if m.Method != "" {
		parts = append(parts, m.Method)
	}
	if m.URL != "" {
		parts = append(parts, m.URL)
	}
	if m.Status != 0 {
		parts = append(parts, strconv.Itoa(m.Status))
	}
	return strings.Join(parts, " ")
}

func hopLine(h events.Hop) string {
	s := fmt.Sprintf("%s %s → %d", h.Method, h.URL, h.Status)
	if h.Location != "" {
		s += " → " + h.Location
	}
	return s
}

func hopMeta(h events.Hop) string {
	parts := []string{h.Via}
	if h.CrossSite {
		parts = append(parts, "cross-site")
	} else {
		parts = append(parts, "same-site")
	}
	if len(h.Sent) > 0 {
		parts = append(parts, "cookies sent: "+strings.Join(h.Sent, ", "))
	}
	if len(h.Fields) > 0 {
		parts = append(parts, "form fields: "+strings.Join(h.Fields, ", "))
	}
	parts = append(parts, strconv.FormatFloat(h.Millis, 'f', 1, 64)+" ms")
	return strings.Join(parts, " · ")
}

func exchangeTitle(e events.Exchange) string {
	if e.Title != "" {
		return e.Title
	}
	return e.ID
}

func pageTitle(title string) string {
	if title == "" {
		return "Greenroom"
	}
	return title + " · Greenroom"
}

// safeURL marks a URL built by Greenroom itself as safe to render in href.
func safeURL(u string) templ.SafeURL { return templ.URL(u) }
