package launch

import (
	"bytes"
	"mime"
	"net/http"
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Script patterns a page uses to move on, or to keep a login's state, in
// the browser.
var (
	setsLocation = regexp.MustCompile(`(?:^|[^\w.])(?:(?:window|document|self|top)\.)?location(?:\.href)?\s*=[^=]|location\.(?:replace|assign)\s*\(`)
	usesStorage  = regexp.MustCompile(`\b(?:localStorage|sessionStorage)\b`)
	postsMessage = regexp.MustCompile(`\.postMessage\s*\(`)
)

// scriptNavigation says how an HTML page moves on in JavaScript alone, such
// as "it sets window.location and keeps state in localStorage", or returns
// "" when it does not. The agent follows redirects and auto-submitting forms
// but runs no script, so a launch stops at such a page: ltijs 7's login
// does this, keeping its state in localStorage instead of a cookie (LCH-10).
func scriptNavigation(h *Hop) string {
	ct, _, _ := mime.ParseMediaType(h.Header.Get("Content-Type"))
	if h.Status != http.StatusOK || (ct != "text/html" && ct != "application/xhtml+xml") {
		return ""
	}
	doc, err := html.Parse(bytes.NewReader(h.Body))
	if err != nil {
		return ""
	}
	var js strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.DataAtom == atom.Script {
			js.WriteString(text(n))
			js.WriteByte('\n')
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	code := js.String()
	if !setsLocation.MatchString(code) {
		return ""
	}
	how := []string{"it sets window.location"}
	if usesStorage.MatchString(code) {
		how = append(how, "keeps state in browser storage")
	}
	if postsMessage.MatchString(code) {
		how = append(how, "sends messages to other frames")
	}
	if len(how) == 1 {
		return how[0]
	}
	return strings.Join(how[:len(how)-1], ", ") + " and " + how[len(how)-1]
}
