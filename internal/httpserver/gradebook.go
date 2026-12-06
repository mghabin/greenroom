package httpserver

import (
	"math"
	"net/http"
	"net/url"
	"strconv"

	"github.com/mghabin/greenroom/internal/core/services"
	"github.com/mghabin/greenroom/internal/inspector"
)

// Gradebook returns a copy of a context's line items with every score tools
// posted to them (AGS-05), and false when the scenario has no such context.
func (s *Server) Gradebook(context string) ([]services.LineItem, bool) {
	if _, ok := s.sc.Context(context); !ok {
		return nil, false
	}
	return s.grades.Snapshot(context), true
}

// handleGradebookIndex is GET /gradebook: the first context's gradebook.
func (s *Server) handleGradebookIndex(w http.ResponseWriter, r *http.Request) {
	target := "/gradebook/" + url.PathEscape(s.sc.Contexts[0].ID)
	if isFragment(r) {
		r.URL.Path = target
		r.SetPathValue("context", s.sc.Contexts[0].ID)
		s.handleGradebook(w, r)
		return
	}
	http.Redirect(w, r, target, http.StatusFound)
}

// handleGradebook is GET /gradebook/{context}: each member's grades in each
// of the course's line items, and every score behind them (AGS-05).
func (s *Server) handleGradebook(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("context")
	c, ok := s.sc.Context(id)
	if !ok {
		s.page(w, r, http.StatusNotFound, inspector.SectionGradebook, "Not found",
			inspector.NotFound("The scenario has no context "+id+"."))
		return
	}
	v := inspector.Gradebook{Course: inspector.Course{ID: c.ID, Label: c.Label, Title: c.Title}}
	for _, x := range s.sc.Contexts {
		v.Courses = append(v.Courses, inspector.Choice{Name: x.Title, Href: "/gradebook/" + url.PathEscape(x.ID), Selected: x.ID == c.ID})
	}
	items := s.grades.Snapshot(c.ID)
	for _, li := range items {
		v.Columns = append(v.Columns, inspector.GradeColumn{
			Label: li.Label, Tool: li.Tool, URL: li.URL, Maximum: points(li.ScoreMaximum), Link: li.ResourceLinkID,
		})
	}
	for _, m := range s.sc.MembersOf(c.ID) {
		u, _ := s.sc.User(m.User)
		row := inspector.GradeRow{Name: u.Name, UserID: u.ID}
		for i := range items {
			row.Cells = append(row.Cells, gradeCell(&items[i], u.ID))
		}
		v.Rows = append(v.Rows, row)
	}
	s.page(w, r, http.StatusOK, inspector.SectionGradebook, "Gradebook: "+c.Title, inspector.GradebookView(v))
}

// gradeCell is a member's result in a line item, with its history.
func gradeCell(li *services.LineItem, user string) inspector.GradeCell {
	var cell inspector.GradeCell
	history := li.Scores[user]
	for _, sc := range history {
		e := inspector.GradeEvent{At: sc.Timestamp, Score: "no score", Progress: sc.ActivityProgress + " · " + sc.GradingProgress, Comment: sc.Comment}
		if v, ok := li.Scaled(sc); ok {
			e.Score = points(v) + " / " + points(li.ScoreMaximum)
		}
		cell.History = append(cell.History, e)
	}
	if n := len(history); n > 0 {
		if v, ok := li.Scaled(history[n-1]); ok {
			cell.Score = points(v) + " / " + points(li.ScoreMaximum)
		}
		cell.Progress = cell.History[n-1].Progress
	}
	return cell
}

// points writes a score with at most two decimals.
func points(v float64) string {
	return strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64)
}
