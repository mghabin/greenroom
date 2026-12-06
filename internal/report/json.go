package report

import (
	"encoding/json"
	"io"
	"time"

	"github.com/mghabin/greenroom/internal/core/checks"
	"github.com/mghabin/greenroom/internal/core/launch"
)

// The JSON report's format and its version. The version changes only when a
// field is removed or changes meaning; new fields may appear at any time.
const (
	JSONFormat  = "greenroom.report"
	JSONVersion = 1
)

type jsonReport struct {
	Format     string       `json:"format"`
	Version    int          `json:"version"`
	Greenroom  string       `json:"greenroom"`
	Scenario   string       `json:"scenario"`
	Tool       jsonTool     `json:"tool"`
	Strict     bool         `json:"strict"`
	Started    time.Time    `json:"started"`
	DurationMS float64      `json:"duration_ms"`
	OK         bool         `json:"ok"`
	Counts     Tally        `json:"counts"`
	Results    []jsonResult `json:"results"`
}

type jsonTool struct {
	Name     string `json:"name"`
	LoginURL string `json:"login_url,omitempty"`
}

type jsonResult struct {
	ID       string          `json:"id"`
	Title    string          `json:"title"`
	Suite    checks.Suite    `json:"suite,omitempty"`
	Severity checks.Severity `json:"severity,omitempty"`
	Status   checks.Status   `json:"status"`
	// Blocking is true when the result fails the run.
	Blocking bool `json:"blocking"`
	// Control is true when the run added the check as the positive control.
	Control    bool           `json:"control,omitempty"`
	Expect     launch.Verdict `json:"expect,omitempty"`
	Got        launch.Verdict `json:"got,omitempty"`
	Reason     string         `json:"reason"`
	Why        string         `json:"why,omitempty"`
	Fix        string         `json:"fix,omitempty"`
	Basis      []checks.Basis `json:"basis,omitempty"`
	Explain    string         `json:"explain"`
	DurationMS float64        `json:"duration_ms"`
	Attempts   []jsonAttempt  `json:"attempts"`
	// Baseline is the baseline's entry for the check, if it has one (CHK-06).
	Baseline *checks.Baselined `json:"baseline,omitempty"`
}

type jsonAttempt struct {
	As     checks.Role `json:"as"`
	Change string      `json:"change,omitempty"`
	// Exchange is the launch's ID in the event log.
	Exchange    string           `json:"exchange,omitempty"`
	ReachedTool bool             `json:"reached_tool"`
	Verdict     launch.Verdict   `json:"verdict,omitempty"`
	Reason      string           `json:"reason,omitempty"`
	Warning     string           `json:"warning,omitempty"`
	Evidence    *launch.Evidence `json:"evidence,omitempty"`
	Error       string           `json:"error,omitempty"`
}

// WriteJSON writes the run as one JSON document (CLI-06).
func WriteJSON(w io.Writer, run Run, rep *checks.Report) error {
	doc := jsonReport{
		Format:     JSONFormat,
		Version:    JSONVersion,
		Greenroom:  run.Version,
		Scenario:   run.Scenario,
		Tool:       jsonTool{Name: run.Tool, LoginURL: run.ToolURL},
		Strict:     rep.Strict,
		Started:    rep.Started,
		DurationMS: millis(rep.Duration),
		OK:         rep.OK(),
		Counts:     Count(rep),
		Results:    make([]jsonResult, 0, len(rep.Results)),
	}
	for _, r := range rep.Results {
		doc.Results = append(doc.Results, jsonResultOf(r, rep.Strict))
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(doc)
}

func jsonResultOf(r checks.Result, strict bool) jsonResult {
	out := jsonResult{
		ID:         r.ID,
		Title:      title(r),
		Status:     r.Status,
		Blocking:   r.Blocks(strict),
		Control:    r.Control,
		Got:        r.Got,
		Reason:     r.Reason,
		Explain:    explainCommand(r.ID),
		DurationMS: millis(r.Duration),
		Attempts:   make([]jsonAttempt, 0, len(r.Attempts)),
		Baseline:   r.Baseline,
	}
	if c := r.Check; c != nil {
		out.Suite, out.Severity, out.Expect = c.Suite, c.Severity, c.Expect
		out.Why, out.Fix, out.Basis = c.Why, c.Fix, c.Basis
	}
	for _, a := range r.Attempts {
		ja := jsonAttempt{
			As: a.As, Change: a.Change, Exchange: a.Exchange, ReachedTool: a.ReachedTool,
			Verdict: a.Verdict, Reason: a.Reason, Warning: a.Warning, Error: a.Error,
		}
		if a.Evidence.Status != 0 || a.Evidence.URL != "" {
			e := a.Evidence
			ja.Evidence = &e
		}
		out.Attempts = append(out.Attempts, ja)
	}
	return out
}
