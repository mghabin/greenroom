package main

import (
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/mghabin/greenroom/internal/suggest"
)

// Every option can be set three ways (CFG-06): by flag, by a GREENROOM_*
// environment variable, or in the scenario's options, in that order of
// precedence. A flag that a flag or a variable set is marked changed, so the
// scenario sets only what neither did.

// envName is the environment variable for a flag, such as GREENROOM_ADDR for
// --addr and GREENROOM_TOKEN_LIFETIME for --token-lifetime.
func envName(flag string) string {
	return "GREENROOM_" + strings.ToUpper(strings.ReplaceAll(flag, "-", "_"))
}

// notConfigurable are the flags only the command line sets.
var notConfigurable = map[string]bool{"help": true, "version": true}

// fileOptions are the flags that name a file. In a scenario's options, a
// relative path is relative to the scenario's folder, so that a scenario
// finds its files from wherever Greenroom runs.
var fileOptions = map[string]bool{"key": true, "tls-cert": true, "tls-key": true}

// applyEnv sets each flag the command line did not give from its
// environment variable. A list flag takes a comma-separated list.
func applyEnv(cmd *cobra.Command, lookup func(string) (string, bool)) error {
	var err error
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		if err != nil || f.Changed || notConfigurable[f.Name] {
			return
		}
		name := envName(f.Name)
		v, ok := lookup(name)
		if !ok {
			return
		}
		values := []string{v}
		if f.Value.Type() == "stringArray" {
			values = strings.Split(v, ",")
		}
		for _, value := range values {
			if e := cmd.Flags().Set(f.Name, strings.TrimSpace(value)); e != nil {
				err = usage(fmt.Sprintf("%s: %s=%q: %v", cmd.CommandPath(), name, v, e))
				return
			}
		}
	})
	return err
}

// applyOptions sets each flag a scenario's options name that neither a flag
// nor an environment variable set. An option may name a flag of another
// command that loads a scenario, so that one scenario serves greenroom up and
// greenroom test; one that names none of their flags is a mistake. source
// names the scenario in messages.
func applyOptions(cmd *cobra.Command, source string, options map[string]any) error {
	names := make([]string, 0, len(options))
	for name := range options {
		names = append(names, name)
	}
	slices.Sort(names)
	commands, known := scenarioFlags(cmd.Root())
	for _, name := range names {
		flag := strings.ReplaceAll(name, "_", "-")
		where := fmt.Sprintf("%s: options.%s", source, name)
		if flag == "scenario" || notConfigurable[flag] {
			return usage(fmt.Sprintf("%s: a scenario cannot set --%s; give it on the command line.", where, flag))
		}
		f := cmd.Flags().Lookup(flag)
		if f == nil {
			if known[flag] {
				continue // another command's option
			}
			msg := fmt.Sprintf("%s: greenroom %s have no --%s flag.", where, commands, flag)
			if s, ok := suggest.Closest(flag, slices.Sorted(maps.Keys(known))); ok {
				msg += fmt.Sprintf(" Did you mean %s?", s)
			}
			return usage(msg)
		}
		if f.Changed {
			continue
		}
		values, err := optionValues(options[name])
		if err != nil {
			return usage(fmt.Sprintf("%s %v", where, err))
		}
		for _, v := range values {
			if fileOptions[flag] && v != "" && !filepath.IsAbs(v) {
				v = filepath.Join(filepath.Dir(source), v)
			}
			if err := cmd.Flags().Set(flag, v); err != nil {
				return usage(fmt.Sprintf("%s: %v", where, err))
			}
		}
	}
	return nil
}

// optionValues turns an option's value from the scenario into flag values:
// a string, number or boolean gives one, and a list gives one for each item,
// as repeating the flag does.
func optionValues(v any) ([]string, error) {
	switch v := v.(type) {
	case string:
		return []string{v}, nil
	case bool:
		return []string{strconv.FormatBool(v)}, nil
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if _, nested := item.([]any); nested {
				return nil, fmt.Errorf("is a list in a list; give a list of strings or numbers")
			}
			one, err := optionValues(item)
			if err != nil {
				return nil, err
			}
			out = append(out, one...)
		}
		return out, nil
	}
	switch reflect.ValueOf(v).Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return []string{fmt.Sprint(v)}, nil
	}
	return nil, fmt.Errorf("is %v; give a string, a number, true or false, or a list", v)
}

// scenarioFlags returns the commands that load a scenario, such as "up,
// test, doctor and mcp", and the flags a scenario's options may name: theirs
// and those every command has.
func scenarioFlags(root *cobra.Command) (commands string, flags map[string]bool) {
	flags = map[string]bool{}
	add := func(f *pflag.Flag) {
		if !notConfigurable[f.Name] {
			flags[f.Name] = true
		}
	}
	root.PersistentFlags().VisitAll(add)
	var names []string
	for _, c := range root.Commands() {
		if c.Flags().Lookup("scenario") != nil {
			names = append(names, c.Name())
			c.Flags().VisitAll(add)
		}
	}
	if n := len(names); n > 1 {
		return strings.Join(names[:n-1], ", ") + " and " + names[n-1], flags
	}
	return strings.Join(names, ""), flags
}
