package inspector

import (
	"strings"
	"testing"
)

func TestGradebookView(t *testing.T) {
	page := render(t, GradebookView(Gradebook{
		Courses: []Choice{{Name: "Biology", Href: "/gradebook/bio", Selected: true}, {Name: "History", Href: "/gradebook/hist"}},
		Course:  Course{ID: "bio", Title: "Biology"},
		Columns: []GradeColumn{{Label: "Quiz 1", Tool: "my-tool", Maximum: "10", URL: "http://localhost:7357/ags/bio/lineitems/1", Link: "quiz"}},
		Rows: []GradeRow{
			{Name: "Noor Haddad", UserID: "noor", Cells: []GradeCell{{
				Score: "8 / 10", Progress: "Completed · FullyGraded",
				History: []GradeEvent{
					{At: "2026-12-01T09:00:00.000Z", Score: "no score", Progress: "Started · NotReady"},
					{At: "2026-12-01T09:05:00.000Z", Score: "8 / 10", Progress: "Completed · FullyGraded", Comment: "Well done"},
				},
			}}},
			{Name: "Sam Okafor", UserID: "okafor", Cells: []GradeCell{{}}},
		},
	}))
	for _, want := range []string{
		"Gradebook: Biology", `aria-current="page"`, "Quiz 1", "my-tool · out of 10",
		"<strong>8 / 10</strong>", "Started · NotReady", "<q>Well done</q>", "Sam Okafor", ">none<",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the gradebook lacks %q", want)
		}
	}
	if empty := render(t, GradebookView(Gradebook{Course: Course{Title: "History"}})); !strings.Contains(empty, "No line items in this course yet") {
		t.Errorf("an empty gradebook: %s", empty)
	}
	if cleared := render(t, gradeCell(GradeCell{Progress: "Initialized · NotReady", History: []GradeEvent{{Score: "no score"}}})); !strings.Contains(cleared, "no score") {
		t.Errorf("a cleared grade: %s", cleared)
	}
}
