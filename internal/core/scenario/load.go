package scenario

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
	"github.com/goccy/go-yaml/token"
)

// Problem is one thing wrong with a scenario file.
type Problem struct {
	// Path is where the problem is, for example tools[0].login_url.
	Path    string `json:"path,omitempty"`
	Line    int    `json:"line,omitempty"`
	Column  int    `json:"column,omitempty"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}

// Error lists every problem found in one scenario file (CFG-01).
type Error struct {
	File     string    `json:"file"`
	Problems []Problem `json:"problems"`
}

func (e *Error) Error() string {
	var b strings.Builder
	for i, p := range e.Problems {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(e.File)
		if p.Line > 0 {
			fmt.Fprintf(&b, ":%d:%d", p.Line, p.Column)
		}
		b.WriteString(": ")
		if p.Path != "" {
			b.WriteString(p.Path + ": ")
		}
		b.WriteString(p.Message)
		if p.Hint != "" {
			b.WriteString("\n    fix: " + p.Hint)
		}
	}
	return b.String()
}

// A Rule checks what this package cannot know by itself, such as whether
// the checks a baseline names exist. Its problems are reported with the
// scenario's own, with line numbers.
type Rule func(*Scenario) []Problem

// Load reads, parses and validates a scenario file, with any extra rules.
func Load(path string, rules ...Rule) (*Scenario, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, &Error{File: path, Problems: []Problem{{
			Message: err.Error(),
			Hint:    "Check the path, or run greenroom init to create a scenario.",
		}}}
	}
	return Parse(path, data, rules...)
}

// Parse parses and validates a scenario, with any extra rules. name is used
// in error messages. Unknown fields are errors, so a typo never silently
// does nothing.
func Parse(name string, data []byte, rules ...Rule) (*Scenario, error) {
	var s Scenario
	if err := yaml.UnmarshalWithOptions(data, &s, yaml.DisallowUnknownField()); err != nil {
		return nil, &Error{File: name, Problems: []Problem{yamlProblem(err)}}
	}
	s.normalize()
	probs := s.problems()
	for _, rule := range rules {
		probs = append(probs, rule(&s)...)
	}
	if len(probs) > 0 {
		locate(data, probs)
		return nil, &Error{File: name, Problems: probs}
	}
	return &s, nil
}

// Validate checks a scenario built or changed in code, for example after
// command-line overrides. Problems carry paths but no line numbers.
func (s *Scenario) Validate(name string) error {
	s.normalize()
	if probs := s.problems(); len(probs) > 0 {
		return &Error{File: name, Problems: probs}
	}
	return nil
}

var posPrefix = regexp.MustCompile(`^\s*\[(\d+):(\d+)\]\s*`)

// yamlProblem turns a YAML syntax or type error into a Problem with a position.
func yamlProblem(err error) Problem {
	msg := strings.TrimSpace(yaml.FormatError(err, false, false))
	p := Problem{Message: msg, Hint: "Fix the YAML at this position. Field names are lower case with underscores."}
	var tokErr interface{ GetToken() *token.Token }
	if errors.As(err, &tokErr) {
		if tk := tokErr.GetToken(); tk != nil && tk.Position != nil {
			p.Line, p.Column = tk.Position.Line, tk.Position.Column
		}
	}
	if m := posPrefix.FindStringSubmatch(msg); m != nil {
		if p.Line == 0 {
			_, _ = fmt.Sscan(m[1], &p.Line)
			_, _ = fmt.Sscan(m[2], &p.Column)
		}
		p.Message = msg[len(m[0]):]
	}
	if first, _, ok := strings.Cut(p.Message, "\n"); ok {
		p.Message = first
	}
	if strings.Contains(p.Message, "unknown field") {
		p.Hint = "Remove the field or fix its spelling. The JSON Schema in schema/greenroom.schema.json lists every field."
	}
	return p
}

// locate fills in line and column for each problem from its path. When the
// path itself is missing from the file, it points at the nearest parent.
func locate(data []byte, probs []Problem) {
	file, err := parser.ParseBytes(data, 0)
	if err != nil {
		return
	}
	for i := range probs {
		for path := probs[i].Path; path != ""; path = parent(path) {
			if tk := tokenAt(file, path); tk != nil && tk.Position != nil {
				probs[i].Line, probs[i].Column = tk.Position.Line, tk.Position.Column
				break
			}
		}
	}
}

func tokenAt(file *ast.File, path string) *token.Token {
	p, err := yaml.PathString("$." + path)
	if err != nil {
		return nil
	}
	node, err := p.FilterFile(file)
	if err != nil || node == nil {
		return nil
	}
	return node.GetToken()
}

// parent drops the last segment: tools[0].login_url -> tools[0] -> tools.
func parent(path string) string {
	if strings.HasSuffix(path, "]") {
		if i := strings.LastIndexByte(path, '['); i > 0 {
			return path[:i]
		}
	}
	if i := strings.LastIndexByte(path, '.'); i > 0 {
		return path[:i]
	}
	return ""
}
