package scenario

import (
	"errors"
	"fmt"
	"os"
	"reflect"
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
	// cause is errYAMLPanic when the YAML library panicked on the file.
	cause error
}

// Unwrap returns errYAMLPanic when the YAML library panicked on the file.
func (e *Error) Unwrap() error { return e.cause }

// errYAMLPanic marks a file the YAML library panicked on. Parse reports it
// as a problem instead of crashing; the fuzz test fails on it, so each such
// file is still found and handled.
var errYAMLPanic = errors.New("the YAML library failed")

// guard runs f, turning a panic into errYAMLPanic.
func guard(f func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%w: %v", errYAMLPanic, r)
		}
	}()
	f()
	return nil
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
	return parse(name, data, decodeYAML, rules...)
}

// decodeYAML is how Parse decodes a scenario; tests give parse a decoder
// that panics.
func decodeYAML(data []byte, s *Scenario) error {
	return yaml.UnmarshalWithOptions(data, s, yaml.DisallowUnknownField())
}

func parse(name string, data []byte, decode func([]byte, *Scenario) error, rules ...Rule) (*Scenario, error) {
	var s Scenario
	if probs, err := read(data, &s, decode); len(probs) > 0 {
		return nil, &Error{File: name, Problems: probs, cause: err}
	}
	s.normalize()
	probs := s.problems()
	for _, rule := range rules {
		probs = append(probs, rule(&s)...)
	}
	if len(probs) > 0 {
		err := guard(func() { locate(data, probs) })
		return nil, &Error{File: name, Problems: probs, cause: err}
	}
	return &s, nil
}

// read decodes data into s and returns what stopped it. Tags such as !!str
// are refused before decoding: a scenario never needs one, and
// goccy/go-yaml v1.19.2 panics on a tag in front of a value it decodes into
// a list (goccy/go-yaml#735, fixed after that release by #862). Any panic
// in the YAML library becomes a problem asking for a bug report, with
// errYAMLPanic, instead of crashing the command.
func read(data []byte, s *Scenario, decode func([]byte, *Scenario) error) ([]Problem, error) {
	var probs []Problem
	err := guard(func() {
		if file, err := parser.ParseBytes(data, 0); err == nil {
			if probs = tagProblems(file); len(probs) > 0 {
				return
			}
		}
		if err := decode(data, s); err != nil {
			probs = []Problem{yamlProblem(err)}
		}
	})
	if err != nil {
		probs = []Problem{{
			Message: err.Error(),
			Hint:    "This is a bug in Greenroom. Please report it at https://github.com/mghabin/greenroom/issues with the file, or the part of it that causes this.",
		}}
	}
	return probs, err
}

// tagProblems reports each YAML tag in the file, such as !!str or !include.
func tagProblems(file *ast.File) []Problem {
	var f tagFinder
	for _, doc := range file.Docs {
		if doc != nil {
			ast.Walk(&f, doc)
		}
	}
	probs := make([]Problem, 0, len(f.tags))
	for _, tk := range f.tags {
		p := Problem{
			Message: fmt.Sprintf("YAML tag %s is not allowed in a scenario", tk.Value),
			Hint:    `Remove the tag. To keep a value as text, put it in quotes instead, such as "1".`,
		}
		if tk.Position != nil {
			p.Line, p.Column = tk.Position.Line, tk.Position.Column
		}
		probs = append(probs, p)
	}
	return probs
}

// tagFinder collects the tag tokens of a YAML tree. ast.Walk visits a nil
// child too, which the library's own filters do not allow for.
type tagFinder struct{ tags []*token.Token }

func (f *tagFinder) Visit(n ast.Node) ast.Visitor {
	if n == nil {
		return nil
	}
	if v := reflect.ValueOf(n); v.Kind() == reflect.Pointer && v.IsNil() {
		return nil
	}
	if t, ok := n.(*ast.TagNode); ok && t.Start != nil {
		f.tags = append(f.tags, t.Start)
	}
	return f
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
