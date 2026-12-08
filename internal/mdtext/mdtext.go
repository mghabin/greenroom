// Package mdtext writes plain text, such as flag help and schema
// descriptions, into the generated reference pages (USE-05) as Markdown
// that GitHub and the docs site render the same way: no stray HTML tags,
// emphasis or links.
package mdtext

import (
	"net/url"
	"regexp"
	"strings"
)

var escaper = strings.NewReplacer("<", `\<`, "*", `\*`)

var urlToken = regexp.MustCompile("https?://[^\\s`]*")

// example matches the hosts no reader can visit: their own machine, and the
// names reserved for examples and tests (RFC 2606, RFC 6761).
var example = regexp.MustCompile(`^(localhost|127(\.\d+){3}|::1|(.+\.)?(example(\.(com|org|net))?|test|invalid|localhost))$`)

// Prose escapes, outside code spans, the characters Markdown would read as
// HTML or emphasis. It also puts in a code span each URL that is an example
// rather than a page: a bare scheme (https://), a template
// (http://localhost:<port>) or an address on an example or local host.
// Left as prose, Markdown would make it a link that goes nowhere and drop
// <port> as an HTML tag; in a code span nothing needs escaping. Links to
// real pages, and Markdown link targets, stay as they are.
func Prose(s string) string {
	parts := strings.Split(s, "`")
	for i := 0; i < len(parts); i += 2 {
		parts[i] = text(parts[i])
	}
	return strings.Join(parts, "`")
}

func text(s string) string {
	var b strings.Builder
	last := 0
	for _, m := range urlToken.FindAllStringIndex(s, -1) {
		raw := strings.TrimRight(s[m[0]:m[1]], ".,;:!?)")
		before := s[:m[0]]
		if !isExample(raw) || strings.HasSuffix(before, "](") {
			continue
		}
		b.WriteString(escaper.Replace(s[last:m[0]]))
		b.WriteString("`" + raw + "`")
		last = m[0] + len(raw)
	}
	b.WriteString(escaper.Replace(s[last:]))
	return b.String()
}

// isExample reports whether raw is a URL a reader cannot follow.
func isExample(raw string) bool {
	if strings.HasSuffix(raw, "://") || strings.ContainsAny(raw, "<>") {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return true
	}
	return example.MatchString(strings.ToLower(u.Hostname()))
}

// Cell makes text safe in a table cell: GitHub splits cells on | even
// inside code spans, and a cell is one line.
func Cell(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "|", `\|`), "\n", " ")
}
