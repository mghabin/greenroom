// Command notices writes the third-party notices that ship with every
// release (LGL-04). Greenroom's binaries compile in Go's runtime and
// standard library and the modules it imports, and the inspector embeds
// front-end files; their licences ask for their notices to travel with
// them. The file gives each one's version, where it comes from, and its
// licence and notice files as published. GoReleaser runs it before it
// builds (.goreleaser.yaml, before hooks):
//
//	go run ./internal/tools/notices -out THIRD_PARTY_NOTICES.txt
//
// and then checks every binary it builds against the file, so a module
// that reaches a binary without its notice stops the release before
// anything is archived or published:
//
//	go run ./internal/tools/notices -check THIRD_PARTY_NOTICES.txt dist/greenroom_linux_amd64_v1/greenroom
package main

import (
	"bytes"
	"debug/buildinfo"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"github.com/mghabin/greenroom/internal/inspector"
)

// mainPackage is the command the notices are for.
const mainPackage = "github.com/mghabin/greenroom/cmd/greenroom"

// platforms are the release's, as in .goreleaser.yaml. A module that only
// one of them compiles in, such as a Windows console helper, is listed too.
var platforms = []string{"darwin/amd64", "darwin/arm64", "linux/amd64", "linux/arm64", "windows/amd64", "windows/arm64"}

// noticeFile matches the files a notice reproduces: LICENSE, LICENCE.md,
// COPYING, NOTICE, PATENTS and the like.
var noticeFile = regexp.MustCompile(`(?i)^(licen[cs]e|copying|notice|patents)([-._][^/]*)?$`)

// component is one entry of the notices.
type component struct {
	// Title heads the entry, such as "github.com/spf13/cobra v1.10.2"; the
	// check finds an entry by it.
	Title string
	// Home is where the component comes from.
	Home string
	// Files are its licence and notice files.
	Files []file
}

type file struct{ Name, Text string }

func main() {
	out := flag.String("out", "", "write the notices to this file")
	check := flag.String("check", "", "check the binaries named after the flags against this notices file")
	flag.Parse()
	var err error
	switch {
	case *out != "" && *check == "" && flag.NArg() == 0:
		var comps []component
		if comps, err = components(); err == nil {
			err = os.WriteFile(*out, render(comps), 0o644)
		}
	case *check != "" && *out == "" && flag.NArg() > 0:
		var notices []byte
		if notices, err = os.ReadFile(*check); err == nil {
			err = checkBinaries(notices, flag.Args())
		}
		if err == nil {
			fmt.Printf("notices: %s covers every module of the %d binaries\n", *check, flag.NArg())
		}
	default:
		err = errors.New("use -out FILE, or -check FILE followed by the binaries to check")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "notices:", err)
		os.Exit(1)
	}
}

// components lists what the release includes: Go, every module compiled
// into greenroom on any release platform, in path order, and every file
// the inspector embeds.
func components() ([]component, error) {
	goroot, err := goEnv("GOROOT")
	if err != nil {
		return nil, err
	}
	version, err := goEnv("GOVERSION")
	if err != nil {
		return nil, err
	}
	files, err := noticeFiles(os.DirFS(goroot))
	if err != nil {
		return nil, fmt.Errorf("the licence of Go in %s: %w", goroot, err)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("there is no licence file in GOROOT, %s", goroot)
	}
	comps := []component{{Title: goTitle(version), Home: "https://go.dev", Files: files}}

	mods, err := modules()
	if err != nil {
		return nil, err
	}
	for _, m := range mods {
		files, err := noticeFiles(os.DirFS(m.Dir))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", m.title(), err)
		}
		if len(files) == 0 {
			return nil, fmt.Errorf("%s has no licence or notice file in %s", m.title(), m.Dir)
		}
		comps = append(comps, component{Title: m.title(), Home: "https://pkg.go.dev/" + m.Path + "@" + m.Version, Files: files})
	}

	for _, v := range inspector.Vendored {
		text, err := fs.ReadFile(inspector.Assets(), v.License)
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w; run scripts/vendor-assets.sh", v.Name, v.Version, err)
		}
		comps = append(comps, component{Title: v.Name + " " + v.Version, Home: v.Home, Files: []file{{Name: "LICENSE", Text: string(text)}}})
	}
	return comps, nil
}

// module is a module compiled into greenroom.
type module struct {
	Path, Version string
	// Dir holds its source, or its replacement's.
	Dir string
	// ReplacePath and ReplaceVersion name its replacement, if it has one.
	ReplacePath, ReplaceVersion string
}

func (m module) title() string {
	return moduleTitle(m.Path, m.Version, m.ReplacePath, m.ReplaceVersion)
}

// listFormat makes go list print, for each package of a module other than
// Greenroom's own: path, version and directory, then, for a replaced
// module, its replacement's directory, path and version instead.
const listFormat = "{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t" +
	"{{with .Replace}}{{.Dir}}\t{{.Path}}\t{{.Version}}{{else}}{{.Dir}}{{end}}{{end}}{{end}}"

// modules lists the modules greenroom compiles in on any release platform.
func modules() ([]module, error) {
	byPath := map[string]module{}
	for _, p := range platforms {
		goos, goarch, _ := strings.Cut(p, "/")
		cmd := exec.Command("go", "list", "-deps", "-f", listFormat, mainPackage)
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("go list for %s: %w: %s", p, err, strings.TrimSpace(stderr.String()))
		}
		for _, line := range strings.Split(string(out), "\n") {
			if line = strings.TrimSpace(line); line == "" {
				continue
			}
			f := strings.Split(line, "\t")
			if len(f) != 3 && len(f) != 5 {
				return nil, fmt.Errorf("go list printed %q", line)
			}
			m := module{Path: f[0], Version: f[1], Dir: f[2]}
			if len(f) == 5 {
				m.ReplacePath, m.ReplaceVersion = f[3], f[4]
			}
			byPath[m.Path] = m
		}
	}
	mods := make([]module, 0, len(byPath))
	for _, path := range slices.Sorted(maps.Keys(byPath)) {
		mods = append(mods, byPath[path])
	}
	return mods, nil
}

// noticeFiles reads the licence and notice files at the root of a
// module's source, in name order.
func noticeFiles(fsys fs.FS) ([]file, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	var files []file
	for _, e := range entries {
		if e.IsDir() || !noticeFile.MatchString(e.Name()) || strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		b, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			return nil, err
		}
		files = append(files, file{Name: e.Name(), Text: string(b)})
	}
	return files, nil
}

// goEnv reads one of the go command's settings.
func goEnv(name string) (string, error) {
	out, err := exec.Command("go", "env", name).Output()
	if err != nil {
		return "", fmt.Errorf("go env %s: %w", name, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// goTitle heads Go's entry, which covers the runtime and standard library
// every binary compiles in.
func goTitle(version string) string { return "The Go runtime and standard library, " + version }

// moduleTitle heads a module's entry: its path and version, and its
// replacement's when it has one.
func moduleTitle(path, version, replacePath, replaceVersion string) string {
	t := path + " " + version
	if replacePath != "" {
		t += " => " + strings.TrimSpace(replacePath+" "+replaceVersion)
	}
	return t
}

// rule separates the entries.
var rule = strings.Repeat("=", 80)

// render writes the notices as plain text: the same components always give
// the same bytes.
func render(comps []component) []byte {
	var b bytes.Buffer
	b.WriteString("Third-party notices for Greenroom\n\n" +
		"Greenroom's binaries and container image include the software below. Each\n" +
		"entry gives its version, where it comes from, and its licence and notice\n" +
		"files as its authors publish them.\n")
	for _, c := range comps {
		fmt.Fprintf(&b, "\n%s\n%s\n%s\n", rule, c.Title, c.Home)
		for _, f := range c.Files {
			text := strings.TrimRight(strings.ReplaceAll(f.Text, "\r\n", "\n"), "\n")
			fmt.Fprintf(&b, "\n--- %s ---\n\n%s\n", f.Name, text)
		}
	}
	return b.Bytes()
}

// checkBinaries reports every module compiled into the binaries, and every
// Go version they were built with, that the notices have no entry for.
func checkBinaries(notices []byte, binaries []string) error {
	titles := map[string]bool{}
	for _, line := range strings.Split(string(notices), "\n") {
		titles[line] = true
	}
	var missing []string
	for _, bin := range binaries {
		info, err := buildinfo.ReadFile(bin)
		if err != nil {
			return fmt.Errorf("%s: %w", bin, err)
		}
		want := []string{goTitle(info.GoVersion)}
		for _, d := range info.Deps {
			t := moduleTitle(d.Path, d.Version, "", "")
			if r := d.Replace; r != nil {
				t = moduleTitle(d.Path, d.Version, r.Path, r.Version)
			}
			want = append(want, t)
		}
		for _, t := range want {
			if !titles[t] {
				missing = append(missing, t)
			}
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return fmt.Errorf("the notices have no entry for:\n  %s\nRegenerate them with go run ./internal/tools/notices -out FILE", strings.Join(slices.Compact(missing), "\n  "))
	}
	return nil
}
