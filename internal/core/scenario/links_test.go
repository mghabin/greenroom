package scenario

import (
	"strings"
	"testing"
)

func TestGradedLinks(t *testing.T) {
	graded := strings.Replace(minimal, "  - { id: c1, title: Course }\n",
		"  - id: c1\n    title: Course\n    links:\n      - { id: quiz, title: Quiz 1, score_maximum: 10 }\n      - { id: reading, title: Reading }\n", 1)
	s, err := Parse("s.yaml", []byte(graded))
	if err != nil {
		t.Fatal(err)
	}
	if l := s.Contexts[0].Links; len(l) != 2 || l[0].ScoreMaximum != 10 || l[1].ScoreMaximum != 0 {
		t.Errorf("links: %+v", l)
	}
	p := problems(t, strings.Replace(graded, "score_maximum: 10", "score_maximum: -1", 1))
	if len(p) != 1 || p[0].Path != "contexts[0].links[0].score_maximum" || p[0].Line == 0 {
		t.Errorf("a negative maximum: %+v", p)
	}
}
