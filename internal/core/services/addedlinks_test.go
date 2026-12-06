package services

import (
	"fmt"
	"net/http"
	"testing"
)

func TestAddedLinks(t *testing.T) {
	a := NewAddedLinks()
	custom := map[string]string{"chapter": "7"}
	a.Add(AddedLink{Type: ItemResourceLink, ID: "rl_1", Context: "bio", Tool: "t1", Title: "Cell quiz", Custom: custom})
	a.Add(AddedLink{Type: ItemLink, Context: "bio", Tool: "t1", Title: "Reading", URL: "https://tool.example/reading"})
	a.Add(AddedLink{Type: ItemResourceLink, ID: "rl_2", Context: "chem", Tool: "t1", Title: "Lab"})
	custom["chapter"] = "8" // the store keeps its own copy

	l, ok := a.ResourceLink("bio", "rl_1")
	if !ok || l.Title != "Cell quiz" || l.Custom["chapter"] != "7" {
		t.Errorf("rl_1: %+v %v", l, ok)
	}
	for _, c := range [][2]string{{"chem", "rl_1"}, {"bio", "rl_9"}, {"bio", ""}} {
		if _, ok := a.ResourceLink(c[0], c[1]); ok {
			t.Errorf("found %s in %s", c[1], c[0])
		}
	}
	if in := a.In("bio"); len(in) != 2 || in[0].ID != "rl_1" || in[1].Type != ItemLink || a.In("art") != nil {
		t.Errorf("in bio: %+v", in)
	}

	// Full: the oldest goes first.
	small := &AddedLinks{limit: 2}
	for i := 1; i <= 3; i++ {
		small.Add(AddedLink{Type: ItemResourceLink, ID: fmt.Sprintf("rl_%d", i), Context: "bio"})
	}
	if in := small.In("bio"); len(in) != 2 || in[0].ID != "rl_2" || in[1].ID != "rl_3" {
		t.Errorf("after the limit: %+v", in)
	}

	var none *AddedLinks
	if _, ok := none.ResourceLink("bio", "rl_1"); ok || none.In("bio") != nil {
		t.Error("a nil store holds something")
	}
}

func TestDeclaredLineItems(t *testing.T) {
	added := NewAddedLinks()
	g := gradebook(t)
	g.added = added
	twenty, released := 20.0, true

	// The declared label wins; without one, the link's title is the label.
	u := g.Declare("t1", "bio", "rl_1", "Cell quiz", DeclaredLineItem{ScoreMaximum: &twenty, Label: "Cells", ResourceID: "quiz-7", Tag: "grade", GradesReleased: &released})
	if u != agsBase+"/bio/lineitems/3" || g.LinkLineItem("t1", "bio", "rl_1") != u {
		t.Errorf("declared line item %q", u)
	}
	g.Declare("t1", "bio", "rl_2", "Lab report", DeclaredLineItem{ScoreMaximum: &twenty})
	snap := g.Snapshot("bio")
	if len(snap) != 4 {
		t.Fatalf("snapshot: %+v", snap)
	}
	if li := snap[2]; li.Label != "Cells" || li.ScoreMaximum != 20 || li.ResourceLinkID != "rl_1" || li.ResourceID != "quiz-7" || li.Tag != "grade" || li.GradesReleased == nil || !*li.GradesReleased {
		t.Errorf("declared: %+v", li)
	}
	if li := snap[3]; li.Label != "Lab report" {
		t.Errorf("label from the title: %+v", li)
	}

	// A tool may give a line item to a resource link it added, but not to another tool's.
	added.Add(AddedLink{Type: ItemResourceLink, ID: "rl_1", Context: "bio", Tool: "t1"})
	body := `{"label":"Cells (participation)","scoreMaximum":5,"resourceLinkId":"rl_1"}`
	if r := g.Serve(call("t1", http.MethodPost, "", "", body, nil), start); r.Status != http.StatusCreated {
		t.Errorf("POST for an added link: %d %v", r.Status, failed(r.Checks))
	}
	if r := g.Serve(call("t2", http.MethodPost, "", "", body, nil), start); r.Status != http.StatusNotFound ||
		failedRules(r) != "resourceLinkId is a resource link in this context" {
		t.Errorf("POST for another tool's added link: %d %v", r.Status, failed(r.Checks))
	}
}

func TestTokenServiceClient(t *testing.T) {
	h := newHarness(t)
	if c, ok := h.s.Client("client-1"); !ok || c.Tool != "my-tool" || c.Keys == nil {
		t.Errorf("client-1: %+v %v", c, ok)
	}
	if _, ok := h.s.Client("nobody"); ok {
		t.Error("an unknown client ID was found")
	}
}
