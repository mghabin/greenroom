package inspector

import (
	"net/url"
	"strconv"
)

// testsURL is the Tests section for a tool; empty means the scenario's only one.
func testsURL(tool string) string {
	if tool == "" {
		return "/tests"
	}
	return "/tests?tool=" + url.QueryEscape(tool)
}

// testsFragmentURL is where the Tests section refreshes itself while a run is in progress.
func testsFragmentURL(tool string) string {
	return "/fragments/tests?tool=" + url.QueryEscape(tool)
}

// checkURL is one check's page.
func checkURL(id, tool string) string {
	u := "/tests/" + url.PathEscape(id)
	if tool != "" {
		u += "?tool=" + url.QueryEscape(tool)
	}
	return u
}

// rowClass marks a check whose latest result fails a run.
func rowClass(c TestCheck) string {
	if !c.Warning && (c.Status == "failed" || c.Status == "inconclusive" || c.Status == "error") {
		return "fail"
	}
	return ""
}

func itoa(n int) string { return strconv.Itoa(n) }
