package scenario

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// CFG-02: with no scenario, Greenroom serves Greenroom Academy: two
// courses, an instructor, a teaching assistant, three learners and an
// administrator.
func TestDemo(t *testing.T) {
	s := Demo()
	if len(s.Contexts) != 2 || len(s.Users) != 6 || len(s.Tools) != 1 {
		t.Fatalf("unexpected demo: %s", s)
	}
	count := map[string]int{}
	for _, m := range s.Memberships {
		for _, r := range m.Roles {
			count[r]++
		}
	}
	if count["Instructor"] < 1 || count["TeachingAssistant"] != 1 || count["Administrator"] != 1 {
		t.Fatalf("demo roles: %v", count)
	}
	learners := map[string]bool{}
	for _, m := range s.Memberships {
		if m.Roles[0] == "Learner" {
			learners[m.User] = true
		}
	}
	if len(learners) != 3 {
		t.Fatalf("want three learners, got %v", learners)
	}
	u, _ := s.User("noor")
	if u.GivenName != "Noor" || u.FamilyName != "Haddad" || u.Email != "noor@example.invalid" {
		t.Fatalf("defaults not applied: %+v", u)
	}
	tool := s.Tools[0]
	if tool.ClientID != "my-tool" || tool.LoginMethod != "get" || tool.RedirectURIs[0] != tool.TargetLinkURI {
		t.Fatalf("tool defaults not applied: %+v", tool)
	}
}

func TestDemoIsACopy(t *testing.T) {
	a := Demo()
	a.Tools[0].Name = "changed"
	if Demo().Tools[0].Name != "my-tool" {
		t.Fatal("Demo returned shared state")
	}
}

const minimal = `tools:
  - name: t
    login_url: http://localhost:3000/login
    target_link_uri: http://localhost:3000/launch
contexts:
  - { id: c1, title: Course }
users:
  - { id: u1, name: Pat Doe }
memberships:
  - { context: c1, user: u1, roles: [Learner] }
`

func problems(t *testing.T, yml string) []Problem {
	t.Helper()
	_, err := Parse("s.yaml", []byte(yml))
	var se *Error
	if !errors.As(err, &se) {
		t.Fatalf("want *Error, got %v", err)
	}
	return se.Problems
}

func TestMinimalLoads(t *testing.T) {
	s, err := Parse("s.yaml", []byte(minimal))
	if err != nil {
		t.Fatal(err)
	}
	c, _ := s.Context("c1")
	if len(c.Links) != 1 || c.Links[0].ID != "c1-link-1" {
		t.Fatalf("default link: %+v", c.Links)
	}
	if s.Tools[0].Deployments[0] != "1" {
		t.Fatalf("default deployment: %v", s.Tools[0].Deployments)
	}
}

func TestSemanticProblemHasLineAndColumn(t *testing.T) {
	yml := strings.Replace(minimal, "http://localhost:3000/login", "localhost:3000/login", 1)
	p := problems(t, yml)
	if len(p) != 1 {
		t.Fatalf("want 1 problem, got %+v", p)
	}
	if p[0].Path != "tools[0].login_url" || p[0].Line != 3 || p[0].Column == 0 || p[0].Hint == "" {
		t.Fatalf("unexpected problem: %+v", p[0])
	}
	msg := (&Error{File: "s.yaml", Problems: p}).Error()
	if !strings.HasPrefix(msg, "s.yaml:3:") || !strings.Contains(msg, "fix: ") {
		t.Fatalf("unexpected message:\n%s", msg)
	}
}

func TestUnknownFieldHasPosition(t *testing.T) {
	yml := strings.Replace(minimal, "    login_url:", "    loginurl: x\n    login_url:", 1)
	p := problems(t, yml)
	if len(p) != 1 || !strings.Contains(p[0].Message, "loginurl") {
		t.Fatalf("unexpected problems: %+v", p)
	}
	if p[0].Line != 3 {
		t.Fatalf("unknown field reported at line %d, want 3: %+v", p[0].Line, p[0])
	}
}

func TestSyntaxError(t *testing.T) {
	p := problems(t, "tools: [\n  - name: x\n")
	if len(p) != 1 || p[0].Line == 0 {
		t.Fatalf("syntax error without a position: %+v", p)
	}
}

// A YAML tag is refused, at its position, before the YAML library decodes
// the file: goccy/go-yaml v1.19.2 panics on a tag in front of a list
// (testdata/fuzz/FuzzParse keeps the inputs the fuzzer found).
func TestTagsAreRefused(t *testing.T) {
	for _, tc := range []struct {
		name, yml, tag string
		line, column   int
	}{
		{"before a list", strings.Replace(minimal, "    target_link_uri:", "    deployments: !dep 1\n    target_link_uri:", 1), "!dep", 4, 18},
		{"standard tag", strings.Replace(minimal, "name: t", "name: !!str t", 1), "!!str", 2, 11},
		{"before a mapping", strings.Replace(minimal, "  - { id: c1, title: Course }", "  - !course { id: c1, title: Course }", 1), "!course", 6, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := problems(t, tc.yml)
			if len(p) != 1 || p[0].Line != tc.line || p[0].Column != tc.column || !strings.Contains(p[0].Message, "YAML tag "+tc.tag+" ") || p[0].Hint == "" {
				t.Fatalf("want tag %s at %d:%d, got %+v", tc.tag, tc.line, tc.column, p)
			}
		})
	}
}

// A panic in the YAML library is reported as a problem, not a crash, and
// carries errYAMLPanic, which the fuzz test fails on.
func TestYAMLPanicIsReported(t *testing.T) {
	_, err := parse("s.yaml", []byte(minimal), func([]byte, *Scenario) error { panic("boom") })
	var se *Error
	if !errors.As(err, &se) || !errors.Is(err, errYAMLPanic) || len(se.Problems) != 1 {
		t.Fatalf("want one problem marked errYAMLPanic, got %v", err)
	}
	if p := se.Problems[0]; !strings.Contains(p.Message, "boom") || !strings.Contains(p.Hint, "github.com/mghabin/greenroom/issues") {
		t.Fatalf("unexpected problem: %+v", p)
	}
	if _, err := Parse("s.yaml", []byte(minimal)); err != nil {
		t.Fatalf("the real decoder: %v", err)
	}
}

func TestAllProblemsAreReported(t *testing.T) {
	yml := `tools:
  - name: t
    login_url: http://localhost:3000/login
    target_link_uri: http://localhost:3000/launch
    login_method: put
    scopes: [ags.everything]
    markers:
      accepted: { body_regex: "(" }
contexts:
  - { id: c1, title: Course }
users:
  - { id: u1, name: Pat Doe, email: pat@school.edu, roles: [Wizard] }
memberships:
  - { context: c1, user: u1, roles: [Learner] }
  - { context: c2, user: ghost, roles: [Captain] }
`
	got := map[string]bool{}
	for _, p := range problems(t, yml) {
		got[p.Path] = true
		if p.Line == 0 {
			t.Errorf("%s has no line", p.Path)
		}
	}
	for _, want := range []string{
		"tools[0].login_method", "tools[0].scopes[0]", "tools[0].markers.accepted.body_regex",
		"users[0].email", "users[0].roles[0]",
		"memberships[1].context", "memberships[1].user", "memberships[1].roles[0]",
	} {
		if !got[want] {
			t.Errorf("missing problem at %s; got %v", want, got)
		}
	}
}

func TestEmptyScenario(t *testing.T) {
	got := map[string]bool{}
	for _, p := range problems(t, "platform: { name: X }\n") {
		got[p.Path] = true
	}
	for _, want := range []string{"tools", "contexts", "users", "memberships"} {
		if !got[want] {
			t.Errorf("missing problem at %s", want)
		}
	}
}

func TestDuplicates(t *testing.T) {
	yml := minimal + "  - { context: c1, user: u1, roles: [Instructor] }\n"
	p := problems(t, yml)
	if len(p) != 1 || p[0].Path != "memberships[1]" {
		t.Fatalf("unexpected problems: %+v", p)
	}
}

func TestRoleAndScopeExpansion(t *testing.T) {
	cases := map[string]string{
		"Learner":           "http://purl.imsglobal.org/vocab/lis/v2/membership#Learner",
		"TeachingAssistant": "http://purl.imsglobal.org/vocab/lis/v2/membership/Instructor#TeachingAssistant",
	}
	for in, want := range cases {
		if got, ok := ContextRoleURI(in); !ok || got != want {
			t.Errorf("ContextRoleURI(%q) = %q, %v", in, got, ok)
		}
	}
	if got, _ := UserRoleURI("system:Administrator"); got != "http://purl.imsglobal.org/vocab/lis/v2/system/person#Administrator" {
		t.Errorf("system role: %q", got)
	}
	if got, _ := UserRoleURI("Student"); got != "http://purl.imsglobal.org/vocab/lis/v2/institution/person#Student" {
		t.Errorf("institution role: %q", got)
	}
	if _, ok := UserRoleURI("system:Wizard"); ok {
		t.Error("unknown system role accepted")
	}
	full := "https://purl.imsglobal.org/spec/lti-nrps/scope/contextmembership.readonly"
	if got, _ := ScopeURI("nrps.membership.readonly"); got != full {
		t.Errorf("scope alias: %q", got)
	}
	if got, ok := ScopeURI(full); !ok || got != full {
		t.Error("full scope URI not accepted")
	}
}

func TestReservedEmail(t *testing.T) {
	for _, ok := range []string{"a@example.com", "a@example.org", "a@example.net", "a@x.example", "a@x.invalid", "a@x.test", "A@EXAMPLE.COM"} {
		if !reservedEmail.MatchString(ok) {
			t.Errorf("%s rejected", ok)
		}
	}
	for _, bad := range []string{"a@gmail.com", "a@school.edu", "a@example.com.evil.io", "a@notexample.com"} {
		if reservedEmail.MatchString(bad) {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestStarter(t *testing.T) {
	out, err := Starter(StarterOptions{
		LoginURL: "http://localhost:5000/lti/login", LaunchURL: "http://localhost:5000/lti/launch",
		JWKSURL: "http://localhost:5000/jwks", AcceptedText: `data-ok="1"`,
	})
	if err != nil {
		t.Fatal(err)
	}
	s, err := Parse("starter", out)
	if err != nil {
		t.Fatal(err)
	}
	tool := s.Tools[0]
	if tool.Name != "my-tool" || tool.JWKSURL != "http://localhost:5000/jwks" || tool.Markers.Accepted.BodyContains != `data-ok="1"` {
		t.Fatalf("unexpected tool: %+v", tool)
	}
	if !strings.Contains(string(out), "# deep_linking_url:") {
		t.Fatal("unset options should stay as comments")
	}
	// Every run signs with the same key, made the first time (KEY-01).
	if s.Options["key"] != "greenroom-key.pem" {
		t.Fatalf("options: %#v", s.Options)
	}
	if _, err := Starter(StarterOptions{LoginURL: "nope", LaunchURL: "http://x/launch"}); err == nil {
		t.Fatal("a bad URL produced a starter file")
	}
}

// TestSchemaMatchesModel fails when a field is added to the Go model but not to
// the published JSON Schema, or the other way round.
func TestSchemaMatchesModel(t *testing.T) {
	raw, err := os.ReadFile("../../../schema/greenroom.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	compare(t, "$", reflect.TypeOf(Scenario{}), schema)
}

func compare(t *testing.T, at string, typ reflect.Type, node map[string]any) {
	t.Helper()
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	props, _ := node["properties"].(map[string]any)
	if node["additionalProperties"] != false {
		t.Errorf("%s: schema object must set additionalProperties: false", at)
	}
	var model, inSchema []string
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		model = append(model, name)
		sub, ok := props[name].(map[string]any)
		if !ok {
			continue
		}
		ft := f.Type
		for ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		switch {
		case ft.Kind() == reflect.Struct:
			compare(t, at+"."+name, ft, sub)
		case ft.Kind() == reflect.Slice && ft.Elem().Kind() == reflect.Struct:
			items, _ := sub["items"].(map[string]any)
			compare(t, at+"."+name+"[]", ft.Elem(), items)
		}
	}
	for k := range props {
		inSchema = append(inSchema, k)
	}
	sort.Strings(model)
	sort.Strings(inSchema)
	if !reflect.DeepEqual(model, inSchema) {
		t.Errorf("%s: model fields %v, schema properties %v", at, model, inSchema)
	}
}

// TestReadmeExample keeps the scenario and error example in README.md true:
// the README's YAML must load, and breaking its login URL must print exactly
// the error the README shows.
func TestReadmeExample(t *testing.T) {
	raw, err := os.ReadFile("../../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(raw), "## Scenarios")
	if !ok {
		t.Fatal("README has no Scenarios section")
	}
	block := func(lang string) string {
		_, rest, ok := strings.Cut(section, "```"+lang+"\n")
		if !ok {
			t.Fatalf("README Scenarios section has no %s block", lang)
		}
		body, _, _ := strings.Cut(rest, "```")
		return body
	}
	yml, want := block("yaml"), block("text")
	if _, err := Parse("greenroom.yaml", []byte(yml)); err != nil {
		t.Fatalf("README scenario does not load:\n%v", err)
	}
	broken := strings.Replace(yml, "http://localhost:3000/login", "localhost:3000/login", 1)
	_, err = Parse("greenroom.yaml", []byte(broken))
	if err == nil {
		t.Fatal("the broken README scenario loaded")
	}
	if got := err.Error(); strings.TrimSpace(got) != strings.TrimSpace(want) {
		t.Fatalf("README shows:\n%s\nGreenroom prints:\n%s", want, got)
	}
}

func TestStarterHasSchemaLine(t *testing.T) {
	out, err := Starter(StarterOptions{LoginURL: "http://a/login", LaunchURL: "http://a/launch", AcceptedText: "<b>ok</b> & done"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(out), "# yaml-language-server: $schema="+SchemaURL("")+"\n") {
		t.Fatalf("starter does not begin with the schema line:\n%s", out)
	}
	// A release names its own schema; a development build or a snapshot, main's.
	for version, ref := range map[string]string{
		"0.1.0": "v0.1.0", "0.1.0-rc.3": "v0.1.0-rc.3", "dev": "main", "": "main", "0.1.0-rc.2-SNAPSHOT-cfa772b": "main",
	} {
		if got, want := SchemaURL(version), "https://raw.githubusercontent.com/mghabin/greenroom/"+ref+"/schema/greenroom.schema.json"; got != want {
			t.Errorf("SchemaURL(%q) = %s, want %s", version, got, want)
		}
	}
	if !strings.Contains(string(out), `"<b>ok</b> & done"`) {
		t.Fatalf("accepted text was escaped:\n%s", out)
	}
}

func TestActions(t *testing.T) {
	yml := strings.Replace(minimal, "    target_link_uri: http://localhost:3000/launch\n", `    target_link_uri: http://localhost:3000/launch
    actions:
      after_launch:
        - name: post a grade
          request: { method: post, path: /api/grade, json: { score: 9, passed: true } }
          expect: { status: 201 }
        - name: read the roster
          request: { path: "/api/roster?all=1", headers: { X-Course: bio } }
`, 1)
	s, err := Parse("s.yaml", []byte(yml))
	if err != nil {
		t.Fatal(err)
	}
	a := s.Tools[0].AfterLaunch()
	if len(a) != 2 || a[0].Request.Method != http.MethodPost || a[1].Request.Method != http.MethodGet || a[0].Expect.Status != 201 || a[1].Expect != nil {
		t.Fatalf("actions: %+v", a)
	}
	if body, ok := a[0].Request.JSON.(map[string]any); !ok || body["passed"] != true || a[1].Request.Headers["X-Course"] != "bio" {
		t.Fatalf("action bodies: %+v", a)
	}
	var none Tool
	if none.AfterLaunch() != nil {
		t.Error("a tool without actions has some")
	}
}

func TestActionProblems(t *testing.T) {
	yml := strings.Replace(minimal, "    target_link_uri: http://localhost:3000/launch\n", `    target_link_uri: http://localhost:3000/launch
    actions:
      after_launch:
        - name: twice
          request: { method: trace, path: "https://elsewhere.example/api" }
        - name: twice
          request: { path: /api, json: { a: 1 }, form: { b: "2" }, headers: { Cookie: "s=1" } }
          expect: { status: 42 }
        - request: { path: "//evil.example/x" }
`, 1)
	got := map[string]bool{}
	for _, p := range problems(t, yml) {
		got[p.Path+": "+p.Message] = true
	}
	const at = "tools[0].actions.after_launch"
	for _, want := range []string{
		at + `[0].request.method: "TRACE" is not a method an action can send`,
		at + `[0].request.path: "https://elsewhere.example/api" is not a path on the tool's site`,
		at + `[1].name: action "twice" is defined twice`,
		at + "[1].request: json and form are both set",
		at + "[1].request: a GET action has a body",
		at + `[1].request.headers: header "Cookie" cannot be set`,
		at + "[1].expect.status: 42 is not an HTTP status code",
		at + "[2].name: is required",
		at + `[2].request.path: "//evil.example/x" is not a path on the tool's site`,
	} {
		if !got[want] {
			t.Errorf("missing problem %q in %v", want, got)
		}
	}
	if len(got) != 9 {
		t.Errorf("%d problems, want 9: %v", len(got), got)
	}
}

// A scenario may set the options of the commands that load it (CFG-06):
// strings, numbers, booleans and lists of them, by flag name.
func TestOptions(t *testing.T) {
	s, err := Parse("s.yaml", []byte(minimal+"options:\n  token-lifetime: 30s\n  seed: 42\n  suite: [core, security]\n  verbose: true\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Options) != 4 || s.Options["token-lifetime"] != "30s" || s.Options["verbose"] != true {
		t.Fatalf("options: %#v", s.Options)
	}
	if p := problems(t, minimal+"options:\n  token-lifetime: { nested: 1 }\n"); len(p) != 1 || !strings.Contains(p[0].Path, "options") {
		t.Errorf("an option that is a mapping: %+v", p)
	}
	if p := problems(t, minimal+"options:\n  Token Lifetime: 30s\n"); len(p) != 1 || !strings.Contains(p[0].Path, "options") {
		t.Errorf("an option no flag could be named: %+v", p)
	}
}

// A baseline entry names a check, says why and until when, and may name one
// of the scenario's tools (CHK-06). A date may be quoted or not.
func TestBaseline(t *testing.T) {
	s, err := Parse("s.yaml", []byte(minimal+`baseline:
  - check: SEC-10
    reason: The nonce store lands in March.
    until: 2027-03-31
  - { check: SEC-12, tool: t, reason: Later., until: "2027-06-30" }
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Baseline) != 2 || s.Baseline[0].Until != "2027-03-31" || s.Baseline[1].Until != "2027-06-30" || s.Baseline[1].Tool != "t" {
		t.Fatalf("baseline: %+v", s.Baseline)
	}

	var paths []string
	for _, p := range problems(t, minimal+`baseline:
  - check: sec-10
    tool: nobody
    until: 31/03/2027
  - { check: SEC-12, reason: Later., until: 2027-06-30 }
  - { check: SEC-12, reason: Again., until: 2027-07-31 }
  - { check: SEC-12, tool: t, reason: Only t., until: 2027-07-31 }
  - { reason: No check. }
`) {
		paths = append(paths, p.Path)
	}
	want := []string{"baseline[0].check", "baseline[0].tool", "baseline[0].reason", "baseline[0].until", "baseline[2]", "baseline[4].check", "baseline[4].until"}
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("problems at %v, want %v", paths, want)
	}

	// A rule from outside the package reports with the scenario's own
	// problems, with line numbers.
	rule := func(s *Scenario) []Problem {
		return []Problem{{Path: "baseline[0].check", Message: "there is no check " + s.Baseline[0].Check}}
	}
	_, err = Parse("s.yaml", []byte(minimal+"baseline:\n  - { check: SEC-99, reason: Later., until: 2027-01-01 }\n"), rule)
	var se *Error
	if !errors.As(err, &se) || len(se.Problems) != 1 || se.Problems[0].Line != 12 || !strings.Contains(se.Error(), "s.yaml:12:") {
		t.Errorf("a rule's problem: %v", err)
	}
}
