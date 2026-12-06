package httpserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/keys"
	"github.com/mghabin/greenroom/internal/inspector"
)

const (
	// idTokenLifetime is how long an ID token is valid after it is issued.
	idTokenLifetime = 5 * time.Minute
	// DefaultKeyKeep is how long a rotation keeps publishing the key it
	// replaced, unless told otherwise: as long as the ID tokens that key
	// signed stay valid (KEY-02).
	DefaultKeyKeep = idTokenLifetime
	// MaxKeyKeep bounds how long a replaced key stays published.
	MaxKeyKeep = 24 * time.Hour
	// kindKeyRotation is the kind of a key rotation's exchange.
	kindKeyRotation = "KeyRotation"
)

// KeyRotation is what a rotation of the signing key did (KEY-02).
type KeyRotation struct {
	// Kid is the key that signs from now on.
	Kid string `json:"kid"`
	// Replaced is the key it replaced.
	Replaced string `json:"replaced_kid"`
	// PublishedUntil is when the replaced key leaves the key set; it equals
	// the rotation's time when the key was retired at once.
	PublishedUntil time.Time `json:"published_until"`
	// Exchange is the rotation's entry in the event log.
	Exchange string `json:"exchange"`
}

// key returns the key that signs now, waiting while the first is made.
func (s *Server) key() (*keys.Key, error) { return s.ring.Current() }

// keySet is the key set as published now: the key that signs, then each key
// a rotation replaced whose time is not up. Retirement follows the wall
// clock, even when --clock freezes the time that messages carry.
func (s *Server) keySet() (keys.Set, error) {
	ks, err := s.ring.Published(time.Now())
	if err != nil {
		return keys.Set{}, err
	}
	set := keys.Set{Keys: make([]keys.JWK, 0, len(ks))}
	for _, k := range ks {
		set.Keys = append(set.Keys, k.Public())
	}
	return set, nil
}

// ParseKeyKeep reads how long a rotation keeps the replaced key, such as
// "5m" or "0s"; empty means DefaultKeyKeep.
func ParseKeyKeep(v string) (time.Duration, error) {
	if v == "" {
		return DefaultKeyKeep, nil
	}
	keep, err := time.ParseDuration(v)
	if err != nil || keep < 0 || keep > MaxKeyKeep {
		return 0, fmt.Errorf("keep %q is not a duration from 0s to %s, such as 0s to retire the old key at once or 5m", v, MaxKeyKeep)
	}
	return keep, nil
}

// RotateKey makes a new signing key and signs with it from now on. The key
// set keeps publishing the replaced key for keep, so tokens it signed still
// verify, then drops it. The event log records the rotation, and the
// retirement when it comes (KEY-02).
func (s *Server) RotateKey(keep time.Duration) (KeyRotation, error) {
	if keep < 0 || keep > MaxKeyKeep {
		return KeyRotation{}, fmt.Errorf("keep %s is not from 0s to %s", keep, MaxKeyKeep)
	}
	next, err := keys.Generate()
	if err != nil {
		return KeyRotation{}, err
	}
	wall := time.Now()
	old, err := s.ring.Rotate(next, wall, keep)
	if err != nil {
		return KeyRotation{}, err
	}
	rot := KeyRotation{Kid: next.ID, Replaced: old.ID, PublishedUntil: wall.Add(keep), Exchange: s.cfg.IDs.New("ex")}

	now := s.cfg.Now()
	s.log.Start(events.Exchange{ID: rot.Exchange, Kind: kindKeyRotation, Title: "Signing key rotated", Started: now})
	until := "retired at once"
	if keep > 0 {
		until = fmt.Sprintf("%s, %s from now", rot.PublishedUntil.UTC().Format("15:04:05 MST"), keep)
	}
	s.log.Add(rot.Exchange, events.Step{
		At: now, Name: "Rotated", OK: true,
		Detail: "Greenroom signs with the new key from now on. A tool that cached the key set must fetch it again when it sees the new kid.",
		Facts: []events.Fact{
			{Label: "Signs with", Value: rot.Kid},
			{Label: "Replaced", Value: rot.Replaced},
			{Label: "Replaced key published until", Value: until},
		},
	})
	retired := events.Step{Name: "Retired", OK: true, Detail: "The replaced key left the key set: tokens it signed no longer verify."}
	if keep == 0 {
		retired.At = now
		s.log.Add(rot.Exchange, retired)
		return rot, nil
	}
	time.AfterFunc(keep, func() {
		if s.ctx.Err() == nil {
			retired.At = s.cfg.Now()
			s.log.Add(rot.Exchange, retired)
		}
	})
	return rot, nil
}

// keysView is the Keys section as it stands now.
func (s *Server) keysView() (inspector.Keys, error) {
	key, err := s.key()
	if err != nil {
		return inspector.Keys{}, err
	}
	set, err := s.keySet()
	if err != nil {
		return inspector.Keys{}, err
	}
	v := inspector.Keys{
		Kid: key.ID, Alg: "RS256", JWKSURL: s.cfg.Issuer + "/.well-known/jwks.json", JWK: prettyJSON(set),
		DefaultKeep: DefaultKeyKeep.String(),
	}
	for _, k := range s.ring.Retiring(time.Now()) {
		v.Retiring = append(v.Retiring, inspector.RetiringKey{Kid: k.Key.ID, Until: k.Until})
	}
	return v, nil
}

// handleKeys is GET /keys.
func (s *Server) handleKeys(w http.ResponseWriter, r *http.Request) {
	v, err := s.keysView()
	if err != nil {
		http.Error(w, "Greenroom could not make its signing key: "+err.Error(), http.StatusInternalServerError)
		return
	}
	s.page(w, r, http.StatusOK, inspector.SectionKeys, "Keys", inspector.KeysView(v))
}

// handleRotateFromInspector is POST /keys/rotate: the Keys section's rotate
// button. htmx gets the section again; a plain form post is redirected to it.
func (s *Server) handleRotateFromInspector(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) {
		s.page(w, r, status, inspector.SectionKeys, "Keys not rotated", inspector.NotFound(msg))
	}
	if err := r.ParseForm(); err != nil {
		fail(http.StatusBadRequest, "Greenroom could not read the form: "+err.Error()+".")
		return
	}
	keep, err := ParseKeyKeep(r.PostForm.Get("keep"))
	if err != nil {
		fail(http.StatusBadRequest, "Greenroom did not rotate its key: "+err.Error()+".")
		return
	}
	if _, err := s.RotateKey(keep); err != nil {
		fail(http.StatusInternalServerError, "Greenroom could not rotate its key: "+err.Error()+".")
		return
	}
	if r.Header.Get("HX-Request") != "true" {
		http.Redirect(w, r, "/keys", http.StatusSeeOther)
		return
	}
	w.Header().Set("HX-Push-Url", "/keys")
	s.handleKeys(w, r)
}

// handleRotateAPI is POST /api/keys/rotate, with an optional JSON body such
// as {"keep": "0s"}. Like POST /api/launches it takes only JSON, which other
// web pages cannot send without a CORS preflight that Greenroom does not
// answer.
func (s *Server) handleRotateAPI(w http.ResponseWriter, r *http.Request) {
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{
			"error": "Send a JSON body with Content-Type: application/json, such as {\"keep\": \"5m\"}, or {} for the default.",
		})
		return
	}
	var req struct {
		Keep string `json:"keep"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1024))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "The body is not a rotation request: " + err.Error() + ". Field: keep (optional)."})
		return
	}
	keep, err := ParseKeyKeep(req.Keep)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	rot, err := s.RotateKey(keep)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Greenroom could not rotate its key: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, rot)
}
