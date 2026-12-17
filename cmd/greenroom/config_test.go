package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// upCommand returns greenroom up from a fresh command tree, with args parsed.
func upCommand(t *testing.T, args ...string) *cobra.Command {
	t.Helper()
	root := newRoot(&app{stdout: io.Discard, stderr: io.Discard})
	cmd, _, err := root.Find([]string{"up"})
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.ParseFlags(args); err != nil {
		t.Fatal(err)
	}
	return cmd
}

func env(vars map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
}

// A flag beats its GREENROOM_* variable, which beats the scenario's options
// (CFG-06).
func TestOptionPrecedence(t *testing.T) {
	cmd := upCommand(t, "--addr", "127.0.0.1:1")
	if err := applyEnv(cmd, env(map[string]string{
		"GREENROOM_ADDR": "127.0.0.1:2", "GREENROOM_SEED": "7", "GREENROOM_ALLOW_HOST": "a.test:1, b.test:2",
	})); err != nil {
		t.Fatal(err)
	}
	if err := applyOptions(cmd, "s.yaml", map[string]any{
		"addr": "127.0.0.1:3", "seed": 9, "token_lifetime": "30s", "verbose": true,
		"suite": []any{"core"}, // greenroom test's, so up leaves it
	}); err != nil {
		t.Fatal(err)
	}
	for flag, want := range map[string]string{
		"addr": "127.0.0.1:1", "seed": "7", "token-lifetime": "30s", "verbose": "true", "allow-host": "[a.test:1,b.test:2]",
	} {
		if got := cmd.Flags().Lookup(flag).Value.String(); got != want {
			t.Errorf("--%s is %q, want %q", flag, got, want)
		}
	}

	// A list in the scenario is the flag repeated.
	cmd = upCommand(t)
	if err := applyOptions(cmd, "s.yaml", map[string]any{"allow-host": []any{"x.test:1", "y.test:2"}}); err != nil {
		t.Fatal(err)
	}
	if got := cmd.Flags().Lookup("allow-host").Value.String(); got != "[x.test:1,y.test:2]" {
		t.Errorf("--allow-host from a list: %s", got)
	}
}

func TestOptionMistakes(t *testing.T) {
	if err := applyEnv(upCommand(t), env(map[string]string{"GREENROOM_TOKEN_LIFETIME": "soon"})); err == nil ||
		!strings.Contains(err.Error(), `GREENROOM_TOKEN_LIFETIME="soon"`) {
		t.Errorf("a variable that is not a duration: %v", err)
	}
	for name, c := range map[string]struct {
		options map[string]any
		want    string
	}{
		"typo":     {map[string]any{"token-lifetme": "30s"}, "s.yaml: options.token-lifetme: greenroom up, test, doctor and mcp have no --token-lifetme flag. Did you mean token-lifetime?"},
		"init's":   {map[string]any{"out": "x.yaml"}, "have no --out flag"},
		"scenario": {map[string]any{"scenario": "other.yaml"}, "a scenario cannot set --scenario"},
		"nested":   {map[string]any{"allow-host": []any{[]any{"x"}}}, "is a list in a list"},
		"mapping":  {map[string]any{"seed": map[string]any{"n": 1}}, "give a string, a number, true or false, or a list"},
		"bad type": {map[string]any{"verbose": "maybe"}, "options.verbose"},
	} {
		if err := applyOptions(upCommand(t), "s.yaml", c.options); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

// End to end: a variable, and a scenario's option, reach the command.
func TestOptionsReachTheCommand(t *testing.T) {
	t.Run("variable", func(t *testing.T) {
		t.Setenv("GREENROOM_CLOCK", "yesterday")
		if code, _, errb := runCmd("up", "--addr", "127.0.0.1:0"); code != exitUsage || !strings.Contains(errb, "RFC 3339") {
			t.Errorf("GREENROOM_CLOCK: code %d, stderr %q", code, errb)
		}
	})

	path := filepath.Join(t.TempDir(), "greenroom.yaml")
	write := func(options string) {
		t.Helper()
		yml := `tools:
  - name: t
    login_url: http://localhost:3000/login
    target_link_uri: http://localhost:3000/launch
contexts:
  - { id: c1, title: Course }
users:
  - { id: u1, name: Pat Doe }
memberships:
  - { context: c1, user: u1, roles: [Learner] }
options:
` + options
		if err := os.WriteFile(path, []byte(yml), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("  clock: yesterday\n")
	if code, _, errb := runCmd("up", "--scenario", path, "--addr", "127.0.0.1:0"); code != exitUsage || !strings.Contains(errb, "RFC 3339") {
		t.Errorf("options.clock: code %d, stderr %q", code, errb)
	}
	// A file an option names is relative to the scenario's folder.
	write("  key: keys/greenroom-key.pem\n")
	if code, _, errb := runCmd("up", "--scenario", path, "--addr", "127.0.0.1:0"); code != exitUsage ||
		!strings.Contains(errb, filepath.Join(filepath.Dir(path), "keys", "greenroom-key.pem")) {
		t.Errorf("options.key: code %d, stderr %q", code, errb)
	}
	write("  clok: yesterday\n")
	if code, _, errb := runCmd("test", "--scenario", path); code != exitUsage || !strings.Contains(errb, "Did you mean clock?") {
		t.Errorf("options.clok: code %d, stderr %q", code, errb)
	}
}
