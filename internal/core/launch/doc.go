// Package launch runs LTI launches without a browser (LCH-08) and decides
// whether the tool accepted them (LCH-07).
//
// The Agent plays the browser. It follows redirects, submits auto-submitting
// forms and keeps cookies the way current browsers do, SameSite rules
// included, so a tool that only works because a test browser is lenient
// fails here the way it would fail for real users. It only talks to URLs the
// caller allows (SAFE-03) and every request has a timeout (REL-03).
package launch
