package schema

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// ReferencePath is where the scenario reference page lives in the
// repository, relative to its root.
const ReferencePath = "docs/reference/scenario.md"

// node is the part of JSON Schema that greenroom.schema.json uses.
type node struct {
	Type                 any        `json:"type"`
	Description          string     `json:"description"`
	Format               string     `json:"format"`
	Pattern              string     `json:"pattern"`
	Enum                 []any      `json:"enum"`
	Required             []string   `json:"required"`
	Properties           properties `json:"properties"`
	Items                *node      `json:"items"`
	AdditionalProperties *node      `json:"-"`
	PropertyNames        *node      `json:"propertyNames"`
	OneOf                []*node    `json:"oneOf"`
	AnyOf                []*node    `json:"anyOf"`
	Minimum              *float64   `json:"minimum"`
	Maximum              *float64   `json:"maximum"`
	ExclusiveMinimum     *float64   `json:"exclusiveMinimum"`
	MinItems             *int       `json:"minItems"`
	MinLength            *int       `json:"minLength"`
	MinProperties        *int       `json:"minProperties"`
}

// UnmarshalJSON reads additionalProperties, which is either false or a
// schema for the values of a map.
func (n *node) UnmarshalJSON(data []byte) error {
	type plain node
	var raw struct {
		plain
		AdditionalProperties json.RawMessage `json:"additionalProperties"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*n = node(raw.plain)
	if a := bytes.TrimSpace(raw.AdditionalProperties); len(a) > 0 && a[0] == '{' {
		n.AdditionalProperties = new(node)
		return json.Unmarshal(a, n.AdditionalProperties)
	}
	return nil
}

// properties keeps an object's properties in the order the schema gives
// them, which is the order the page lists them in.
type properties struct {
	names []string
	nodes map[string]*node
}

func (p *properties) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return errors.New("properties is not an object")
	}
	p.nodes = map[string]*node{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		name, _ := t.(string)
		n := new(node)
		if err := dec.Decode(n); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		p.names = append(p.names, name)
		p.nodes[name] = n
	}
	return nil
}

// Markdown writes the scenario reference page (USE-05) from the JSON
// Schema, the same file that validates scenarios and that editors use, so
// the page cannot describe a field the schema does not have. go generate
// writes it, and CI fails when the committed page differs.
func Markdown(w io.Writer) error {
	var root node
	if err := json.Unmarshal([]byte(JSON), &root); err != nil {
		return fmt.Errorf("greenroom.schema.json: %w", err)
	}
	var b strings.Builder
	b.WriteString("<!-- Generated from schema/greenroom.schema.json by go generate. Edit the schema, not this page. -->\n\n")
	b.WriteString("# Scenario reference\n\n")
	b.WriteString(prose(root.Description) + "\n\n")
	b.WriteString("A scenario is a YAML file; `greenroom init` writes one to start from. " +
		"Its fields are described by [schema/greenroom.schema.json](../../schema/greenroom.schema.json), " +
		"which validates every scenario Greenroom loads and gives editors completion and checks.\n\n")
	b.WriteString("| Field | Type | Required | Description |\n|---|---|---|---|\n")
	for _, name := range root.Properties.names {
		n := root.Properties.nodes[name]
		fmt.Fprintf(&b, "| [`%s`](#%s) | %s | %s | %s |\n", name, name, typeName(n), yes(slices.Contains(root.Required, name)), cell(prose(firstSentence(n.Description))))
	}
	for _, name := range root.Properties.names {
		n := root.Properties.nodes[name]
		fmt.Fprintf(&b, "\n## %s\n\n", name)
		if text := describe(n); text != "" {
			b.WriteString(text + "\n\n")
		}
		var rows []string
		children(&rows, name, n)
		if len(rows) > 0 {
			b.WriteString("| Field | Type | Required | Description |\n|---|---|---|---|\n")
			b.WriteString(strings.Join(rows, ""))
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// children adds a table row for each field inside n, whose path is path.
// A list of objects or a map of objects is entered with [] or .<name>.
func children(rows *[]string, path string, n *node) {
	switch {
	case len(n.Properties.names) > 0:
		for _, name := range n.Properties.names {
			c := n.Properties.nodes[name]
			p := path + "." + name
			*rows = append(*rows, fmt.Sprintf("| `%s` | %s | %s | %s |\n", p, typeName(c), yes(slices.Contains(n.Required, name)), cell(describe(c))))
			children(rows, p, c)
		}
	case n.Items != nil && len(n.Items.Properties.names) > 0:
		children(rows, path+"[]", n.Items)
	case n.AdditionalProperties != nil && len(n.AdditionalProperties.Properties.names) > 0:
		children(rows, path+".<name>", n.AdditionalProperties)
	}
}

// typeName describes the type of a value: string, list of string, map of
// string, or alternatives joined with "or".
func typeName(n *node) string {
	var names []string
	add := func(s string) {
		if s != "" && !slices.Contains(names, s) {
			names = append(names, s)
		}
	}
	switch t := n.Type.(type) {
	case string:
		add(simpleType(t, n))
	case []any:
		for _, v := range t {
			s, _ := v.(string)
			add(simpleType(s, n))
		}
	}
	for _, alt := range append(slices.Clone(n.OneOf), n.AnyOf...) {
		add(typeName(alt))
	}
	if len(names) == 0 && len(n.Enum) > 0 {
		add(jsonType(n.Enum[0]))
	}
	if len(names) == 0 {
		return "any"
	}
	return strings.Join(names, " or ")
}

func simpleType(t string, n *node) string {
	switch t {
	case "array":
		if n.Items == nil {
			return "list"
		}
		return "list of " + grouped(typeName(n.Items))
	case "object":
		if n.AdditionalProperties != nil && len(n.Properties.names) == 0 {
			return "map of " + grouped(typeName(n.AdditionalProperties))
		}
		return "object"
	}
	return t
}

// grouped puts alternatives in parentheses, as in "list of (string or number)".
func grouped(s string) string {
	if strings.Contains(s, " or ") {
		return "(" + s + ")"
	}
	return s
}

func jsonType(v any) string {
	switch v.(type) {
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "boolean"
	}
	return ""
}

// describe is a field's description followed by its constraints.
func describe(n *node) string {
	parts := []string{}
	if d := strings.TrimSpace(n.Description); d != "" {
		parts = append(parts, prose(sentence(d)))
	}
	parts = append(parts, constraints(n)...)
	return strings.Join(parts, " ")
}

// constraints says, in words, what values the schema accepts beyond the type.
func constraints(n *node) []string {
	var out []string
	if s := accepted(n); s != "" {
		out = append(out, sentence(s))
	}
	if n.MinItems != nil && *n.MinItems > 0 {
		out = append(out, fmt.Sprintf("At least %s.", plural(*n.MinItems, "item")))
	}
	if n.MinProperties != nil && *n.MinProperties > 0 {
		out = append(out, fmt.Sprintf("At least %s.", plural(*n.MinProperties, "field")))
	}
	if n.PropertyNames != nil && n.PropertyNames.Pattern != "" {
		out = append(out, fmt.Sprintf("Names match `%s`.", n.PropertyNames.Pattern))
	}
	if n.Items != nil && len(n.Items.Properties.names) == 0 {
		if s := accepted(n.Items); s != "" {
			out = append(out, "Each item: "+s+".")
		}
	}
	return out
}

// formats name the JSON Schema formats the scenario schema uses.
var formats = map[string]string{
	"uri":       "an absolute URI",
	"email":     "an email address",
	"date":      "a date, YYYY-MM-DD",
	"date-time": "an RFC 3339 date and time",
}

// accepted describes a single value's allowed values: an enum, a format, a
// pattern, a length or bounds, or alternatives of these, in lower case.
func accepted(n *node) string {
	var own []string
	if len(n.Enum) > 0 {
		values := make([]string, len(n.Enum))
		for i, v := range n.Enum {
			values[i] = "`" + literal(v) + "`"
		}
		own = append(own, "one of "+strings.Join(values, ", "))
	}
	if n.Format != "" {
		f, ok := formats[n.Format]
		if !ok {
			f = "format " + n.Format
		}
		own = append(own, f)
	}
	if n.Pattern != "" {
		own = append(own, "pattern `"+n.Pattern+"`")
	}
	if n.MinLength != nil && *n.MinLength > 0 {
		own = append(own, "at least "+plural(*n.MinLength, "character"))
	}
	switch {
	case n.Minimum != nil && n.Maximum != nil:
		own = append(own, "from "+number(*n.Minimum)+" to "+number(*n.Maximum))
	case n.Minimum != nil:
		own = append(own, "at least "+number(*n.Minimum))
	case n.Maximum != nil:
		own = append(own, "at most "+number(*n.Maximum))
	}
	if n.ExclusiveMinimum != nil {
		own = append(own, "more than "+number(*n.ExclusiveMinimum))
	}
	alts := []string{}
	if len(own) > 0 {
		alts = append(alts, strings.Join(own, "; "))
	}
	for _, alt := range append(slices.Clone(n.OneOf), n.AnyOf...) {
		if s := accepted(alt); s != "" {
			alts = append(alts, s)
		}
	}
	if len(alts) > 1 {
		return "either " + strings.Join(alts, ", or ")
	}
	return strings.Join(alts, "")
}

// plural writes a count with its noun: 1 item, 2 items.
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

func literal(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func number(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func yes(b bool) string {
	if b {
		return "yes"
	}
	return ""
}

// sentence starts s with a capital and ends it with a full stop.
func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

// firstSentence is the summary of a description, for the overview table.
func firstSentence(s string) string {
	if i := strings.Index(s, ". "); i >= 0 {
		return s[:i+1]
	}
	return sentence(s)
}

// cell makes text safe in a Markdown table cell: GitHub splits cells on |
// even inside code spans.
func cell(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "|", `\|`), "\n", " ")
}

// prose escapes the characters Markdown would read as HTML or emphasis,
// such as the <port> in http://localhost:<port>, outside code spans; in a
// code span a backslash would show.
func prose(s string) string {
	parts := strings.Split(s, "`")
	for i := 0; i < len(parts); i += 2 {
		parts[i] = strings.NewReplacer("<", `\<`, "*", `\*`).Replace(parts[i])
	}
	return strings.Join(parts, "`")
}

