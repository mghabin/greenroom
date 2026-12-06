package launch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const autoForm = `<!doctype html><form method="post" action="%s">
<input type="hidden" name="id_token" value="tok&amp;en">
<input type="hidden" name="state" value="s1">
<input type="submit" name="go" value="Continue">
<input type="checkbox" name="unchecked" value="x">
<input type="checkbox" name="checked" checked>
<select name="pick"><option value="a">A</option><option value="b" selected>B</option></select>
<textarea name="note">hi</textarea>
</form><script>document.forms[0].submit();</script>`

func TestNavigateFollowsRedirectsAndForms(t *testing.T) {
	var got url.Values
	mux := http.NewServeMux()
	mux.HandleFunc("GET /start", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/page", http.StatusFound)
	})
	mux.HandleFunc("GET /page", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, autoForm, "/post")
	})
	mux.HandleFunc("POST /post", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		got = r.PostForm
		http.Redirect(w, r, "/kept", http.StatusTemporaryRedirect) // 307 keeps POST and its body
	})
	mux.HandleFunc("POST /kept", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("state") != "s1" {
			http.Error(w, "307 lost the body", http.StatusBadRequest)
			return
		}
		http.Redirect(w, r, "/done", http.StatusFound) // 302 after POST becomes GET
	})
	mux.HandleFunc("GET /done", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<form action="/search"><input name="q"></form>`) // not auto-submitting
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	a := NewAgent(Options{})
	tr, err := a.Navigate(context.Background(), http.MethodGet, srv.URL+"/start", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	var path []string
	for _, h := range tr.Hops {
		u, _ := url.Parse(h.URL)
		path = append(path, fmt.Sprintf("%s %s %d %s", h.Method, u.Path, h.Status, h.Via))
	}
	want := []string{
		"GET /start 302 start", "GET /page 200 redirect", "POST /post 307 form",
		"POST /kept 302 redirect", "GET /done 200 redirect",
	}
	if strings.Join(path, "\n") != strings.Join(want, "\n") {
		t.Fatalf("hops:\n%s\nwant:\n%s", strings.Join(path, "\n"), strings.Join(want, "\n"))
	}
	wantForm := url.Values{"id_token": {"tok&en"}, "state": {"s1"}, "checked": {"on"}, "pick": {"b"}, "note": {"hi"}}
	if got.Encode() != wantForm.Encode() {
		t.Fatalf("form fields %v, want %v", got, wantForm)
	}
	if tr.Stopped != "" {
		t.Fatalf("stopped: %s", tr.Stopped)
	}
}

func TestNavigateCrossSiteRules(t *testing.T) {
	// The tool sets a Lax state cookie at login. The platform's auto-submitting
	// form then posts back to the tool from another site, so the cookie stays home.
	var tool, platform *httptest.Server
	tool = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "state", Value: "1", Path: "/", SameSite: http.SameSiteLaxMode})
			http.Redirect(w, r, platform.URL+"/auth", http.StatusFound)
		case "/launch":
			if _, err := r.Cookie("state"); err != nil {
				http.Error(w, "no state cookie", http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, "ok")
		}
	}))
	defer tool.Close()
	// The tool is reached as localhost and the platform as 127.0.0.1: two sites.
	toolURL := strings.Replace(tool.URL, "127.0.0.1", "localhost", 1)
	platform = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, autoForm, toolURL+"/launch")
	}))
	defer platform.Close()

	a := NewAgent(Options{})
	pu, _ := url.Parse(platform.URL)
	tr, err := a.Navigate(context.Background(), http.MethodGet, toolURL+"/login", nil, Site(pu))
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Hops) != 3 {
		t.Fatalf("want 3 hops, got %+v", tr.Hops)
	}
	login, auth, post := tr.Hops[0], tr.Hops[1], tr.Hops[2]
	if !login.CrossSite || !auth.CrossSite {
		t.Fatalf("a navigation from the platform to the tool and back through a redirect is cross-site: %+v %+v", login, auth)
	}
	if !post.CrossSite || post.Status != http.StatusUnauthorized || len(post.Notes) != 1 || post.Notes[0].Cookie != "state" {
		t.Fatalf("launch post: cross-site %v, status %d, notes %v", post.CrossSite, post.Status, post.Notes)
	}
}

func TestNavigateStops(t *testing.T) {
	loop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/again", http.StatusFound)
	}))
	defer loop.Close()
	tr, err := NewAgent(Options{MaxSteps: 5}).Navigate(context.Background(), http.MethodGet, loop.URL, nil, "")
	if err != nil || len(tr.Hops) != 5 || !strings.Contains(tr.Stopped, "after 5 requests") {
		t.Fatalf("loop: err %v, %d hops, stopped %q", err, len(tr.Hops), tr.Stopped)
	}

	away := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://sso.example.com/login", http.StatusFound)
	}))
	defer away.Close()
	allow := func(u *url.URL) error {
		if u.Hostname() == "127.0.0.1" {
			return nil
		}
		return errors.New("not in the scenario")
	}
	tr, err = NewAgent(Options{Allow: allow}).Navigate(context.Background(), http.MethodGet, away.URL, nil, "")
	if err != nil || len(tr.Hops) != 1 || !strings.Contains(tr.Stopped, "sso.example.com") || !strings.Contains(tr.Stopped, "not in the scenario") {
		t.Fatalf("disallowed redirect: err %v, hops %d, stopped %q", err, len(tr.Hops), tr.Stopped)
	}
}

func TestNavigateUnreachable(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := "http://" + ln.Addr().String() + "/"
	ln.Close()
	_, err = NewAgent(Options{}).Navigate(context.Background(), http.MethodGet, closed, nil, "")
	var ue *UnreachableError
	if !errors.As(err, &ue) || ue.Timeout() {
		t.Fatalf("closed port: %v", err)
	}

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer slow.Close()
	start := time.Now()
	_, err = NewAgent(Options{Timeout: 100 * time.Millisecond}).Navigate(context.Background(), http.MethodGet, slow.URL, nil, "")
	if !errors.As(err, &ue) || !ue.Timeout() {
		t.Fatalf("slow tool: %v", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("timeout took %s", d)
	}
}

func TestLinkLocalBlocked(t *testing.T) {
	_, err := NewAgent(Options{Timeout: time.Second}).Navigate(context.Background(), http.MethodGet, "http://169.254.169.254/latest/meta-data/", nil, "")
	if !errors.Is(err, errLinkLocal) {
		t.Fatalf("metadata address: %v, want the link-local block", err)
	}
}

// Fetch sends one request from inside a page, with the session's cookies.
func TestFetch(t *testing.T) {
	var got struct {
		method, contentType, cookie, extra, body string
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /launch", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "s1", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode})
		_, _ = io.WriteString(w, "launched")
	})
	mux.HandleFunc("/api/grade", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c, _ := r.Cookie("session")
		got.method, got.contentType, got.extra, got.body = r.Method, r.Header.Get("Content-Type"), r.Header.Get("X-Course"), string(b)
		if c != nil {
			got.cookie = c.Value
		}
		http.Redirect(w, r, "/elsewhere", http.StatusSeeOther)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	a := NewAgent(Options{})
	if _, err := a.Navigate(context.Background(), http.MethodGet, srv.URL+"/launch", nil, ""); err != nil {
		t.Fatal(err)
	}
	hop, err := a.Fetch(context.Background(), FetchRequest{
		Method: http.MethodPost, URL: srv.URL + "/api/grade", Header: http.Header{"X-Course": {"bio"}},
		Body: []byte(`{"score":9}`), ContentType: "application/json",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != (struct{ method, contentType, cookie, extra, body string }{http.MethodPost, "application/json", "s1", "bio", `{"score":9}`}) {
		t.Errorf("the tool got %+v", got)
	}
	// The redirect is the response: a fetch follows nothing.
	if hop.Via != "fetch" || hop.Status != http.StatusSeeOther || hop.Location != "/elsewhere" || len(hop.Sent) != 1 {
		t.Errorf("hop: %+v", hop)
	}

	deny := NewAgent(Options{Allow: func(*url.URL) error { return errors.New("not the tool") }})
	if _, err := deny.Fetch(context.Background(), FetchRequest{Method: http.MethodGet, URL: srv.URL + "/api/grade"}); err == nil || !strings.Contains(err.Error(), "not the tool") {
		t.Errorf("a fetch the agent may not send: %v", err)
	}
	if _, err := a.Fetch(context.Background(), FetchRequest{Method: http.MethodGet, URL: "file:///etc/passwd"}); err == nil {
		t.Error("a file URL was fetched")
	}
}

// A page that moves on only in JavaScript stops the agent, which says why (LCH-10).
func TestScriptNavigation(t *testing.T) {
	mux := http.NewServeMux()
	page := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, body)
		}
	}
	mux.HandleFunc("/login", page(`<script>localStorage.setItem("k", "v"); window.location.href = "/auth";</script>`))
	mux.HandleFunc("/app", page(`<main>Hello</main><script>if (window.location.hash === "#x") { console.log(1) }</script>`))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	tr, err := NewAgent(Options{}).Navigate(context.Background(), http.MethodGet, srv.URL+"/login", nil, "")
	if err != nil || !strings.HasSuffix(tr.Stopped, "/login: the page continues only in JavaScript (it sets window.location and keeps state in browser storage), "+
		"which Greenroom's headless browser does not run; open the launch in a browser tab from the inspector") {
		t.Errorf("a login page that moves on in JavaScript: %v %q", err, tr.Stopped)
	}
	if tr, err := NewAgent(Options{}).Navigate(context.Background(), http.MethodGet, srv.URL+"/app", nil, ""); err != nil || tr.Stopped != "" {
		t.Errorf("a page that only reads its location: %v %q", err, tr.Stopped)
	}

	html := func(js string) *Hop {
		return &Hop{Status: http.StatusOK, Header: http.Header{"Content-Type": {"text/html"}}, Body: []byte("<script>" + js + "</script>")}
	}
	for _, js := range []string{`location.replace("/x")`, `document.location = "/x"`, `top.location.href="/x"`, `window.location.assign(u)`} {
		if got := scriptNavigation(html(js)); got != "it sets window.location" {
			t.Errorf("%s: %q", js, got)
		}
	}
	if got := scriptNavigation(html(`window.location = u; parent.postMessage({}, "*")`)); got != "it sets window.location and sends messages to other frames" {
		t.Errorf("with postMessage: %q", got)
	}
	for _, js := range []string{`var a = window.location == b`, `x.location = 1`, `document.forms[0].submit()`} {
		if got := scriptNavigation(html(js)); got != "" {
			t.Errorf("%s: %q, want nothing", js, got)
		}
	}
}
