package mdtext

import "testing"

func TestProse(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"a <b> *c* `<d>`", "a \\<b> \\*c\\* `<d>`"},
		{"else http://localhost:<port>, or https:// with TLS.", "else `http://localhost:<port>`, or `https://` with TLS."},
		{"such as http://127.0.0.1:7357/launch.", "such as `http://127.0.0.1:7357/launch`."},
		{"(https://tool.example/login)", "(`https://tool.example/login`)"},
		{"an address at https://lms.e2e.test or http://[::1]:7357", "an address at `https://lms.e2e.test` or `http://[::1]:7357`"},
		{"see https://www.imsglobal.org/spec/lti/v1p3/ for *more*", "see https://www.imsglobal.org/spec/lti/v1p3/ for \\*more\\*"},
		{"[the spec](https://localhost/x)", "[the spec](https://localhost/x)"},
		{"`http://localhost:<port>` stays", "`http://localhost:<port>` stays"},
		{"no URL here", "no URL here"},
	} {
		if got := Prose(c.in); got != c.want {
			t.Errorf("Prose(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

func TestCell(t *testing.T) {
	if got := Cell("a|b\nc `x|y`"); got != "a\\|b c `x\\|y`" {
		t.Errorf("Cell = %q", got)
	}
}
