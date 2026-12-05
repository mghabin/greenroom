package launch

import (
	"net"
	"net/url"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// Site returns the schemeful site of a URL: its scheme and registrable domain,
// such as "https://example.com" for https://app.example.com:8443/x. IP
// addresses and single-label hosts such as localhost are their own site.
// Ports never matter, so http://localhost:3000 and http://localhost:7357 are
// the same site, while http and https versions of a host are not.
func Site(u *url.URL) string {
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	scheme := strings.ToLower(u.Scheme)
	if host == "" {
		return scheme + "://"
	}
	if net.ParseIP(host) != nil || !strings.Contains(host, ".") {
		return scheme + "://" + host
	}
	if d, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return scheme + "://" + d
	}
	return scheme + "://" + host // the host is itself a public suffix
}

// trustworthy reports whether a URL is a secure context for cookies: https,
// or a loopback host, which browsers treat as secure even over http.
func trustworthy(u *url.URL) bool {
	if strings.EqualFold(u.Scheme, "https") {
		return true
	}
	return isLoopback(u.Hostname())
}

func isLoopback(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
