// Package checks is Greenroom's catalogue of conformance and security checks
// and the runner that plays them against a tool (CHK-01 to CHK-04).
//
// A check is metadata plus one or more attempts. Each attempt is a launch,
// valid or changed in exactly one way by a mutation, and the outcome the
// tool must reach: accepted for positive checks, rejected for negative ones.
// The runner knows nothing about HTTP: a Launcher, provided by the platform,
// carries the launches out.
package checks

import (
	"context"
	"errors"
	"strings"

	"github.com/mghabin/greenroom/internal/core/launch"
	"github.com/mghabin/greenroom/internal/core/lti"
	"github.com/mghabin/greenroom/internal/core/mutate"
)

// Suite groups checks (CHK-02).
type Suite string

// The suites.
const (
	Core     Suite = "core"
	Security Suite = "security"
	Services Suite = "services"
)

// Suites lists every suite in run order.
var Suites = []Suite{Core, Security, Services}

// Intro says in a few words what a suite asks of a tool.
func (s Suite) Intro() string {
	switch s {
	case Core:
		return "valid launches your tool must accept"
	case Security:
		return "broken and forged launches your tool must reject"
	case Services:
		return "the calls your tool makes to the platform's services"
	}
	return ""
}

// Name is the suite's name with a capital, for headings.
func (s Suite) Name() string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(string(s[:1])) + string(s[1:])
}

// Severity says whether a failed check fails the run.
type Severity string

// Severities. A failed warning fails the run only in strict mode.
const (
	Error   Severity = "error"
	Warning Severity = "warning"
)

// Basis is the public rule or known attack a check comes from.
type Basis struct {
	// Name is a short reference, such as "SF" or "RFC 8725".
	Name string `json:"name"`
	// Title is the document's name.
	Title string `json:"title"`
	// URL is where to read it.
	URL string `json:"url"`
}

// Role is who launches: a context role from the scenario's memberships.
type Role string

// Roles a check can launch as.
const (
	Instructor Role = "Instructor"
	Learner    Role = "Learner"
)

// Judge names what a check judges in what the tool sends back, besides the
// verdict on the launch.
type Judge string

// The judges.
const (
	// JudgeResponse judges a deep linking response by every rule Greenroom
	// applies to it (CORE-05).
	JudgeResponse Judge = "deep-linking-response"
	// JudgeKeySet judges whether a deep linking response was signed with a
	// key from the key set the tool publishes (CORE-06).
	JudgeKeySet Judge = "key-set"
	// JudgeAssertions judges the client assertions of the token requests
	// behind the tool's service calls (SVC-01).
	JudgeAssertions Judge = "client-assertions"
	// JudgeScopes judges the scopes those token requests ask for (SVC-02).
	JudgeScopes Judge = "scopes"
	// JudgeMediaTypes judges the Accept and Content-Type headers of the
	// tool's grade and roster calls (SVC-03).
	JudgeMediaTypes Judge = "media-types"
	// JudgeScores judges the scores the tool posts (SVC-04).
	JudgeScores Judge = "scores"
	// JudgePaging judges whether the tool reads every roster page it starts,
	// following Link: rel="next" (SVC-05).
	JudgePaging Judge = "paging"
	// JudgeServiceURLs judges whether the tool calls only the service URLs
	// the platform gave it, as given (SVC-06).
	JudgeServiceURLs Judge = "service-urls"
)

// Condition is how the platform answers the tool's service calls during an
// attempt, where it differs from the default: the services counterpart of a
// mutation. Each is something real platforms do.
type Condition string

// The conditions.
const (
	// PagedRoster answers the roster one member per page, whatever limit
	// the tool asks for, as a platform may (SVC-05).
	PagedRoster Condition = "paged-roster"
	// QueryInServiceURLs gives every service URL the platform hands the tool
	// a query, as Moodle's line item URLs have one (SVC-06).
	QueryInServiceURLs Condition = "query-in-service-urls"
)

// under says what a condition changes, for people.
var under = map[Condition]string{
	PagedRoster:        "with the roster one member per page",
	QueryInServiceURLs: "with a query in every service URL",
}

// judged says what a judge requires of what the tool sends, for people.
var judged = map[Judge]string{
	JudgeAssertions:  "every token request behind its service calls must have a valid client assertion",
	JudgeScopes:      "those token requests must ask only for the tool's scopes",
	JudgeMediaTypes:  "its grade and roster calls must send the right media types",
	JudgeScores:      "the scores it posts must be well-formed",
	JudgePaging:      "it must read every page of the roster it starts",
	JudgeServiceURLs: "it must call the service URLs as given, query and all",
}

// Attempt is one launch a check makes.
type Attempt struct {
	// As picks the user: the first membership with this role, in scenario file order.
	As Role `json:"as"`
	// Mutation is the one change from a valid launch; nil for a valid launch.
	Mutation *mutate.Mutation `json:"mutation,omitempty"`
	// Message is the LTI message type to send. Empty means a resource link
	// launch; lti.MessageDeepLinkingRequest asks the tool for content.
	Message string `json:"message,omitempty"`
	// Actions runs the scenario's after_launch actions once the tool accepts
	// the launch, so that it calls the platform's services (CFG-08).
	Actions bool `json:"actions,omitempty"`
	// Condition, with Actions, changes how the platform answers the tool's
	// service calls meanwhile.
	Condition Condition `json:"condition,omitempty"`
	// Judge, when set, also judges what the tool sends: its deep linking
	// response, or the service calls its actions make. The attempt fails when
	// that breaks a rule, even though the tool accepted the launch.
	Judge Judge `json:"judge,omitempty"`
}

// Describe says what the attempt sends, for people: a valid launch, the one
// change a mutation makes, or a deep linking request or the scenario's
// actions and what is judged.
func (a Attempt) Describe() string {
	switch {
	case a.Mutation != nil:
		return a.Mutation.Change
	case a.Actions:
		s := "a valid launch, then the scenario's actions"
		if c := under[a.Condition]; c != "" {
			s += " " + c
		}
		if j := judged[a.Judge]; j != "" {
			s += "; " + j
		}
		return s
	case a.Judge == JudgeKeySet:
		return "a deep linking request; the key that signed the response must be in the tool's key set"
	case a.Message == lti.MessageDeepLinkingRequest:
		return "a deep linking request; the response must pass every check"
	}
	return "a valid launch"
}

// Check is one entry in the catalogue (CHK-01).
type Check struct {
	// ID is permanent: baselines and docs depend on it (ADR-008).
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Suite    Suite    `json:"suite"`
	Severity Severity `json:"severity"`
	Basis    []Basis  `json:"basis"`
	// What says what the check does, Why what goes wrong without it, and Fix how to make it pass.
	What string `json:"what"`
	Why  string `json:"why"`
	Fix  string `json:"fix"`
	// Expect is the outcome every attempt must reach.
	Expect launch.Verdict `json:"expect"`
	// Attempts are the launches the check makes, in order. Every one must
	// reach Expect for the check to pass.
	Attempts []Attempt `json:"attempts"`
}

// Negative reports whether the check expects the tool to reject its launches.
func (c *Check) Negative() bool { return c.Expect == launch.Rejected }

// ControlID is the positive control: the valid launch every negative check
// depends on (CHK-04).
const ControlID = "CORE-01"

// LaunchRequest is what the runner asks a Launcher to do.
type LaunchRequest struct {
	// Tool is the tool under test, by name.
	Tool string
	// Check is the ID of the check making the launch, for the event log.
	Check string
	// Expect is the verdict the check wants, for the event log.
	Expect launch.Verdict
	Attempt
}

// Observation is what a Launcher saw.
type Observation struct {
	// Exchange is the event log entry with the launch's messages.
	Exchange string `json:"exchange,omitempty"`
	// ReachedTool is true when an ID token reached the tool's launch URL.
	ReachedTool bool `json:"reached_tool"`
	launch.Outcome
	// Problems are the rules that what the tool sent broke, as the
	// attempt's Judge saw them, such as "aud names the platform".
	Problems []string `json:"problems,omitempty"`
}

// Launcher carries out one launch and classifies the tool's response. For
// an attempt with Actions, it runs the scenario's actions after an accepted
// launch; for an attempt with a Judge, it also judges what the tool sent.
//
// It returns an *UnavailableError when the scenario cannot make the launch
// (no user with the role, or no actions, say) or the tool sent nothing to
// judge, and a *launch.UnreachableError when a request got no response.
type Launcher interface {
	Launch(ctx context.Context, req LaunchRequest) (Observation, error)
}

// UnavailableError means the scenario cannot make a launch a check needs.
// The check is skipped, with the reason.
type UnavailableError struct {
	Reason string
}

func (e *UnavailableError) Error() string { return e.Reason }

// IsUnavailable reports whether err is an *UnavailableError.
func IsUnavailable(err error) bool {
	var u *UnavailableError
	return errors.As(err, &u)
}
