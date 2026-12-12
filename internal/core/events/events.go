// Package events records what happened in each exchange between Greenroom and a tool.
//
// The log is in memory only (ADR-005) and keeps the most recent exchanges.
package events

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Step is one thing that happened inside an exchange. The typed fields are
// what the inspector, the reports and the MCP server show; Data holds
// anything else worth keeping.
type Step struct {
	At     time.Time `json:"at"`
	Name   string    `json:"name"`
	OK     bool      `json:"ok"`
	Detail string    `json:"detail,omitempty"`
	// Facts are short labelled values worth reading before the details, such
	// as the messages a tool sent back from deep linking (DL-04).
	Facts []Fact `json:"facts,omitempty"`
	// Checks are the rules Greenroom applied in this step (LCH-02).
	Checks []Check `json:"checks,omitempty"`
	// Request and Response are the HTTP messages of this step, as far as
	// Greenroom saw them.
	Request  *Message `json:"request,omitempty"`
	Response *Message `json:"response,omitempty"`
	// Token is a JWT sent or received in this step.
	Token *Token `json:"token,omitempty"`
	// Browser lists the requests Greenroom's headless browser made (LCH-08).
	Browser []Hop          `json:"browser,omitempty"`
	Data    map[string]any `json:"data,omitempty"`
}

// Fact is a labelled value in a step.
type Fact struct {
	Label string `json:"label"`
	Value string `json:"value"`
	// Problem marks a value that reports an error, such as a tool's errormsg.
	Problem bool `json:"problem,omitempty"`
}

// Check is one rule applied to a message, with what was found.
type Check struct {
	Param string `json:"param"`
	Rule  string `json:"rule"`
	OK    bool   `json:"ok"`
	Got   string `json:"got,omitempty"`
	Want  string `json:"want,omitempty"`
	// Fix says how to make the rule pass. It is set only when the rule failed.
	Fix string `json:"fix,omitempty"`
}

// Message is an HTTP request or response. Params holds the query or form
// parameters; Body is set only for content that is not parameters.
type Message struct {
	Method string              `json:"method,omitempty"`
	URL    string              `json:"url,omitempty"`
	Status int                 `json:"status,omitempty"`
	Header map[string][]string `json:"header,omitempty"`
	Params map[string][]string `json:"params,omitempty"`
	Body   string              `json:"body,omitempty"`
}

// Token is a compact JWT and its decoded parts.
type Token struct {
	Compact string         `json:"compact"`
	Header  map[string]any `json:"header"`
	Claims  map[string]any `json:"claims"`
}

// Hop is one request of a headless launch.
type Hop struct {
	Method string `json:"method"`
	URL    string `json:"url"`
	// Via is how the browser got there: "start", "redirect" or "form".
	Via       string `json:"via"`
	CrossSite bool   `json:"cross_site"`
	// Fields are the names of the form fields sent; values are left out
	// because they include the ID token.
	Fields   []string     `json:"form_fields,omitempty"`
	Sent     []string     `json:"cookies_sent,omitempty"`
	Notes    []CookieNote `json:"cookie_notes,omitempty"`
	Status   int          `json:"status"`
	Location string       `json:"location,omitempty"`
	Millis   float64      `json:"ms"`
}

// CookieNote explains why the headless browser refused or held back a cookie.
type CookieNote struct {
	Cookie  string `json:"cookie"`
	Message string `json:"message"`
}

// Exchange is one launch or service call, from start to finish.
type Exchange struct {
	ID string `json:"id"`
	// Title says who did what, such as "Noor Haddad in BIO 101 (my-tool)".
	Title string `json:"title,omitempty"`
	// Tool is the scenario tool the exchange is with.
	Tool string `json:"tool,omitempty"`
	// Seq orders changes across the log: it is the log's change counter at
	// the exchange's latest step. Clients resume a stream from it.
	Seq     uint64    `json:"seq"`
	Kind    string    `json:"kind"`
	Started time.Time `json:"started"`
	Steps   []Step    `json:"steps"`
}

// StepIDToken names the step of a launch where Greenroom signs the ID token
// and posts it to the tool.
const StepIDToken = "ID token"

// OK reports whether every step so far succeeded.
func (e Exchange) OK() bool {
	for _, s := range e.Steps {
		if !s.OK {
			return false
		}
	}
	return true
}

// Waiting reports whether the exchange is a launch that has not reached its
// ID token, with no step failed: the browser went to the tool's login and
// has not come back with an authentication request. A launch in a tab can
// stop there for good, such as when the tool's login fails, so it is not
// shown as passed.
func (e Exchange) Waiting() bool {
	if !strings.HasPrefix(e.Kind, "Lti") || !e.OK() {
		return false
	}
	for _, s := range e.Steps {
		if s.Name == StepIDToken {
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

// Start opens a new exchange. e.ID, e.Kind and e.Started must be set; any
// steps in e are dropped.
func (l *Log) Start(e Exchange) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seq++
	e.Seq, e.Steps = l.seq, nil
	l.byID[e.ID] = &e
	l.order = append(l.order, e.ID)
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
func (l *Log) List() []Exchange { return l.Latest(-1, nil) }

// Latest returns copies of up to n exchanges that match, newest first; a
// negative n means every match, and a nil match matches every exchange. It
// copies only what it returns, so showing the newest few of a full log costs
// what it costs for an empty one. match runs with the log locked: it must be
// quick, and must not keep or change the exchange.
func (l *Log) Latest(n int, match func(*Exchange) bool) []Exchange {
	l.mu.Lock()
	defer l.mu.Unlock()
	size := len(l.order)
	if n >= 0 && n < size {
		size = n
	}
	out := make([]Exchange, 0, size)
	for i := len(l.order) - 1; i >= 0 && (n < 0 || len(out) < n); i-- {
		if e := l.byID[l.order[i]]; match == nil || match(e) {
			out = append(out, clone(e))
		}
	}
	return out
}

// Scan calls visit with each exchange, newest first, until it returns
// false, without copying any. visit runs with the log locked: it must be
// quick, and must not keep or change the exchange.
func (l *Log) Scan(visit func(*Exchange) bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := len(l.order) - 1; i >= 0; i-- {
		if !visit(l.byID[l.order[i]]) {
			return
		}
	}
}

// clone copies the step slice. Step data maps are written once and never changed.
func clone(e *Exchange) Exchange {
	c := *e
	c.Steps = append([]Step(nil), e.Steps...)
	return c
}
