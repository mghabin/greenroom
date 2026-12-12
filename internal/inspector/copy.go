package inspector

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/jws"
	"github.com/mghabin/greenroom/internal/core/lti"
)

// curlHeadersLeftOut are headers curl sets itself, or that describe the
// connection rather than the request.
var curlHeadersLeftOut = map[string]bool{
	"Host": true, "Content-Length": true, "Connection": true, "Accept-Encoding": true,
}

// curlCommand is a request as a curl command for a POSIX shell, to share in
// a bug report or send again (UI-07). The event log keeps tokens shortened
// (SAFE-09), and so does the command, except a parameter holding the step's
// own token, which the step shows in full anyway: that one is sent whole,
// so a launch's form post can be replayed against the tool. It returns ""
// for a message that is not a request.
func curlCommand(m events.Message, token *events.Token) string {
	if m.Method == "" || m.URL == "" {
		return ""
	}
	full := func(v string) string {
		if token != nil && token.Compact != "" && v != token.Compact && v == jws.Short(token.Compact) {
			return token.Compact
		}
		return v
	}
	target := m.URL
	var form []string
	for _, k := range sortedKeys(m.Params) {
		for _, v := range m.Params[k] {
			form = append(form, k+"="+full(v))
		}
	}
	if m.Method == http.MethodGet && len(form) > 0 {
		q := url.Values{}
		for _, k := range sortedKeys(m.Params) {
			for _, v := range m.Params[k] {
				q.Add(k, full(v))
			}
		}
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		target += sep + q.Encode()
		form = nil
	}
	hasData := len(form) > 0 || m.Body != ""

	// The first line is curl and the URL, as browsers copy it; each header
	// and field gets a line of its own.
	head := "curl"
	switch {
	case m.Method == http.MethodGet && !hasData, m.Method == http.MethodPost && hasData:
		// curl's default for the request
	default:
		head += " -X " + m.Method
	}
	parts := []string{head + " " + shellQuote(target)}
	for _, k := range sortedKeys(m.Header) {
		if curlHeadersLeftOut[http.CanonicalHeaderKey(k)] {
			continue
		}
		for _, v := range m.Header[k] {
			parts = append(parts, "-H "+shellQuote(k+": "+v))
		}
	}
	for _, f := range form {
		parts = append(parts, "--data-urlencode "+shellQuote(f))
	}
	if m.Body != "" {
		parts = append(parts, "--data-raw "+shellQuote(m.Body))
	}
	return strings.Join(parts, " \\\n  ")
}

// replayURL is where the inspector replays an exchange's launch (UI-08).
func replayURL(id string) string { return "/exchanges/" + url.PathEscape(id) + "/replay" }

// replayClaims is a launch's ID token claims as pretty JSON, to edit for a
// replay; "" for an exchange that is not a launch with an ID token.
func replayClaims(e events.Exchange) string {
	if e.Kind != lti.MessageResourceLinkRequest && e.Kind != lti.MessageDeepLinkingRequest {
		return ""
	}
	var claims map[string]any
	for _, st := range e.Steps {
		if st.Name == events.StepIDToken && st.Token != nil {
			claims = st.Token.Claims
		}
	}
	if claims == nil {
		return ""
	}
	// As typed, not escaped for HTML: the page escapes the box's text, and
	// a URL with & in it stays readable.
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(claims); err != nil {
		return ""
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// launchCheck is the check that built a launch, if one did.
func launchCheck(e events.Exchange) string {
	for _, st := range e.Steps {
		if l, ok := st.Data["launch"].(map[string]any); ok {
			check, _ := l["check"].(string)
			return check
		}
	}
	return ""
}

// shellQuote quotes s for a POSIX shell: in single quotes, with each single
// quote in s written as a closing quote, a backslash-escaped quote and an
// opening quote.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
