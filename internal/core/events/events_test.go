package events

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestLogKeepsNewestAndCopies(t *testing.T) {
	l := NewLog(2)
	now := time.Unix(0, 0)
	for i := 0; i < 3; i++ {
		id := fmt.Sprint("ex", i)
		l.Start(id, "launch", now)
		l.Add(id, Step{Name: "s", OK: true})
	}
	list := l.List()
	if len(list) != 2 || list[0].ID != "ex2" || list[1].ID != "ex1" {
		t.Fatalf("unexpected list: %+v", list)
	}
	if _, ok := l.Get("ex0"); ok {
		t.Fatal("the oldest exchange should have been dropped")
	}
	if l.Add("ex0", Step{}) {
		t.Fatal("Add to a dropped exchange should report false")
	}
	list[0].Steps[0].Name = "changed"
	if e, _ := l.Get("ex2"); e.Steps[0].Name != "s" {
		t.Fatal("List returned shared step storage")
	}
}

func TestExchangeOK(t *testing.T) {
	e := Exchange{Steps: []Step{{OK: true}, {OK: false}}}
	if e.OK() {
		t.Fatal("an exchange with a failed step is not OK")
	}
}

func TestLogConcurrent(t *testing.T) {
	l := NewLog(10)
	l.Start("x", "launch", time.Now())
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l.Add("x", Step{OK: true})
			_ = l.List()
		}()
	}
	wg.Wait()
	if e, _ := l.Get("x"); len(e.Steps) != 50 {
		t.Fatalf("got %d steps, want 50", len(e.Steps))
	}
}
