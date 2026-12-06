package httpserver_test

import (
	"net/http"
	"testing"

	"github.com/mghabin/greenroom/internal/core/services"
)

// LatestExchanges pages the log newest first, failures only if asked, and
// counts all of it.
func TestLatestExchanges(t *testing.T) {
	srv, platform := startAGS(t)
	accessToken(t, platform, "t1", services.ScopeScore)             // a token request that passes
	do(t, http.MethodGet, platform+"/ags/c1/lineitems", "", "", "") // a call refused for want of a token

	list, total, failed := srv.LatestExchanges(5, false)
	if len(list) != 2 || total != 2 || failed != 1 || list[0].OK() || !list[1].OK() {
		t.Fatalf("every exchange: %d listed, %d in all, %d failed: %+v", len(list), total, failed, list)
	}
	if only, _, _ := srv.LatestExchanges(5, true); len(only) != 1 || only[0].OK() || only[0].ID != list[0].ID {
		t.Errorf("failures only: %+v", only)
	}
	if one, total, _ := srv.LatestExchanges(1, false); len(one) != 1 || one[0].ID != list[0].ID || total != 2 {
		t.Errorf("the newest one: %+v of %d", one, total)
	}
}
