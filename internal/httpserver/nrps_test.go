package httpserver_test

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"slices"
	"testing"

	"github.com/mghabin/greenroom/internal/core/scenario"
	"github.com/mghabin/greenroom/internal/core/services"
)

func TestRosterService(t *testing.T) {
	der, err := x509.MarshalPKIXPublicKey(&toolKey(t).Private.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	e := startWith(t, "get", func(sc *scenario.Scenario) {
		sc.Tools[0].Scopes = append(sc.Tools[0].Scopes, "nrps.membership.readonly")
		sc.Tools[0].PublicKey = string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
		sc.Users[1].Private = true // Kim Teacher
	})

	// The launch names the roster, and leaves a private user's name and email out.
	e.browse(t, "/launch?context=c2&user=teacher&link=quiz")
	c := claimsOf(t, e.onlyExchange(t))
	ep, ok := c["https://purl.imsglobal.org/spec/lti-nrps/claim/namesroleservice"].(map[string]any)
	if !ok || ep["context_memberships_url"] != e.platform+"/nrps/c2/memberships" || !slices.Equal(strs(ep["service_versions"]), []string{"2.0"}) {
		t.Errorf("roster claim: %v", c)
	}
	if _, named := c["name"]; named || c["email"] != nil || c["sub"] != "teacher" {
		t.Errorf("a private user's launch: %v", c)
	}

	bearer := accessToken(t, e.platform, "client-1", services.ScopeMemberships)
	resp, body := do(t, http.MethodGet, e.platform+"/nrps/c2/memberships", bearer, "", "")
	var roster struct {
		ID      string
		Context struct{ ID, Title string }
		Members []struct {
			Status string
			UserID string `json:"user_id"`
			Name   string
			Roles  []string
		}
	}
	if err := json.Unmarshal([]byte(body), &roster); err != nil || resp.StatusCode != http.StatusOK ||
		resp.Header.Get("Content-Type") != services.MediaMembershipContainer || roster.ID != e.platform+"/nrps/c2/memberships" ||
		roster.Context.Title != "Course Two" || len(roster.Members) != 2 {
		t.Fatalf("roster: %d %v %s", resp.StatusCode, err, body)
	}
	if m := roster.Members[0]; m.UserID != "teacher" || m.Name != "" || m.Status != "Active" ||
		!slices.Contains(m.Roles, "http://purl.imsglobal.org/vocab/lis/v2/membership#Instructor") {
		t.Errorf("the private teacher: %+v", m)
	}
	if m := roster.Members[1]; m.UserID != "other" || m.Name != "Lou Other" {
		t.Errorf("the learner: %+v", m)
	}
	if _, body = do(t, http.MethodGet, e.platform+"/nrps/c2/memberships?role=Learner", bearer, "", ""); json.Unmarshal([]byte(body), &roster) != nil || len(roster.Members) != 1 {
		t.Errorf("Learners only: %s", body)
	}
	if ex := e.srv.Exchanges()[0]; ex.Kind != "NRPS" || ex.Title != "GET the roster of c2 (t1)" || !ex.OK() {
		t.Errorf("exchange: %+v", ex)
	}

	scoreOnly := accessToken(t, e.platform, "client-1", services.ScopeScore)
	if resp, _ = do(t, http.MethodGet, e.platform+"/nrps/c2/memberships", scoreOnly, "", ""); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a token without the roster scope: %d", resp.StatusCode)
	}
}
