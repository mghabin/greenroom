// Command broken-tool is a deliberately vulnerable LTI 1.3 tool, for seeing
// Greenroom's security checks fail the way they would against a real bug.
// It is Greenroom's own strict test tool with flaws switched on; each flaw
// makes exactly one check fail. It answers deep linking requests at once,
// signed with a key it makes when it starts and publishes at /jwks.
//
// It accepts forged launches by design. Run it on your machine or in CI,
// never where anyone else can reach it.
package main

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/testtool"
)

// defaultFlaws are four common LTI security bugs: an unsigned token
// accepted (SEC-02), the audience not checked (SEC-06), the nonce not
// checked (SEC-10) and an unknown deployment accepted (SEC-12).
var defaultFlaws = []testtool.Flaw{testtool.AllowAlgNone, testtool.SkipAudience, testtool.SkipNonce, testtool.SkipDeployment}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	issuer, toolURL := strings.TrimRight(os.Getenv("GREENROOM_ISSUER"), "/"), strings.TrimRight(os.Getenv("TOOL_URL"), "/")
	if issuer == "" || toolURL == "" {
		return errors.New("set GREENROOM_ISSUER to Greenroom's issuer, such as http://localhost:7357, and TOOL_URL to this tool's URL as Greenroom reaches it, such as http://localhost:3000")
	}
	flaws := defaultFlaws
	if v, ok := os.LookupEnv("FLAWS"); ok {
		flaws = nil
		for _, f := range strings.Split(v, ",") {
			if f = strings.TrimSpace(f); f != "" && f != "none" {
				flaws = append(flaws, testtool.Flaw(f))
			}
		}
	}
	key, err := keys.Generate()
	if err != nil {
		return fmt.Errorf("cannot make the tool's signing key: %w", err)
	}
	tool := testtool.New(testtool.Config{
		Issuer:       issuer,
		ClientID:     env("CLIENT_ID", "broken-tool"),
		DeploymentID: env("DEPLOYMENT_ID", "dep-1"),
		AuthURL:      issuer + "/auth",
		JWKSURL:      issuer + "/.well-known/jwks.json",
		LaunchURL:    toolURL + "/launch",
		Flaws:        flaws,
		Key:          key,
	})
	addr := env("ADDR", ":3000")
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("cannot listen on %s: %w", addr, err)
	}
	// Logged once the port is open, so that whoever waits for this line can launch.
	log.Printf("broken-tool listening on %s with flaws %v. It accepts forged launches: do not expose it.", ln.Addr(), flaws)
	srv := &http.Server{Handler: tool.Handler(), ReadHeaderTimeout: 5 * time.Second}
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}
