package schema

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMarkdown(t *testing.T) {
	var b bytes.Buffer
	if err := Markdown(&b); err != nil {
		t.Fatal(err)
	}
	page := b.String()
	for _, want := range []string{
		"| [`tools`](#tools) | list of object | yes |",
		"\n## platform\n",
		"| `platform.issuer` | string |  | Issuer URL.",
		"An absolute URI; pattern `^https?://`.",
		"| `tools[].markers.accepted` | object |  | How Greenroom knows the tool accepted a launch. Every condition given must hold. At least 1 field. |",
		"| `tools[].deployments` | list of string |  | Deployment IDs. Defaults to [\"1\"]. Each item: at least 1 character. |",
		"HTTP status code the response must have. From 100 to 599.",
		"| `tools[].name` | string | yes |",
		"| `tools[].custom` | map of string |",
		"| `tools[].scopes` | list of string |",
		// GitHub splits table cells on | even inside code spans.
		"lti-(ags\\|nrps)/scope/",
		"| `users[].roles` | list of string |",
		"Each item: either one of `Administrator`",
		"| `tools[].actions.after_launch[].request.headers` | map of string |",
		"\n## options\n",
		"Names match `",
		// A template URL is code: as prose it would be a link that goes
		// nowhere, and <port> would vanish as an HTML tag.
		"`http://localhost:<port>`",
		"| `tools[].actions.after_launch[].request.json` | any |",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the scenario reference lacks %q", want)
		}
	}
	if strings.Contains(page, "ags|nrps") {
		t.Error("a | inside a table cell is not escaped")
	}
}

func TestReferenceIsCurrent(t *testing.T) {
	var b bytes.Buffer
	if err := Markdown(&b); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join("..", filepath.FromSlash(ReferencePath)))
	if err != nil {
		t.Fatalf("%v. Run go generate ./schema to write it.", err)
	}
	if !bytes.Equal(got, b.Bytes()) {
		t.Errorf("%s is out of date. Run go generate ./schema.", ReferencePath)
	}
}

func TestTypeName(t *testing.T) {
	min1 := 1
	for want, n := range map[string]*node{
		"string":                     {Type: "string"},
		"string or number":           {Type: []any{"string", "number"}},
		"list of (string or number)": {Type: "array", Items: &node{Type: []any{"string", "number"}}},
		"map of boolean":             {Type: "object", AdditionalProperties: &node{Type: "boolean"}},
		"string or boolean":          {OneOf: []*node{{Type: "string"}, {Type: "boolean"}}},
		"number":                     {Enum: []any{1.0, 2.0}},
		"list":                       {Type: "array", MinItems: &min1},
	} {
		if got := typeName(n); got != want {
			t.Errorf("typeName = %q, want %q", got, want)
		}
	}
}
