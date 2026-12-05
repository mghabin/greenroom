package launch

import (
	"bytes"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/mghabin/greenroom/internal/core/scenario"
)

// Verdict is what Greenroom concluded from the tool's response to a launch.
type Verdict string

// The three verdicts. Inconclusive never counts as a pass (LCH-07).
const (
	Accepted     Verdict = "accepted"
	Rejected     Verdict = "rejected"
	Inconclusive Verdict = "inconclusive"
)

// EvidenceBodyLimit is how much of the response body an outcome keeps.
const EvidenceBodyLimit = 2048

// Response is the tool's answer to a launch: the final response, and every
// URL the tool redirected to on the way.
type Response struct {
	URL       string
	Status    int
	Header    http.Header
	Body      []byte
	Redirects []string
}

// Evidence is what an outcome is based on.
type Evidence struct {
	URL       string            `json:"url"`
	Status    int               `json:"status"`
	Header    map[string]string `json:"header,omitempty"`
	Body      string            `json:"body,omitempty"`
	Truncated bool              `json:"body_truncated,omitempty"`
	Redirects []string          `json:"redirects,omitempty"`
}

// Outcome is a verdict with the reason for it and the evidence.
type Outcome struct {
	Verdict Verdict `json:"verdict"`
	Reason  string  `json:"reason"`
	// Warning flags something wrong even when the verdict stands, such as a 5xx.
	Warning  string   `json:"warning,omitempty"`
	Evidence Evidence `json:"evidence"`
}

// Classify decides whether the tool accepted a launch (LCH-07). A matching
// rejected marker wins, then a matching accepted marker. Without markers a
// 2xx counts as accepted and a 4xx or 5xx as rejected. When an accepted
// marker is set, a 2xx that does not match it is inconclusive: an error page
// served with status 200 must not pass.
func Classify(m *scenario.Markers, r Response) Outcome {
	o := Outcome{Evidence: evidence(r)}
	var acc, rej *scenario.Marker
	if m != nil {
		acc, rej = m.Accepted, m.Rejected
	}
	if rej != nil {
		if ok, why := match(rej, r); ok {
			if acc != nil {
				if ok2, _ := match(acc, r); ok2 {
					o.Verdict = Inconclusive
					o.Reason = "Both the accepted and the rejected markers match this response. Make the markers more specific."
					return o
				}
			}
			o.Verdict, o.Reason = Rejected, "The rejected marker matched: "+why+"."
			return o
		}
	}
	if acc != nil {
		if ok, why := match(acc, r); ok {
			o.Verdict, o.Reason = Accepted, "The accepted marker matched: "+why+"."
			return o
		}
	}
	switch {
	case r.Status >= 500:
		o.Verdict = Rejected
		o.Reason = fmt.Sprintf("The tool answered %d.", r.Status)
		o.Warning = "A server error is a bug of its own: a tool should reject a bad launch with a 4xx, not crash."
	case r.Status >= 400:
		o.Verdict, o.Reason = Rejected, fmt.Sprintf("The tool answered %d.", r.Status)
	case r.Status >= 200 && r.Status < 300 && acc == nil:
		o.Verdict = Accepted
		o.Reason = fmt.Sprintf("The tool answered %d and the scenario sets no markers, so a 2xx counts as accepted.", r.Status)
	case r.Status >= 200 && r.Status < 300:
		_, why := match(acc, r)
		o.Verdict = Inconclusive
		o.Reason = fmt.Sprintf("The tool answered %d, but the accepted marker did not match: %s.", r.Status, why)
	default:
		o.Verdict = Inconclusive
		o.Reason = fmt.Sprintf("The tool answered %d, which is neither a success nor an error, and no marker matched.", r.Status)
	}
	return o
}

// match reports whether every condition of a marker holds. The reason says
// what matched, or the first condition that did not.
func match(m *scenario.Marker, r Response) (bool, string) {
	var held []string
	if m.Status != 0 {
		if r.Status != m.Status {
			return false, fmt.Sprintf("status is %d, not %d", r.Status, m.Status)
		}
		held = append(held, fmt.Sprintf("status %d", m.Status))
	}
	if m.BodyContains != "" {
		if !bytes.Contains(r.Body, []byte(m.BodyContains)) {
			return false, fmt.Sprintf("the body does not contain %q", m.BodyContains)
		}
		held = append(held, fmt.Sprintf("the body contains %q", m.BodyContains))
	}
	if m.BodyRegex != "" {
		re, err := regexp.Compile(m.BodyRegex)
		if err != nil {
			return false, fmt.Sprintf("body_regex does not compile: %v", err)
		}
		if !re.Match(r.Body) {
			return false, fmt.Sprintf("the body does not match /%s/", m.BodyRegex)
		}
		held = append(held, fmt.Sprintf("the body matches /%s/", m.BodyRegex))
	}
	if m.Header != "" {
		name, value, _ := strings.Cut(m.Header, ":")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		found := false
		for _, v := range r.Header.Values(name) {
			if strings.Contains(v, value) {
				found = true
				break
			}
		}
		if !found {
			return false, fmt.Sprintf("no %s header contains %q", name, value)
		}
		held = append(held, fmt.Sprintf("header %s contains %q", name, value))
	}
	if m.RedirectTo != "" {
		found := false
		for _, u := range r.Redirects {
			if strings.HasPrefix(u, m.RedirectTo) {
				found = true
				break
			}
		}
		if !found {
			return false, fmt.Sprintf("the tool did not redirect to %s", m.RedirectTo)
		}
		held = append(held, "the tool redirected to "+m.RedirectTo)
	}
	return true, strings.Join(held, ", ")
}

func evidence(r Response) Evidence {
	e := Evidence{URL: r.URL, Status: r.Status, Redirects: r.Redirects}
	if len(r.Header) > 0 {
		e.Header = make(map[string]string, len(r.Header))
		for k, vs := range r.Header {
			if strings.EqualFold(k, "Set-Cookie") {
				continue // cookie values can be session secrets; the cookie notes cover them
			}
			e.Header[k] = strings.Join(vs, ", ")
		}
	}
	b := r.Body
	if len(b) > EvidenceBodyLimit {
		cut := EvidenceBodyLimit
		for i := 0; i < utf8.UTFMax && !utf8.RuneStart(b[cut]); i++ {
			cut-- // do not cut a character in half
		}
		b, e.Truncated = b[:cut], true
	}
	e.Body = string(b)
	return e
}
