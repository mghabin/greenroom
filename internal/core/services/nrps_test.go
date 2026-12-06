package services

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/mghabin/greenroom/internal/core/scenario"
)

func TestRoster(t *testing.T) {
	sc := &scenario.Scenario{
		Contexts: []scenario.Context{{ID: "bio", Label: "BIO 101", Title: "Biology"}},
		Users: []scenario.User{
			{ID: "noor", Name: "Noor Haddad", GivenName: "Noor", FamilyName: "Haddad", Email: "noor@example.com"},
			{ID: "rivera", Name: "Dana Rivera", Email: "rivera@example.com", Private: true},
			{ID: "chen", Name: "Lee Chen"},
		},
		Memberships: []scenario.Membership{
			{Context: "bio", User: "noor", Roles: []string{"Learner"}},
			{Context: "bio", User: "rivera", Roles: []string{"Instructor"}},
			{Context: "bio", User: "chen", Roles: []string{"Learner"}},
		},
	}
	r := NewRoster(sc, "http://localhost:7357/nrps/")
	u := r.MembershipsURL("bio")
	if u != "http://localhost:7357/nrps/bio/memberships" {
		t.Fatalf("URL %q", u)
	}
	get := func(q url.Values) Reply {
		return r.Serve(RosterCall{Context: "bio", Query: q, Accept: MediaMembershipContainer, URL: u})
	}

	reply := get(url.Values{})
	c := decode(t, reply.Body).(map[string]any)
	members := c["members"].([]any)
	if reply.Status != http.StatusOK || reply.ContentType != MediaMembershipContainer || c["id"] != u || len(members) != 3 || failedRules(reply) != "" ||
		reply.Detail != "Answered 3 of 3 members. 1 private: their name and email were left out." {
		t.Fatalf("roster: %+v", reply)
	}
	noor, rivera := members[0].(map[string]any), members[1].(map[string]any)
	if noor["name"] != "Noor Haddad" || noor["email"] != "noor@example.com" || noor["given_name"] != "Noor" || noor["status"] != "Active" ||
		noor["roles"].([]any)[0] != "http://purl.imsglobal.org/vocab/lis/v2/membership#Learner" {
		t.Errorf("Noor: %v", noor)
	}
	if rivera["name"] != nil || rivera["email"] != nil || rivera["user_id"] != "rivera" {
		t.Errorf("a private member: %v", rivera)
	}
	if ctx := c["context"].(map[string]any); ctx["id"] != "bio" || ctx["label"] != "BIO 101" {
		t.Errorf("context: %v", ctx)
	}

	for role, want := range map[string]int{"Instructor": 1, "http://purl.imsglobal.org/vocab/lis/v2/membership#Learner": 2} {
		if got := len(decode(t, get(url.Values{"role": {role}}).Body).(map[string]any)["members"].([]any)); got != want {
			t.Errorf("role %s: %d members, want %d", role, got, want)
		}
	}
	if reply := get(url.Values{"role": {"Wizard"}}); reply.Status != http.StatusBadRequest || failedRules(reply) != "role is a context role" {
		t.Errorf("an unknown role: %+v", reply)
	}
	reply = get(url.Values{"limit": {"2"}})
	if next, _ := url.Parse(reply.Next); next == nil || next.Query().Get("page") != "2" || !strings.HasPrefix(reply.Next, u+"?") {
		t.Errorf("paging: %q", reply.Next)
	}
	if reply := r.Serve(RosterCall{Context: "nope", Query: url.Values{}}); reply.Status != http.StatusNotFound || failedRules(reply) != "context is a context Greenroom has" {
		t.Errorf("an unknown context: %+v", reply)
	}

	// A platform may page at a size of its own, whatever limit asks for
	// (SVC-05), and give its URLs a query (SVC-06).
	reply = r.Serve(RosterCall{Context: "bio", Query: url.Values{"limit": {"50"}, "greenroom": {"q1"}}, Accept: MediaMembershipContainer, URL: u,
		PageSize: 1, URLQuery: "greenroom=q1"})
	c = decode(t, reply.Body).(map[string]any)
	if next, _ := url.Parse(reply.Next); len(c["members"].([]any)) != 1 || next == nil || next.Query().Get("limit") != "1" ||
		next.Query().Get("greenroom") != "q1" || c["id"] != u+"?greenroom=q1" {
		t.Errorf("one member a page, with a query: next %q, id %v", reply.Next, c["id"])
	}
	if reply := r.Serve(RosterCall{Context: "bio", Query: url.Values{}, Accept: "application/json"}); failedRules(reply) != "Accept asks for "+MediaMembershipContainer {
		t.Errorf("a plain JSON Accept: %q", failedRules(reply))
	}
}
