package httpserver

import (
	"net/url"

	"github.com/mghabin/greenroom/internal/core/checks"
	"github.com/mghabin/greenroom/internal/inspector"
)

// palette is where the command palette can go besides the sections, which
// it takes from the navigation, and the exchanges, which it takes from the
// timeline as it is at the time: each course's roster and gradebook, each
// tool's sections when the scenario has several tools, and each check
// (UI-05).
func (s *Server) palette() []inspector.PaletteItem {
	var out []inspector.PaletteItem
	for _, c := range s.sc.Contexts {
		id := url.PathEscape(c.ID)
		out = append(out,
			inspector.PaletteItem{Label: "Roster: " + c.Title, Group: "Course", Href: "/roster/" + id},
			inspector.PaletteItem{Label: "Gradebook: " + c.Title, Group: "Course", Href: "/gradebook/" + id},
		)
	}
	if len(s.sc.Tools) > 1 {
		for _, t := range s.sc.Tools {
			q := url.QueryEscape(t.Name)
			out = append(out,
				inspector.PaletteItem{Label: "Launches for " + t.Name, Group: "Tool", Href: "/?tool=" + q},
				inspector.PaletteItem{Label: "Services for " + t.Name, Group: "Tool", Href: "/services?tool=" + q},
				inspector.PaletteItem{Label: "Tests for " + t.Name, Group: "Tool", Href: "/tests?tool=" + q},
			)
		}
	}
	for _, c := range checks.All() {
		out = append(out, inspector.PaletteItem{Label: c.ID + " " + c.Title, Group: "Check", Href: "/tests/" + url.PathEscape(c.ID)})
	}
	return out
}
