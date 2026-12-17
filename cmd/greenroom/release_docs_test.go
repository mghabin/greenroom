package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestDocsNameTheNewestRelease keeps the install instructions true: every
// image tag and Action ref in the README and the tutorials is the newest
// release's in CHANGELOG.md, and every clone of the repository checks out
// that release's tag, so a sample matches the binary beside it. A release candidate is used by its own tag;
// from 0.1.0, the Action is used by its major tag, which follows each
// release (DST-02, DST-04). So a release that changes the version cannot
// leave the docs pointing at one that does not exist.
func TestDocsNameTheNewestRelease(t *testing.T) {
	changelog, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^## \[((\d+)\.\d+\.\d+(-[0-9A-Za-z.-]+)?)\]`).FindSubmatch(changelog)
	if m == nil {
		t.Skip("CHANGELOG.md has no release yet")
	}
	version, major, pre := string(m[1]), string(m[2]), len(m[3]) > 0
	wantImage := "ghcr.io/mghabin/greenroom:" + version
	wantAction := "mghabin/greenroom@v" + version
	if !pre {
		wantAction = "mghabin/greenroom@v" + major
	}

	files := []string{"../../README.md"}
	tutorials, err := filepath.Glob("../../docs/tutorials/*.md")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, tutorials...)
	wantClone := "git clone --branch v" + version + " https://github.com/mghabin/greenroom"
	clone := regexp.MustCompile(`git clone [^\n]*github\.com/mghabin/greenroom[^\s]*`)
	image := regexp.MustCompile(`ghcr\.io/mghabin/greenroom:[0-9A-Za-z.-]+`)
	action := regexp.MustCompile(`mghabin/greenroom@v[0-9A-Za-z.-]+`)
	images := 0
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, got := range image.FindAllString(string(raw), -1) {
			images++
			if got = strings.TrimRight(got, "."); got != wantImage {
				t.Errorf("%s pulls %s; the newest release is %s", filepath.Base(f), got, wantImage)
			}
		}
		for _, got := range clone.FindAllString(string(raw), -1) {
			if got != wantClone {
				t.Errorf("%s clones with %q; want %q", filepath.Base(f), got, wantClone)
			}
		}
		for _, got := range action.FindAllString(string(raw), -1) {
			if got = strings.TrimRight(got, "."); got != wantAction {
				t.Errorf("%s uses %s; the newest release is used as %s", filepath.Base(f), got, wantAction)
			}
		}
	}
	if images == 0 {
		t.Error("README.md names no image to run; its quick start should")
	}
}
