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

// checkFragmentURL is one check's page as a fragment, which the page polls
// while a run is in progress.
func checkFragmentURL(id, tool string) string {
	return "/fragments/tests/" + url.PathEscape(id) + "?tool=" + url.QueryEscape(tool)
}

// reportURL is the HTML report of the tool's last run (UI-07).
func reportURL(tool string) string {
	return "/tests/report?tool=" + url.QueryEscape(tool)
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
	if c.Blocks {
		return "fail"
	}
	return ""
}

func itoa(n int) string { return strconv.Itoa(n) }
