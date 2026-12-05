package scenario

import (
	_ "embed"
)

//go:embed demo.yaml
var demoYAML []byte

// DemoName is the name shown for the built-in demo in messages.
const DemoName = "built-in demo (Greenroom Academy)"

// Demo returns a fresh copy of the built-in Greenroom Academy scenario.
func Demo() *Scenario {
	s, err := Parse(DemoName, demoYAML)
	if err != nil {
		panic("the built-in demo scenario is invalid: " + err.Error()) // covered by tests
	}
	return s
}
