package scenario

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// FuzzParse: Parse never panics, the YAML library never panics inside it
// (Parse would report errYAMLPanic), and every scenario it accepts holds
// what the rest of Greenroom relies on without checking again. The seeds
// are the starter, the end-to-end scenarios and the samples' scenarios, and
// testdata/fuzz/FuzzParse keeps every input the fuzzer has failed on. go
// test runs the seeds; the nightly workflow fuzzes.
func FuzzParse(f *testing.F) {
	starter, err := Starter(StarterOptions{LoginURL: "http://localhost:3000/login", LaunchURL: "http://localhost:3000/launch"})
	if err != nil {
		f.Fatal(err)
	}
	f.Add(starter)
	seeds, _ := filepath.Glob(filepath.Join("..", "..", "..", "tests", "e2e", "testdata", "*.yaml"))
	for _, p := range seeds {
		if b, err := os.ReadFile(p); err == nil {
			f.Add(b)
		}
	}
	f.Add([]byte("tools: []\n"))
	f.Add([]byte("{"))
	f.Add([]byte("tools:\n  - &a {name: x}\n  - *a\n"))

	f.Fuzz(func(t *testing.T, data []byte) {
		s, err := Parse("fuzz.yaml", data)
		if errors.Is(err, errYAMLPanic) {
			t.Fatalf("the YAML library panicked: %v", err)
		}
		if err != nil {
			return
		}
		if len(s.Tools) == 0 || len(s.Memberships) == 0 {
			t.Fatalf("accepted a scenario with %d tools and %d memberships", len(s.Tools), len(s.Memberships))
		}
		for _, tool := range s.Tools {
			if tool.ClientID == "" || len(tool.Deployments) == 0 || len(tool.RedirectURIs) == 0 {
				t.Fatalf("tool %q lacks its defaults: %+v", tool.Name, tool)
			}
		}
		for _, m := range s.Memberships {
			if _, ok := s.User(m.User); !ok {
				t.Fatalf("membership of unknown user %q", m.User)
			}
			if _, ok := s.Context(m.Context); !ok {
				t.Fatalf("membership in unknown context %q", m.Context)
			}
		}
		_ = s.String()
	})
}
