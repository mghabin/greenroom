package httpserver

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/mghabin/greenroom/internal/core/checks"
	"github.com/mghabin/greenroom/internal/inspector"
	"github.com/mghabin/greenroom/internal/report"
)

// reportCSP lets a downloaded report render with its inline style, and
// nothing else, if a browser shows it instead of saving it.
const reportCSP = "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// WriteHTMLReport writes a run of the checks as one self-contained HTML
// page for a bug report (UI-07): the run's summary, the tool's
// registration, every result, and for each check that did not pass, why it
// matters, how to fix it and every step of its launches, from the event
// log. greenroom test --html and the Tests section's download both use it.
func (s *Server) WriteHTMLReport(w io.Writer, rep *checks.Report) error {
	v := inspector.RunReport{
		Version: s.cfg.Version, Scenario: s.cfg.ScenarioSource, Tool: rep.Tool,
		Started: rep.Started, OK: rep.OK(), Summary: report.Count(rep).Line(rep.Duration),
	}
	if t, ok := s.sc.Tool(rep.Tool); ok {
		v.ToolURL = t.LoginURL
	}
	for _, reg := range s.Registrations() {
		if reg.Tool != rep.Tool {
			continue
		}
		v.Registration = []inspector.Fact{
			{Label: "Issuer", Value: reg.Issuer},
			{Label: "Client ID", Value: reg.ClientID},
			{Label: "Deployment IDs", Value: strings.Join(reg.DeploymentIDs, ", ")},
			{Label: "Auth URL", Value: reg.AuthURL},
			{Label: "Key set URL", Value: reg.JWKSURL},
			{Label: "Token URL", Value: reg.TokenURL},
		}
	}
	for _, r := range rep.Results {
		res := inspector.ReportResult{Check: inspector.TestCheck{ID: r.ID, Title: r.ID}}
		if c := r.Check; c != nil {
			res.Check.Title, res.Check.Severity, res.Why, res.Fix = c.Title, string(c.Severity), c.Why, c.Fix
		}
		withResult(&res.Check, r, rep.Strict)
		res.Details = (r.Status != checks.Passed && r.Status != checks.Skipped) || r.Lapsed()
		if res.Details {
			for _, id := range res.Check.Exchanges {
				if ex, ok := s.log.Get(id); ok {
					res.Exchanges = append(res.Exchanges, ex)
				}
			}
		}
		v.Results = append(v.Results, res)
	}
	return inspector.Report(v).Render(context.Background(), w)
}

// handleTestsReport is GET /tests/report?tool=name: the tool's last
// finished run as an HTML file to download (UI-07).
func (s *Server) handleTestsReport(w http.ResponseWriter, r *http.Request) {
	tool := s.inspectorTool(r.URL.Query().Get("tool"))
	if tool == nil {
		s.noSuchTool(w, r, inspector.SectionTests)
		return
	}
	s.tests.mu.Lock()
	var rep *checks.Report
	if run := s.tests.run; run != nil && run.tool == tool.Name {
		rep = run.report
	}
	s.tests.mu.Unlock()
	if rep == nil {
		s.page(w, r, http.StatusNotFound, inspector.SectionTests, "No report",
			inspector.NotFound("There is no finished run against "+tool.Name+" to report. Run the checks, then download the report."))
		return
	}
	// The time is UTC, as in the report, and the Z says so.
	name := fmt.Sprintf("greenroom-%s-%s.html", fileSafe.ReplaceAllString(tool.Name, "-"), rep.Started.UTC().Format("20060102-150405Z"))
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	h.Set("Content-Security-Policy", reportCSP)
	if err := s.WriteHTMLReport(w, rep); err != nil {
		s.cfg.Logger.Error("write the HTML report", "err", err)
	}
}

// fileSafe matches what does not belong in a file name on every system.
var fileSafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
