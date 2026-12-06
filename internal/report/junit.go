package report

import (
	"encoding/xml"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/mghabin/greenroom/internal/core/checks"
)

type junitSuites struct {
	XMLName  xml.Name     `xml:"testsuites"`
	Name     string       `xml:"name,attr"`
	Tests    int          `xml:"tests,attr"`
	Failures int          `xml:"failures,attr"`
	Errors   int          `xml:"errors,attr"`
	Skipped  int          `xml:"skipped,attr"`
	Time     string       `xml:"time,attr"`
	Suites   []junitSuite `xml:"testsuite"`
}

type junitSuite struct {
	Name      string      `xml:"name,attr"`
	Tests     int         `xml:"tests,attr"`
	Failures  int         `xml:"failures,attr"`
	Errors    int         `xml:"errors,attr"`
	Skipped   int         `xml:"skipped,attr"`
	Time      string      `xml:"time,attr"`
	Timestamp string      `xml:"timestamp,attr"`
	Cases     []junitCase `xml:"testcase"`

	elapsed time.Duration
}

type junitCase struct {
	Name      string        `xml:"name,attr"`
	Classname string        `xml:"classname,attr"`
	Time      string        `xml:"time,attr"`
	Failure   *junitProblem `xml:"failure,omitempty"`
	Error     *junitProblem `xml:"error,omitempty"`
	Skipped   *junitSkipped `xml:"skipped,omitempty"`
	SystemOut string        `xml:"system-out,omitempty"`
}

type junitProblem struct {
	Message string `xml:"message,attr"`
	Type    string `xml:"type,attr"`
	Text    string `xml:",chardata"`
}

type junitSkipped struct {
	Message string `xml:"message,attr,omitempty"`
}

// WriteJUnit writes the run as JUnit XML, with one test suite for each
// check suite (CLI-06). Checks that fail the run are failures, checks that
// could not run are errors, and skipped checks are skipped. A warning passes,
// with the warning in system-out, so the file agrees with the exit code.
func WriteJUnit(w io.Writer, run Run, rep *checks.Report) error {
	root := junitSuites{Name: "greenroom " + run.Tool, Time: seconds(rep.Duration)}
	index := map[checks.Suite]int{}
	stamp := rep.Started.UTC().Format("2006-01-02T15:04:05")
	for _, r := range rep.Results {
		suite := checks.Suite("other")
		if r.Check != nil {
			suite = r.Check.Suite
		}
		i, ok := index[suite]
		if !ok {
			i = len(root.Suites)
			index[suite] = i
			root.Suites = append(root.Suites, junitSuite{Name: string(suite), Timestamp: stamp})
		}
		s := &root.Suites[i]
		c := junitCase{Name: r.ID + " " + title(r), Classname: "greenroom." + string(suite), Time: seconds(r.Duration)}
		k := kindOf(r, rep.Strict)
		text := plainDetails(single(k, r))
		switch k {
		case kindFailed, kindInconclusive:
			c.Failure = &junitProblem{Message: r.Reason, Type: string(r.Status), Text: text}
			if r.Status == checks.Passed { // it passes, but its baseline entry ran out
				c.Failure.Message, c.Failure.Type = BaselineNote(r), "baseline"
			}
			s.Failures++
		case kindError:
			c.Error = &junitProblem{Message: r.Reason, Type: "environment", Text: text}
			s.Errors++
		case kindSkipped:
			c.Skipped = &junitSkipped{Message: r.Reason}
			s.Skipped++
		case kindWarning:
			c.SystemOut = "Warning: " + r.Reason + "\n" + text
		case kindExpected:
			c.Skipped = &junitSkipped{Message: BaselineNote(r)}
			s.Skipped++
		case kindPassed:
			c.SystemOut = BaselineNote(r) // empty unless a baseline entry is no longer needed
		}
		s.Tests++
		s.elapsed += r.Duration
		s.Cases = append(s.Cases, c)
	}
	for i := range root.Suites {
		s := &root.Suites[i]
		s.Time = seconds(s.elapsed)
		root.Tests += s.Tests
		root.Failures += s.Failures
		root.Errors += s.Errors
		root.Skipped += s.Skipped
	}
	if _, err := io.WriteString(w, xml.Header); err != nil {
		return err
	}
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	if err := enc.Encode(root); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\n")
	return err
}

// single is the finding for one result, whether or not it made launches.
func single(k kind, r checks.Result) finding {
	f := finding{kind: k, result: r}
	if len(r.Attempts) == 0 {
		f.ids = []string{r.ID}
	}
	return f
}

// plainDetails is a finding's details as "label: text" lines.
func plainDetails(f finding) string {
	var lines []string
	for _, d := range f.details() {
		lines = append(lines, d.label+": "+d.text)
	}
	return strings.Join(lines, "\n")
}

// seconds formats a duration as JUnit wants it: seconds, to the millisecond.
func seconds(d time.Duration) string { return fmt.Sprintf("%.3f", d.Seconds()) }
