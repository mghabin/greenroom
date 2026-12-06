package report

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mghabin/greenroom/internal/core/doctor"
)

func TestDoctor(t *testing.T) {
	run := Run{Version: "1.2.3", Scenario: "greenroom.yaml", Tool: "my-tool", ToolURL: "http://tool.test/login"}
	ok := []doctor.Diagnosis{
		{Name: "Scenario", Status: doctor.OK, Detail: "greenroom.yaml."},
		{Name: "Auth request", Status: doctor.OK, Detail: "All 8 checks passed."},
		{Name: "Key set", Status: doctor.Skipped, Detail: "The scenario sets no jwks_url."},
	}
	var b bytes.Buffer
	Doctor(&b, run, ok, "greenroom test --scenario greenroom.yaml", PrettyOptions{})
	want := "Greenroom 1.2.3 · scenario greenroom.yaml · tool my-tool (http://tool.test/login)\n\n" +
		"  ✓ Scenario      greenroom.yaml.\n" +
		"  ✓ Auth request  All 8 checks passed.\n" +
		"  - Key set       The scenario sets no jwks_url.\n" +
		"\n" +
		"Greenroom and your tool work together. Next: greenroom test --scenario greenroom.yaml\n"
	if b.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", b.String(), want)
	}

	bad := append(ok[:2:2],
		doctor.Diagnosis{Name: "Clock", Status: doctor.Warning, Detail: "3m0s behind.", Fix: "Use NTP."},
		doctor.Diagnosis{Name: "Launch", Status: doctor.Problem, Detail: "Rejected.", Fix: "Match the registration."},
	)
	b.Reset()
	Doctor(&b, run, bad, "greenroom test", PrettyOptions{})
	for _, w := range []string{
		"  ! Clock         3m0s behind.\n                  fix  Use NTP.\n",
		"  ✗ Launch        Rejected.\n                  fix  Match the registration.\n",
		"\n1 problem. Fix the first one first",
	} {
		if !strings.Contains(b.String(), w) {
			t.Errorf("missing %q in:\n%s", w, b.String())
		}
	}

	b.Reset()
	Doctor(&b, run, bad[:3], "greenroom test", PrettyOptions{Color: true})
	if !strings.Contains(b.String(), "with \x1b[33m1 warning\x1b[0m. Next: greenroom test\n") {
		t.Errorf("warnings only:\n%q", b.String())
	}
}
