// Command specs downloads the public descriptions that Greenroom's
// conformance tests check against, such as 1EdTech's OpenAPI description of
// Assignment and Grade Services (AGS-06), into .specs at the repository's
// root. Run it there:
//
//	go run ./internal/tools/specs
//
// Each download must match the SHA-256 pinned in internal/specs; one that
// does not is refused and the command fails. CI runs it before the tests.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/mghabin/greenroom/internal/specs"
)

func main() {
	dir := flag.String("dir", specs.Dir, "directory to keep the descriptions in")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client := &http.Client{Timeout: 30 * time.Second}
	failed := false
	for _, s := range specs.All {
		downloaded, err := fetch(ctx, client, s, *dir)
		switch {
		case err != nil:
			fmt.Fprintln(os.Stderr, "specs:", err)
			failed = true
		case downloaded:
			fmt.Printf("specs: downloaded %s\n", s.Title)
		default:
			fmt.Printf("specs: %s is already in %s\n", s.Title, *dir)
		}
	}
	if failed {
		os.Exit(1)
	}
}

// fetch tries a download three times, a few seconds apart, since a
// publisher's site can fail for a moment. A file that is not the pinned
// description is refused at once: trying again would not change it.
func fetch(ctx context.Context, client *http.Client, s specs.Spec, dir string) (bool, error) {
	var err error
	for attempt := 1; attempt <= 3; attempt++ {
		var downloaded bool
		if downloaded, err = s.Fetch(ctx, client, dir); err == nil || errors.Is(err, specs.ErrMismatch) {
			return downloaded, err
		}
		select {
		case <-ctx.Done():
			return false, err
		case <-time.After(time.Duration(attempt) * 3 * time.Second):
		}
	}
	return false, err
}
