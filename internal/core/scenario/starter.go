package scenario

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"text/template"
)

// SchemaURL is where editors fetch the scenario JSON Schema for completion
// and checks, for a scenario written by the given version of Greenroom: a
// release's own tag, so that the schema matches the binary, and main for a
// development build.
func SchemaURL(version string) string {
	ref := "main"
	if releaseVersion.MatchString(version) && !strings.Contains(version, "SNAPSHOT") {
		ref = "v" + version
	}
	return "https://raw.githubusercontent.com/mghabin/greenroom/" + ref + "/schema/greenroom.schema.json"
}

var releaseVersion = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.]+)?$`)

// StarterOptions are the answers greenroom init collects (CFG-03).
type StarterOptions struct {
	ToolName       string
	LoginURL       string
	LaunchURL      string
	DeepLinkingURL string
	JWKSURL        string
	// AcceptedText is text that appears only on the tool's page after a successful launch.
	AcceptedText string
	// Version is Greenroom's version, which picks the schema the file names.
	Version string
}

// Starter renders a commented scenario for one tool and checks that it loads.
func Starter(o StarterOptions) ([]byte, error) {
	if o.ToolName == "" {
		o.ToolName = "my-tool"
	}
	var b bytes.Buffer
	if err := starterTmpl.Execute(&b, o); err != nil {
		return nil, err
	}
	if _, err := Parse("greenroom init", b.Bytes()); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// q quotes a string as a YAML double-quoted scalar (JSON strings are valid YAML).
// HTML characters stay as they are, so the file reads the way it was typed.
func q(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // encoding a string cannot fail
	return strings.TrimSuffix(b.String(), "\n")
}

var starterTmpl = template.Must(template.New("starter").Funcs(template.FuncMap{"q": q, "schema": SchemaURL}).Parse(
	`# yaml-language-server: $schema={{schema .Version}}
# Greenroom scenario: the LMS Greenroom pretends to be when it launches your tool.
# Start it with:  greenroom up --scenario <this file>
# The first line gives editors completion and checks for every field.
# Use made-up people only: Greenroom never handles real student data.

platform:
  name: Greenroom Academy
  # issuer: http://localhost:7357   # defaults to the address Greenroom listens on

tools:
  - name: {{q .ToolName}}
    # client_id defaults to the tool name.
    login_url: {{q .LoginURL}}            # OIDC login initiation URL
    login_method: get                     # get (redirect) or post (auto-submitting form)
    target_link_uri: {{q .LaunchURL}}     # where launches land
    # redirect_uris default to [target_link_uri]. Matching is exact.
{{- if .DeepLinkingURL}}
    deep_linking_url: {{q .DeepLinkingURL}}
{{- else}}
    # deep_linking_url: http://localhost:3000/deep-link
{{- end}}
{{- if .JWKSURL}}
    jwks_url: {{q .JWKSURL}}             # your tool's public keys: they verify its token requests and deep linking responses
{{- else}}
    # jwks_url: http://localhost:3000/.well-known/jwks.json
{{- end}}
    deployments: [dep-1]
    scopes: [ags.lineitem, ags.score, ags.result.readonly, nrps.membership.readonly]
    # custom: { course_theme: dark }      # sent in the custom claim
{{- if .AcceptedText}}
    markers:
      # How Greenroom tells that your tool accepted a launch.
      accepted: { status: 200, body_contains: {{q .AcceptedText}} }
{{- else}}
    # markers:
    #   accepted: { status: 200, body_contains: 'data-greenroom="launched"' }
{{- end}}

contexts:
  - id: bio-101
    label: BIO 101
    title: Introduction to Biology
    links:
      - { id: bio-101-cells, title: "Week 1: Cells" }

users:
  - { id: rivera, name: Dana Rivera, roles: [Faculty] }
  - { id: noor, name: Noor Haddad, roles: [Student] }

memberships:
  - { context: bio-101, user: rivera, roles: [Instructor] }
  - { context: bio-101, user: noor, roles: [Learner] }

# Checks your tool is expected to fail for now, so that greenroom test passes
# while you fix them. Past its date, an entry fails the run again.
# baseline:
#   - { check: SEC-10, reason: "The nonce store ships in March.", until: 2027-03-31 }

# Options for the commands that load this scenario, by flag name. A flag or a
# GREENROOM_* environment variable beats them.
options:
  # Sign with this key on every run, so the copy of Greenroom's key set your
  # tool caches stays valid from one run to the next. Greenroom makes the
  # file the first time, next to this one. It is a test key: keep it out of
  # version control. Remove the line for a new key in memory each run.
  key: greenroom-key.pem
  # addr: 127.0.0.1:7357   # where Greenroom listens; the issuer follows the port
  # token-lifetime: 30s
`))
