// Package events records what happened in each exchange between Greenroom and a tool.
//
// The log is in memory only (ADR-005) and keeps the most recent exchanges.
package events

import (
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
	ID      string    `json:"id"`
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
	mu    sync.Mutex
	limit int
	order []string
	byID  map[string]*Exchange
}

// NewLog returns a log that keeps at most limit exchanges.
func NewLog(limit int) *Log {
	if limit < 1 {
		limit = 1
	}
	return &Log{limit: limit, byID: make(map[string]*Exchange)}
}

// Start opens a new exchange.
func (l *Log) Start(id, kind string, at time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.byID[id] = &Exchange{ID: id, Kind: kind, Started: at}
	l.order = append(l.order, id)
	for len(l.order) > l.limit {
		delete(l.byID, l.order[0])
		l.order = l.order[1:]
	}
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
	return true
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
