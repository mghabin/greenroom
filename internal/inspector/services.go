package inspector

import (
	"net/url"
	"strconv"
	"strings"
	"time"
)

// servicesActivityURL is where the Services section refetches its tokens and calls.
func servicesActivityURL(tool string) string {
	return "/fragments/services?tool=" + url.QueryEscape(tool)
}

// servicesSuiteURL is the services suite in the Tests section.
func servicesSuiteURL(tool string) string { return testsURL(tool) + "#suite-services" }

// scopeNames shortens scope URIs to their last segment, as in "score, lineitem".
func scopeNames(uris []string) string {
	names := make([]string, 0, len(uris))
	for _, u := range uris {
		names = append(names, u[strings.LastIndex(u, "/")+1:])
	}
	return strings.Join(names, ", ")
}

// lifetime says how long an access token works, in words and as the token
// response's expires_in, as in "1 hour (expires_in 3600)".
func lifetime(d time.Duration) string {
	seconds := "expires_in " + strconv.FormatInt(int64(d/time.Second), 10)
	for _, unit := range []struct {
		size time.Duration
		name string
	}{{time.Hour, "hour"}, {time.Minute, "minute"}} {
		if d < unit.size || d%unit.size != 0 {
			continue
		}
		n := int64(d / unit.size)
		name := unit.name
		if n != 1 {
			name += "s"
		}
		return strconv.FormatInt(n, 10) + " " + name + " (" + seconds + ")"
	}
	return seconds
}
