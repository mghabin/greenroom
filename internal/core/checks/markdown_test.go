package checks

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
	for _, c := range All() {
		row := "| [" + c.ID + "](#" + strings.ToLower(c.ID) + ") | " + c.Title + " | "
		if !strings.Contains(page, row) || !strings.Contains(page, "\n### "+c.ID+"\n") || !strings.Contains(page, c.Fix) {
			t.Errorf("%s is missing from the page or its index", c.ID)
		}
	}
	for _, want := range []string{
		"## Core: valid launches your tool must accept\n",
		"Test only tools you own or are authorised to test.\n",
		"## Security: broken and forged launches your tool must reject\n",
		"**Rejects a replayed nonce.** Severity: error. The tool must reject every launch this check makes.\n",
		"  2. As Instructor: the accepted launch's ID token sent in answer to a new login.\n",
		"- **Based on:** [1EdTech Security Framework 1.0](https://www.imsglobal.org/spec/security/v1p0/)\n",
		"## Services: the calls your tool makes to the platform's services\n",
		"  1. As Instructor: a valid launch, then the scenario's actions; the scores it posts must be well-formed.\n",
		"  1. As Instructor: a valid launch, then the scenario's actions with the roster one member per page; it must read every page of the roster it starts.\n",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page does not contain %q", want)
		}
	}
}

// The committed reference page must be what Markdown writes (CHK-05). CI's
// normalize step regenerates it; locally, run go generate ./internal/core/checks.
func TestReferenceIsCurrent(t *testing.T) {
	var b bytes.Buffer
	if err := Markdown(&b); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join("..", "..", "..", filepath.FromSlash(ReferencePath)))
	if err != nil {
		t.Fatalf("%v. Run go generate ./internal/core/checks to write it.", err)
	}
	if !bytes.Equal(got, b.Bytes()) {
		t.Errorf("%s is out of date. Run go generate ./internal/core/checks.", ReferencePath)
	}
}

func TestSuiteNames(t *testing.T) {
	for s, want := range map[Suite]string{Core: "Core", Security: "Security", Services: "Services", "": ""} {
		if got := s.Name(); got != want {
			t.Errorf("%q.Name() = %q", s, got)
		}
		if s != "" && s.Intro() == "" {
			t.Errorf("%s has no intro", s)
		}
	}
}
