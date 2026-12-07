// Package specs pins the public descriptions that Greenroom's conformance
// tests check its services against, such as 1EdTech's OpenAPI description of
// Assignment and Grade Services (AGS-06).
//
// The descriptions are 1EdTech's publications, so the repository does not
// carry copies. go run ./internal/tools/specs downloads each one from where
// 1EdTech publishes it into Dir, and keeps it only if its SHA-256 is the one
// pinned here, so a test always checks against exactly the description it
// was written for. If 1EdTech publishes a new version, the download fails
// until someone reviews the change and updates the pin.
package specs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
)

// Dir is where descriptions are kept, relative to the repository's root.
// It is ignored by git.
const Dir = ".specs"

// maxSize bounds a download; every description is far smaller.
const maxSize = 4 << 20

// Spec is one published description.
type Spec struct {
	// Title says what it is, in messages.
	Title string
	// File is its name in Dir.
	File string
	// URL is where 1EdTech publishes it.
	URL string
	// SHA256 is the hex SHA-256 of the published file.
	SHA256 string
}

// AGSOpenAPI is 1EdTech's OpenAPI description of LTI Assignment and Grade
// Services 2.0: the file the Swagger view at
// https://www.imsglobal.org/spec/lti-ags/v2p0/openapi/ shows.
var AGSOpenAPI = Spec{
	Title:  "1EdTech's OpenAPI description of LTI Assignment and Grade Services 2.0",
	File:   "lti-ags-v2p0-openapi.yaml",
	URL:    "https://www.imsglobal.org/sites/default/files/specs/lti/1p3/openapi/openapi_full_0.yaml",
	SHA256: "a18563c2c9cc00c81b1b02dc6a9da6e743eb5cc6aeb6c6f072723d1348dad35f",
}

// All lists every description the conformance tests use.
var All = []Spec{AGSOpenAPI}

var (
	// ErrMissing means a description has not been downloaded.
	ErrMissing = errors.New("not downloaded")
	// ErrMismatch means a file is not the pinned description.
	ErrMismatch = errors.New("not the pinned description")
)

// Load reads the description from dir and checks that it is the pinned one.
// An error wraps ErrMissing when there is no file.
func (s Spec) Load(dir string) ([]byte, error) {
	path := filepath.Join(dir, s.File)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s is %w: there is no %s", s.Title, ErrMissing, path)
	}
	if err != nil {
		return nil, err
	}
	if err := s.check(data); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return data, nil
}

// Fetch downloads the description into dir, unless the pinned one is there
// already, and reports whether it downloaded. A download that does not
// match the pin is not kept.
func (s Spec) Fetch(ctx context.Context, client *http.Client, dir string) (bool, error) {
	if _, err := s.Load(dir); err == nil {
		return false, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("User-Agent", "greenroom-specs (+https://github.com/mghabin/greenroom)")
	resp, err := client.Do(req)
	if err != nil {
		return false, fmt.Errorf("download %s: %w", s.Title, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("download %s from %s: status %d", s.Title, s.URL, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return false, fmt.Errorf("download %s: %w", s.Title, err)
	}
	if len(data) > maxSize {
		return false, fmt.Errorf("download %s: over %d bytes", s.Title, maxSize)
	}
	if err := s.check(data); err != nil {
		return false, fmt.Errorf("%s from %s: %w", s.Title, s.URL, err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	// Write to a temporary file first, so a failed write never leaves a
	// partial description behind.
	tmp, err := os.CreateTemp(dir, s.File+".*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name()) // a no-op once renamed
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	return true, os.Rename(tmp.Name(), filepath.Join(dir, s.File))
}

// check reports whether data is the pinned description.
func (s Spec) check(data []byte) error {
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != s.SHA256 {
		return fmt.Errorf("%w: its SHA-256 is %s, not %s. 1EdTech may have published a new version: "+
			"review what changed, then update the pin in internal/specs", ErrMismatch, got, s.SHA256)
	}
	return nil
}
