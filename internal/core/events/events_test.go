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
		l.Start(Exchange{ID: id, Kind: "launch", Started: now})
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
	l.Start(Exchange{ID: "x", Kind: "launch", Started: time.Now()})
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

func TestSubscribeAndSince(t *testing.T) {
	l := NewLog(10)
	sig, cancel := l.Subscribe()
	defer cancel()
	l.Start(Exchange{ID: "a", Kind: "launch", Started: time.Unix(0, 0)})
	l.Start(Exchange{ID: "b", Kind: "launch", Started: time.Unix(0, 0)})
	l.Add("a", Step{Name: "s1", OK: true})
	select {
	case <-sig:
	case <-time.After(time.Second):
		t.Fatal("no signal")
	}
	select {
	case <-sig:
		t.Fatal("signals must coalesce into one")
	default:
	}
	got := l.Since(1)
	if len(got) != 2 || got[0].ID != "b" || got[1].ID != "a" || got[1].Seq != 3 || l.Seq() != 3 {
		t.Fatalf("Since(1): %+v", got)
	}
	if len(l.Since(3)) != 0 {
		t.Fatal("Since(latest) must be empty")
	}
	l.Close()
	if _, ok := <-sig; ok {
		t.Fatal("Close must close subscriptions")
	}
	cancel() // safe after Close
	late, _ := l.Subscribe()
	if _, ok := <-late; ok {
		t.Fatal("subscribing to a closed log must return a closed channel")
	}
}
