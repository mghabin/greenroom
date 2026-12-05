package launch

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"
)

// laxAllowingUnsafe is how long a cookie set without a SameSite attribute is
// still sent on a cross-site top-level POST. Chrome treats such cookies as Lax
// but makes this exception for two minutes after they are set.
const laxAllowingUnsafe = 2 * time.Minute

// Jar is a cookie store with the rules current browsers apply (RFC 6265bis):
// host-only and domain cookies, paths, Secure, expiry, the __Secure- and
// __Host- prefixes and SameSite, where a cookie with no SameSite attribute is
// treated as Lax. Go's net/http/cookiejar has no SameSite rules, which hides
// exactly the cookie problems LTI tools hit in production.
//
// Each decision is explained in a Note, so a launch that fails because a
// cookie was dropped says which cookie and why.
type Jar struct {
	now func() time.Time

	mu      sync.Mutex
	cookies map[cookieKey]*storedCookie
	seq     uint64
}

type cookieKey struct{ domain, path, name string }

type storedCookie struct {
	http.Cookie
	hostOnly bool
	expires  time.Time // zero for a session cookie
	created  time.Time
	seq      uint64 // creation order, for a stable sort
}

// Note explains a cookie decision.
type Note struct {
	Cookie  string `json:"cookie"`
	Message string `json:"message"`
}

func (n Note) String() string { return n.Cookie + ": " + n.Message }

// NewJar returns an empty jar. now may be nil.
func NewJar(now func() time.Time) *Jar {
	if now == nil {
		now = time.Now
	}
	return &Jar{now: now, cookies: make(map[cookieKey]*storedCookie)}
}

// Store saves the cookies a response sets for the request URL u. It returns a
// note for every cookie it refused, as a browser would refuse it.
func (j *Jar) Store(u *url.URL, resp *http.Response) []Note {
	var notes []Note
	now := j.now()
	host := canonicalHost(u.Hostname())
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, c := range resp.Cookies() {
		reject := func(format string, args ...any) {
			notes = append(notes, Note{Cookie: c.Name, Message: "refused: " + fmt.Sprintf(format, args...)})
		}
		sc := &storedCookie{Cookie: *c, created: now}

		// Domain.
		domain := strings.ToLower(strings.TrimPrefix(c.Domain, "."))
		switch {
		case domain == "" || domain == host:
			sc.hostOnly = domain == ""
			sc.Domain = host
		case net.ParseIP(host) != nil:
			reject("Domain=%s is set on a request to the IP address %s", c.Domain, host)
			continue
		case !strings.HasSuffix(host, "."+domain):
			reject("Domain=%s does not match the host %s", c.Domain, host)
			continue
		default:
			if ps, _ := publicsuffix.PublicSuffix(domain); ps == domain {
				reject("Domain=%s is a public suffix", c.Domain)
				continue
			}
			sc.Domain = domain
		}

		// Path.
		if c.Path == "" || !strings.HasPrefix(c.Path, "/") {
			sc.Path = defaultPath(u)
		}

		// Secure, prefixes and SameSite=None.
		if c.Secure && !trustworthy(u) {
			reject("it is Secure but was set over plain http by %s", host)
			continue
		}
		if strings.HasPrefix(c.Name, "__Secure-") && !c.Secure {
			reject("a __Secure- cookie must be Secure")
			continue
		}
		if strings.HasPrefix(c.Name, "__Host-") && (!c.Secure || !sc.hostOnly || sc.Path != "/") {
			reject("a __Host- cookie must be Secure, have no Domain and have Path=/")
			continue
		}
		if c.SameSite == http.SameSiteNoneMode && !c.Secure {
			reject("SameSite=None requires Secure; browsers drop it. Add Secure (served over https, or on localhost)")
			continue
		}

		// Expiry.
		key := cookieKey{sc.Domain, sc.Path, c.Name}
		switch {
		case c.MaxAge < 0:
			delete(j.cookies, key)
			continue
		case c.MaxAge > 0:
			sc.expires = now.Add(time.Duration(c.MaxAge) * time.Second)
		case !c.Expires.IsZero():
			if !c.Expires.After(now) {
				delete(j.cookies, key)
				continue
			}
			sc.expires = c.Expires
		}
		if old, ok := j.cookies[key]; ok {
			sc.created, sc.seq = old.created, old.seq // replacing keeps the creation time
		} else {
			j.seq++
			sc.seq = j.seq
		}
		j.cookies[key] = sc
	}
	return notes
}

// Request describes an outgoing request for the SameSite rules.
type Request struct {
	URL    *url.URL
	Method string
	// CrossSite is true when the request is cross-site: its initiator, or any
	// earlier URL in its redirect chain, is on another site than URL.
	CrossSite bool
	// TopLevel is true for a navigation of the whole window, as in every LTI
	// launch, false for a request from inside a page (fetch, iframe, image).
	TopLevel bool
}

// For returns the cookies to send with a request, most specific path first,
// and a note for every cookie it held back that would otherwise match.
func (j *Jar) For(r Request) ([]*http.Cookie, []Note) {
	now := j.now()
	host := canonicalHost(r.URL.Hostname())
	path := r.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	safe := r.Method == "" || r.Method == http.MethodGet || r.Method == http.MethodHead ||
		r.Method == http.MethodOptions || r.Method == http.MethodTrace

	j.mu.Lock()
	defer j.mu.Unlock()
	var picked []*storedCookie
	var notes []Note
	for key, c := range j.cookies {
		if !c.expires.IsZero() && !c.expires.After(now) {
			delete(j.cookies, key)
			continue
		}
		if (c.hostOnly && host != c.Domain) || (!c.hostOnly && !domainMatch(host, c.Domain)) || !pathMatch(path, c.Path) {
			continue
		}
		if c.Secure && !trustworthy(r.URL) {
			notes = append(notes, Note{c.Name, "not sent: it is Secure and this request is plain http"})
			continue
		}
		if r.CrossSite {
			if why := sameSiteBlocks(c, safe, r.TopLevel, now); why != "" {
				notes = append(notes, Note{c.Name, "not sent: " + why})
				continue
			}
		}
		picked = append(picked, c)
	}
	slices.SortFunc(picked, func(a, b *storedCookie) int {
		if d := len(b.Path) - len(a.Path); d != 0 {
			return d
		}
		return int(a.seq) - int(b.seq)
	})
	slices.SortFunc(notes, func(a, b Note) int { return strings.Compare(a.Cookie, b.Cookie) })
	out := make([]*http.Cookie, len(picked))
	for i, c := range picked {
		out[i] = &http.Cookie{Name: c.Name, Value: c.Value}
	}
	return out, notes
}

// sameSiteBlocks says why a cookie is held back from a cross-site request, or "" if it is sent.
func sameSiteBlocks(c *storedCookie, safe, topLevel bool, now time.Time) string {
	switch c.SameSite {
	case http.SameSiteNoneMode:
		return ""
	case http.SameSiteStrictMode:
		return "SameSite=Strict and this request is cross-site"
	case http.SameSiteLaxMode:
		if topLevel && safe {
			return ""
		}
		return "SameSite=Lax and this is a cross-site " + kind(safe, topLevel) +
			". To receive it in an LTI launch, set SameSite=None; Secure"
	default:
		if topLevel && safe {
			return ""
		}
		if topLevel && now.Sub(c.created) < laxAllowingUnsafe {
			return "" // Chrome's two-minute "Lax allowing unsafe" exception
		}
		return "it has no SameSite attribute, so browsers treat it as Lax, and this is a cross-site " +
			kind(safe, topLevel) + ". To receive it in an LTI launch, set SameSite=None; Secure"
	}
}

func kind(safe, topLevel bool) string {
	switch {
	case !topLevel:
		return "request from inside a page"
	case safe:
		return "navigation"
	default:
		return "form post"
	}
}

func canonicalHost(h string) string { return strings.ToLower(strings.TrimSuffix(h, ".")) }

func domainMatch(host, domain string) bool {
	return host == domain || net.ParseIP(host) == nil && strings.HasSuffix(host, "."+domain)
}

// pathMatch is RFC 6265 section 5.1.4.
func pathMatch(reqPath, cookiePath string) bool {
	if reqPath == cookiePath {
		return true
	}
	if !strings.HasPrefix(reqPath, cookiePath) {
		return false
	}
	return strings.HasSuffix(cookiePath, "/") || reqPath[len(cookiePath)] == '/'
}

// defaultPath is RFC 6265 section 5.1.4: the request path up to its last slash.
func defaultPath(u *url.URL) string {
	p := u.EscapedPath()
	if p == "" || p[0] != '/' {
		return "/"
	}
	i := strings.LastIndex(p, "/")
	if i == 0 {
		return "/"
	}
	return p[:i]
}
