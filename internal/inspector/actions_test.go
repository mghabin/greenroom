package inspector

import (
	"strings"
	"testing"
)

func TestHomeActions(t *testing.T) {
	h := home()
	if out := render(t, HomeView(h)); strings.Contains(out, "Run with actions") {
		t.Error("actions offered for a tool without any")
	}
	h.Courses[0].Links[0].Launches[0].WithActions = true
	out := render(t, HomeView(h))
	if strings.Count(out, "Run with actions") != 1 || strings.Count(out, `action="/launches/run"`) != 2 || strings.Count(out, `name="actions" value="true"`) != 1 {
		t.Errorf("home with actions:\n%s", out)
	}
}
