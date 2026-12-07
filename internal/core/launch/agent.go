package launch

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// Defaults for Options.
const (
	DefaultTimeout   = 10 * time.Second // per request (REL-03)
	DefaultMaxSteps  = 20
	DefaultBodyLimit = 1 << 20
)

// Options configure an Agent.
type Options struct {
	// Allow decides whether the agent may send a request to a URL (SAFE-03).
	// It returns an error saying why not. Nil allows every URL.
	Allow func(*url.URL) error
	// Timeout bounds each request, including reading the response body.
	Timeout time.Duration
	// MaxSteps bounds the number of requests in one Navigate call.
	MaxSteps int
	// BodyLimit is the most of each response body the agent reads.
	BodyLimit int64
	// AllowLinkLocal lets the agent connect to link-local addresses such as
	// the cloud metadata service at 169.254.169.254. Off by default.
	AllowLinkLocal bool
	// Now is the clock for cookie expiry. Nil means time.Now.
	Now func() time.Time
	// RootCAs are the certificate authorities the agent trusts for HTTPS.
	// Nil means the system's (CMP-04).
	RootCAs *x509.CertPool
	// Transport replaces the agent's own transport, for tests. It bypasses
	// the link-local block, but not Allow.
	Transport http.RoundTripper
}

// Agent is a headless browser for launches (LCH-08). It keeps one cookie jar
// across calls, like one browser profile. It is safe for one goroutine at a time.
type Agent struct {
	opts   Options
	jar    *Jar
	client *http.Client
}

// NewAgent returns an agent with an empty cookie jar.
func NewAgent(o Options) *Agent {
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	if o.MaxSteps <= 0 {
		o.MaxSteps = DefaultMaxSteps
	}
	if o.BodyLimit <= 0 {
		o.BodyLimit = DefaultBodyLimit
	}
	rt := o.Transport
	if rt == nil {
		d := &net.Dialer{Timeout: o.Timeout}
		if !o.AllowLinkLocal {
			d.Control = blockLinkLocal
		}
		rt = &http.Transport{
			Proxy:                 nil, // launches go straight to the tool; the allow list is checked per URL
			DialContext:           d.DialContext,
			TLSClientConfig:       &tls.Config{RootCAs: o.RootCAs, MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout:   o.Timeout,
			ResponseHeaderTimeout: o.Timeout,
			MaxIdleConnsPerHost:   4,
			IdleConnTimeout:       30 * time.Second,
		}
	}
	return &Agent{
		opts: o,
		jar:  NewJar(o.Now),
		client: &http.Client{
			Transport: rt,
			// The agent follows redirects itself, to apply cookie rules and record each hop.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Jar returns the agent's cookie jar.
func (a *Agent) Jar() *Jar { return a.jar }

// Hop is one request the agent sent and the response it got.
type Hop struct {
	Method string `json:"method"`
	URL    string `json:"url"`
	// Via is how the agent got here: "start", "redirect" or "form" in a
	// navigation, or "fetch" for a request from inside a page.
	Via       string        `json:"via"`
	CrossSite bool          `json:"cross_site"`
	Form      url.Values    `json:"form,omitempty"`
	Sent      []string      `json:"cookies_sent,omitempty"`
	Notes     []Note        `json:"cookie_notes,omitempty"`
	Status    int           `json:"status"`
	Header    http.Header   `json:"header"`
	Location  string        `json:"location,omitempty"`
	Body      []byte        `json:"-"`
	Truncated bool          `json:"body_truncated,omitempty"`
	Duration  time.Duration `json:"duration_ns"`
}

// Trace is the record of one navigation, ending at a page that is not a
// redirect or an auto-submitting form, or wherever the agent had to stop.
type Trace struct {
	Hops []Hop `json:"hops"`
	// Stopped says why the agent stopped early, if it did: a URL it may not
	// visit, or too many steps. The last hop is then the last response it got.
	Stopped string `json:"stopped,omitempty"`
}

// Last returns the final hop, or nil.
func (t *Trace) Last() *Hop {
	if len(t.Hops) == 0 {
		return nil
	}
	return &t.Hops[len(t.Hops)-1]
}

// UnreachableError means a request got no HTTP response: the connection was
// refused or reset, DNS failed, or it timed out. It is an environment problem,
// never a verdict on the tool (REL-03).
type UnreachableError struct {
	Method, URL string
	Err         error
}

func (e *UnreachableError) Error() string {
	return fmt.Sprintf("could not reach %s %s: %v", e.Method, e.URL, e.Err)
}

func (e *UnreachableError) Unwrap() error { return e.Err }

// Timeout reports whether the request timed out.
func (e *UnreachableError) Timeout() bool {
	var ne net.Error
	return errors.Is(e.Err, context.DeadlineExceeded) || errors.As(e.Err, &ne) && ne.Timeout()
}

// errLinkLocal is returned when a connection to a link-local address is refused.
var errLinkLocal = errors.New("connecting to link-local and cloud metadata addresses is blocked")

// Navigate starts a top-level navigation, as if the user clicked a link or
// submitted a form on a page of the initiator site, and follows it to the end.
// method is GET or POST; form is the POST body. An error means a request got
// no response; the trace holds the hops before it.
func (a *Agent) Navigate(ctx context.Context, method, rawURL string, form url.Values, initiator string) (*Trace, error) {
	tr := &Trace{}
	u, err := url.Parse(rawURL)
	if err != nil {
		return tr, fmt.Errorf("parse %q: %w", rawURL, err)
	}
	via := "start"
	// A request is cross-site when its initiator, or any URL before it in the
	// redirect chain, is on another site. A navigation with no initiator (the
	// user typed the URL) is same-site throughout.
	crossSite := initiator != "" && Site(u) != initiator
	for step := 0; ; step++ {
		if step == a.opts.MaxSteps {
			tr.Stopped = fmt.Sprintf("stopped after %d requests; the redirects or forms may loop", a.opts.MaxSteps)
			return tr, nil
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			tr.Stopped = fmt.Sprintf("stopped before %s: only http and https URLs are followed", u.Redacted())
			return tr, nil
		}
		if a.opts.Allow != nil {
			if err := a.opts.Allow(u); err != nil {
				tr.Stopped = fmt.Sprintf("stopped before %s %s: %v", method, u.Redacted(), err)
				return tr, nil
			}
		}
		hop, err := a.do(ctx, method, u, form, via, crossSite)
		if err != nil {
			return tr, err
		}
		tr.Hops = append(tr.Hops, *hop)

		// Redirect: follow it within the same navigation.
		if isRedirect(hop.Status) && hop.Location != "" {
			next, err := u.Parse(hop.Location)
			if err != nil {
				tr.Stopped = fmt.Sprintf("stopped: the Location header %q is not a URL", hop.Location)
				return tr, nil
			}
			if hop.Status == http.StatusSeeOther || (hop.Status <= http.StatusFound && method == http.MethodPost) {
				method, form = http.MethodGet, nil
			}
			crossSite = crossSite || (initiator != "" && Site(next) != initiator)
			u, via = next, "redirect"
			continue
		}

		// Auto-submitting form: a new navigation initiated by this page.
		if f, ok := autoSubmitForm(hop); ok {
			next, err := u.Parse(f.action)
			if err != nil {
				tr.Stopped = fmt.Sprintf("stopped: the form action %q is not a URL", f.action)
				return tr, nil
			}
			initiator = Site(u)
			crossSite = Site(next) != initiator
			method, form, u, via = f.method, f.values, next, "form"
			if method == http.MethodGet {
				u.RawQuery, form = form.Encode(), nil // a GET form replaces the query string
			}
			continue
		}

		// A page that moves on only in JavaScript: the agent runs no script (LCH-10).
		if how := scriptNavigation(hop); how != "" {
			tr.Stopped = fmt.Sprintf("stopped at %s: the page continues only in JavaScript (%s), which Greenroom's headless browser does not run; "+
				"open the launch in a browser tab from the inspector", u.Redacted(), how)
		}
		return tr, nil
	}
}

func (a *Agent) do(ctx context.Context, method string, u *url.URL, form url.Values, via string, crossSite bool) (*Hop, error) {
	ctx, cancel := context.WithTimeout(ctx, a.opts.Timeout)
	defer cancel()
	var body io.Reader
	if method == http.MethodPost {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	hop := &Hop{Method: method, URL: u.String(), Via: via, CrossSite: crossSite, Form: form}
	return a.send(req, u, hop, Request{URL: u, Method: method, CrossSite: crossSite, TopLevel: true})
}

// FetchRequest is a request a page sends from inside it, such as a tool's
// own script calling its API: one request, not a navigation.
type FetchRequest struct {
	Method string
	URL    string
	// Header holds extra request headers.
	Header http.Header
	// Body, with its ContentType, is sent when it is not nil.
	Body        []byte
	ContentType string
}

// Fetch sends one same-site request from a page of the request's own site,
// with the browser's cookies, and returns the response as a hop with Via
// "fetch". It follows no redirect and submits no form. A URL the agent may
// not visit is an error, and an error that is an *UnreachableError means
// the request got no response.
func (a *Agent) Fetch(ctx context.Context, f FetchRequest) (*Hop, error) {
	u, err := url.Parse(f.URL)
	if err != nil {
		return nil, fmt.Errorf("parse %q: %w", f.URL, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("only http and https URLs can be fetched, not %s", u.Redacted())
	}
	if a.opts.Allow != nil {
		if err := a.opts.Allow(u); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, a.opts.Timeout)
	defer cancel()
	var body io.Reader
	if f.Body != nil {
		body = bytes.NewReader(f.Body)
	}
	req, err := http.NewRequestWithContext(ctx, f.Method, u.String(), body)
	if err != nil {
		return nil, err
	}
	for k, vs := range f.Header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	if f.Body != nil && f.ContentType != "" {
		req.Header.Set("Content-Type", f.ContentType)
	}
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "*/*")
	}
	hop := &Hop{Method: f.Method, URL: u.String(), Via: "fetch"}
	return a.send(req, u, hop, Request{URL: u, Method: f.Method})
}

// send sends a request with the cookies the jar has for it, and records the
// response in hop, storing the cookies it sets.
func (a *Agent) send(req *http.Request, u *url.URL, hop *Hop, r Request) (*Hop, error) {
	req.Header.Set("User-Agent", "Greenroom (headless LTI launch; https://github.com/mghabin/greenroom)")
	cookies, notes := a.jar.For(r)
	hop.Notes = append(hop.Notes, notes...)
	for _, c := range cookies {
		req.AddCookie(c)
		hop.Sent = append(hop.Sent, c.Name)
	}

	start := time.Now()
	resp, err := a.client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, &UnreachableError{Method: req.Method, URL: u.Redacted(), Err: err}
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, a.opts.BodyLimit+1))
	if err != nil {
		return nil, &UnreachableError{Method: req.Method, URL: u.Redacted(), Err: fmt.Errorf("reading the response: %w", err)}
	}
	hop.Duration = time.Since(start)
	if int64(len(b)) > a.opts.BodyLimit {
		b, hop.Truncated = b[:a.opts.BodyLimit], true
	}
	hop.Status, hop.Header, hop.Body = resp.StatusCode, resp.Header, b
	hop.Location = resp.Header.Get("Location")
	hop.Notes = append(hop.Notes, a.jar.Store(u, resp)...)
	return hop, nil
}

func isRedirect(status int) bool {
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

// blockLinkLocal refuses connections to link-local and cloud metadata
// addresses after DNS resolution, so a host name cannot be used to reach them (SAFE-03).
func blockLinkLocal(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return nil
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.Equal(net.ParseIP("fd00:ec2::254")) || ip.Equal(net.ParseIP("100.100.100.200")) {
		return fmt.Errorf("%w: %s", errLinkLocal, ip)
	}
	return nil
}
