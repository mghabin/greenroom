package launch

import (
	"bytes"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// submission is a form the page submits by itself.
type submission struct {
	method string
	action string
	values url.Values
}

// autoSubmitForm finds the form an HTML page submits without user action: a
// page with a form and a script, or a body onload handler, that calls
// submit(). That is how OIDC form_post responses and LTI login initiations by
// POST work. Forms a person would fill in are left alone.
func autoSubmitForm(h *Hop) (submission, bool) {
	ct, _, _ := mime.ParseMediaType(h.Header.Get("Content-Type"))
	if h.Status != http.StatusOK || (ct != "text/html" && ct != "application/xhtml+xml") {
		return submission{}, false
	}
	doc, err := html.Parse(bytes.NewReader(h.Body))
	if err != nil {
		return submission{}, false
	}
	var form *html.Node
	submits := false
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.DataAtom {
			case atom.Form:
				if form == nil {
					form = n
				}
			case atom.Script:
				if callsSubmit(text(n)) {
					submits = true
				}
			case atom.Body:
				if callsSubmit(attr(n, "onload")) {
					submits = true
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if form == nil || !submits {
		return submission{}, false
	}
	s := submission{method: http.MethodGet, action: attr(form, "action"), values: url.Values{}}
	if strings.EqualFold(attr(form, "method"), "post") {
		s.method = http.MethodPost
	}
	collectFields(form, s.values)
	return s, true
}

func callsSubmit(js string) bool {
	return strings.Contains(js, ".submit()") || strings.Contains(js, "submit();")
}

// collectFields adds the values a browser would send for the form's controls.
func collectFields(n *html.Node, v url.Values) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode {
			continue
		}
		name := attr(c, "name")
		_, disabled := attrOK(c, "disabled")
		switch {
		case name == "" || disabled:
		case c.DataAtom == atom.Input:
			switch strings.ToLower(attr(c, "type")) {
			case "submit", "button", "image", "reset", "file":
			case "checkbox", "radio":
				if _, checked := attrOK(c, "checked"); checked {
					val, ok := attrOK(c, "value")
					if !ok {
						val = "on"
					}
					v.Add(name, val)
				}
			default:
				v.Add(name, attr(c, "value"))
			}
			continue
		case c.DataAtom == atom.Textarea:
			v.Add(name, text(c))
			continue
		case c.DataAtom == atom.Select:
			v.Add(name, selected(c))
			continue
		}
		collectFields(c, v)
	}
}

func selected(sel *html.Node) string {
	first, found := "", false
	var walk func(*html.Node) (string, bool)
	walk = func(n *html.Node) (string, bool) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && c.DataAtom == atom.Option {
				val, ok := attrOK(c, "value")
				if !ok {
					val = strings.TrimSpace(text(c))
				}
				if !found {
					first, found = val, true
				}
				if _, isSel := attrOK(c, "selected"); isSel {
					return val, true
				}
			}
			if v, ok := walk(c); ok {
				return v, true
			}
		}
		return "", false
	}
	if v, ok := walk(sel); ok {
		return v
	}
	return first
}

func attr(n *html.Node, key string) string {
	v, _ := attrOK(n, key)
	return v
}

func attrOK(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Namespace == "" && strings.EqualFold(a.Key, key) {
			return a.Val, true
		}
	}
	return "", false
}

func text(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}
