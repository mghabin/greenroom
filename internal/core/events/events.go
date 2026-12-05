// Package events records what happened in each exchange between Greenroom and a tool.
//
// The log is in memory only (ADR-005) and keeps the most recent exchanges.
package events

import (
	"cmp"
	"slices"
	"sync"
	"time"
)

// Step is one thing that happened inside an exchange.
type Step struct {
	At     time.Time      `json:"at"`
	Name   string         `json:"name"`
	OK     bool           `json:"ok"`
	Detail string         `json:"detail,omitempty"`
	Data   map[string]any `json:"data,omitempty"`
}

// Exchange is one launch or service call, from start to finish.
type Exchange struct {
	ID string `json:"id"`
	// Seq orders changes across the log: it is the log's change counter at
	// the exchange's latest step. Clients resume a stream from it.
	Seq     uint64    `json:"seq"`
	Kind    string    `json:"kind"`
	Started time.Time `json:"started"`
	Steps   []Step    `json:"steps"`
}

// OK reports whether every step so far succeeded.
func (e Exchange) OK() bool {
	for _, s := range e.Steps {
		if !s.OK {
			return false
		}
	}
	return true
}

// Log is a bounded, concurrency-safe exchange log.
type Log struct {
	mu     sync.Mutex
	limit  int
	order  []string
	byID   map[string]*Exchange
	seq    uint64
	subs   map[chan struct{}]bool
	closed bool
}

// NewLog returns a log that keeps at most limit exchanges.
func NewLog(limit int) *Log {
	if limit < 1 {
		limit = 1
	}
	return &Log{limit: limit, byID: make(map[string]*Exchange), subs: make(map[chan struct{}]bool)}
}

// Start opens a new exchange.
func (l *Log) Start(id, kind string, at time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seq++
	l.byID[id] = &Exchange{ID: id, Seq: l.seq, Kind: kind, Started: at}
	l.order = append(l.order, id)
	for len(l.order) > l.limit {
		delete(l.byID, l.order[0])
		l.order = l.order[1:]
	}
	l.notify()
}

// Add appends a step. It reports false if the exchange is unknown or was dropped.
func (l *Log) Add(id string, s Step) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.byID[id]
	if !ok {
		return false
	}
	e.Steps = append(e.Steps, s)
	l.seq++
	e.Seq = l.seq
	l.notify()
	return true
}

// Since returns copies of the exchanges changed after seq, oldest change first.
func (l *Log) Since(seq uint64) []Exchange {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Exchange
	for _, id := range l.order {
		if e := l.byID[id]; e.Seq > seq {
			out = append(out, clone(e))
		}
	}
	slices.SortFunc(out, func(a, b Exchange) int { return cmp.Compare(a.Seq, b.Seq) })
	return out
}

// Seq returns the log's change counter.
func (l *Log) Seq() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.seq
}

// Subscribe returns a channel that receives a signal after changes to the
// log. Signals coalesce: read Since to see what changed. The channel is
// closed when the log closes. Call cancel when done.
func (l *Log) Subscribe() (signals <-chan struct{}, cancel func()) {
	ch := make(chan struct{}, 1)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		close(ch)
		return ch, func() {}
	}
	l.subs[ch] = true
	return ch, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.subs[ch] {
			delete(l.subs, ch)
			close(ch)
		}
	}
}

// Close ends every subscription, so streams can finish at shutdown (REL-04).
func (l *Log) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	for ch := range l.subs {
		delete(l.subs, ch)
		close(ch)
	}
}

// notify signals subscribers without blocking. Callers hold l.mu.
func (l *Log) notify() {
	for ch := range l.subs {
		select {
		case ch <- struct{}{}:
		default: // a signal is already pending
		}
	}
}

// Get returns a copy of one exchange.
func (l *Log) Get(id string) (Exchange, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.byID[id]
	if !ok {
		return Exchange{}, false
	}
	return clone(e), true
}

// List returns copies of all exchanges, newest first.
func (l *Log) List() []Exchange {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Exchange, 0, len(l.order))
	for i := len(l.order) - 1; i >= 0; i-- {
		out = append(out, clone(l.byID[l.order[i]]))
	}
	return out
}

// clone copies the step slice. Step data maps are written once and never changed.
func clone(e *Exchange) Exchange {
	c := *e
	c.Steps = append([]Step(nil), e.Steps...)
	return c
}
