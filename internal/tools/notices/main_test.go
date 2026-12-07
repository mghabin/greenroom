package main

import (
	"debug/buildinfo"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

func TestNoticeFiles(t *testing.T) {
	fsys := fstest.MapFS{
		"LICENSE":       {Data: []byte("MIT")},
		"NOTICE.md":     {Data: []byte("notice")},
		"PATENTS":       {Data: []byte("patents")},
		"COPYING":       {Data: []byte("copying")},
		"license.go":    {Data: []byte("package x")},
		"README.md":     {Data: []byte("readme")},
		"LICENSES/a.md": {Data: []byte("nested")},
	}
	files, err := noticeFiles(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range files {
		names = append(names, f.Name)
	}
	if got, want := strings.Join(names, " "), "COPYING LICENSE NOTICE.md PATENTS"; got != want {
		t.Errorf("notice files %q, want %q", got, want)
	}
}

func TestRenderIsStable(t *testing.T) {
	comps := []component{{
		Title: "example.com/m v1.0.0",
		Home:  "https://pkg.go.dev/example.com/m@v1.0.0",
		Files: []file{{Name: "LICENSE", Text: "line one\r\nline two\r\n\r\n"}},
	}}
	a, b := render(comps), render(comps)
	if string(a) != string(b) {
		t.Fatal("the same components rendered differently")
	}
	text := string(a)
	for _, want := range []string{"\nexample.com/m v1.0.0\n", "--- LICENSE ---\n\nline one\nline two\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("notices lack %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "\r") {
		t.Error("notices keep carriage returns")
	}
}

func TestModuleTitle(t *testing.T) {
	for _, c := range []struct{ path, version, rpath, rversion, want string }{
		{"example.com/m", "v1.2.3", "", "", "example.com/m v1.2.3"},
		{"example.com/m", "v1.2.3", "example.com/fork", "v1.2.4", "example.com/m v1.2.3 => example.com/fork v1.2.4"},
		{"example.com/m", "v1.2.3", "../local", "", "example.com/m v1.2.3 => ../local"},
	} {
		if got := moduleTitle(c.path, c.version, c.rpath, c.rversion); got != c.want {
			t.Errorf("moduleTitle = %q, want %q", got, c.want)
		}
	}
}

// The check passes a binary whose Go and modules all have entries, and
// names exactly what is missing otherwise. The test binary stands in for
// a release binary: it carries build information the same way.
func TestCheckBinaries(t *testing.T) {
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	info, err := buildinfo.ReadFile(bin)
	if err != nil {
		t.Skipf("the test binary has no build information: %v", err)
	}
	titles := []string{goTitle(info.GoVersion)}
	for _, d := range info.Deps {
		title := moduleTitle(d.Path, d.Version, "", "")
		if r := d.Replace; r != nil {
			title = moduleTitle(d.Path, d.Version, r.Path, r.Version)
		}
		titles = append(titles, title)
	}
	complete := strings.Join(titles, "\n") + "\n"
	if err := checkBinaries([]byte(complete), []string{bin}); err != nil {
		t.Fatalf("complete notices: %v", err)
	}

	missing := titles[len(titles)-1]
	partial := strings.Join(titles[:len(titles)-1], "\n") + "\n"
	err = checkBinaries([]byte(partial), []string{bin})
	if err == nil || !strings.Contains(err.Error(), missing) {
		t.Fatalf("without %q: error %v, want one naming it", missing, err)
	}

	if err := checkBinaries([]byte(complete), []string{bin + ".does-not-exist"}); err == nil {
		t.Fatal("a missing binary passed the check")
	}
}
