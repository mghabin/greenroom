package services

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mghabin/greenroom/internal/core/jws"
)

const (
	dlIssuer = "http://localhost:7357"
	dlReturn = dlIssuer + "/deep-linking/dl_1"
)

func dlExpect(t *testing.T) DeepLinkingExpect {
	t.Helper()
	a, _ := rsaKeys(t)
	return DeepLinkingExpect{
		ClientID: "client-1", Issuer: dlIssuer, Deployment: "dep-1", Tool: "my-tool", Now: start,
		Settings: NewDeepLinkingSettings(dlReturn, "Add to Biology", "opaque-42"),
		Keys:     StaticKey(&a.PublicKey),
	}
}

// dlResponse is a valid deep linking response, with items, after edit.
func dlResponse(t *testing.T, edit func(map[string]any)) string {
	t.Helper()
	const dl = "https://purl.imsglobal.org/spec/lti-dl/claim/"
	const lti = "https://purl.imsglobal.org/spec/lti/claim/"
	claims := map[string]any{
		"iss": "client-1", "aud": dlIssuer, "iat": start.Unix(), "exp": start.Add(5 * time.Minute).Unix(), "nonce": "n-1",
		lti + "deployment_id": "dep-1", lti + "message_type": "LtiDeepLinkingResponse", lti + "version": "1.3.0",
		dl + "data": "opaque-42", dl + "msg": "Added 2 items", dl + "log": "picked by Dana",
		dl + "content_items": []any{
			map[string]any{"type": "ltiResourceLink", "title": "Cell quiz", "url": "https://tool.example/quiz/7",
				"lineItem": map[string]any{"scoreMaximum": 20, "label": "Cell quiz", "resourceId": "quiz-7", "tag": "grade"}},
			map[string]any{"type": "link", "title": "Reading", "url": "https://tool.example/reading"},
		},
	}
	if edit != nil {
		edit(claims)
	}
	a, _ := rsaKeys(t)
	token, err := jws.SignRS256("k1", claims, a)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestDeepLinkingResponse(t *testing.T) {
	r := ValidateDeepLinkingResponse(context.Background(), dlResponse(t, nil), dlExpect(t))
	if !r.OK() || len(r.Items) != 2 || r.Msg != "Added 2 items" || r.Log != "picked by Dana" || r.Token == nil {
		t.Fatalf("a valid response: %+v, failed %v", r, failed(r.Checks))
	}
	quiz := r.Items[0]
	if quiz.Type != ItemResourceLink || quiz.Title != "Cell quiz" || quiz.LineItem == nil || *quiz.LineItem.ScoreMaximum != 20 || quiz.LineItem.Tag != "grade" {
		t.Errorf("the resource link: %+v", quiz)
	}
	if s := NewDeepLinkingSettings(dlReturn, "t", "d"); !s.AcceptMultiple || !s.AutoCreate || len(s.AcceptTypes) != 2 {
		t.Errorf("settings: %+v", s)
	}

	// No items: the user chose nothing, and that is fine.
	r = ValidateDeepLinkingResponse(context.Background(), dlResponse(t, func(c map[string]any) {
		delete(c, "https://purl.imsglobal.org/spec/lti-dl/claim/content_items")
		c["https://purl.imsglobal.org/spec/lti-dl/claim/errormsg"] = "Nothing chosen"
	}), dlExpect(t))
	if !r.OK() || len(r.Items) != 0 || r.ErrorMsg != "Nothing chosen" {
		t.Errorf("no items: %+v", r)
	}
}

func TestDeepLinkingResponseRefused(t *testing.T) {
	const dl = "https://purl.imsglobal.org/spec/lti-dl/claim/"
	const lti = "https://purl.imsglobal.org/spec/lti/claim/"
	edit := func(name string, v any) func(map[string]any) {
		return func(c map[string]any) {
			if v == nil {
				delete(c, name)
			} else {
				c[name] = v
			}
		}
	}
	cases := []struct {
		name   string
		edit   func(map[string]any)
		failed string
	}{
		{"iss", edit("iss", "someone"), "iss is the tool's client ID"},
		{"aud", edit("aud", "http://elsewhere.test"), "aud names the platform"},
		{"expired", edit("exp", start.Add(-2*time.Minute).Unix()), "exp is in the future"},
		{"iat ahead", edit("iat", start.Add(2*time.Minute).Unix()), "iat is not in the future"},
		{"no nonce", edit("nonce", nil), "nonce is present"},
		{"deployment", edit(lti+"deployment_id", "dep-9"), "deployment_id is the request's"},
		{"message type", edit(lti+"message_type", "LtiResourceLinkRequest"), "message_type is LtiDeepLinkingResponse"},
		{"version", edit(lti+"version", "1.1"), "version is 1.3.0"},
		{"data changed", edit(dl+"data", "opaque-43"), "data is the request's data, unchanged"},
		{"data dropped", edit(dl+"data", nil), "data is the request's data, unchanged"},
		{"unknown type", edit(dl+"content_items", []any{map[string]any{"type": "file", "url": "https://tool.example/f"}}), "content_items[0].type is a type the platform accepts"},
		{"link without URL", edit(dl+"content_items", []any{map[string]any{"type": "link", "title": "x"}}), "content_items[0].url is an absolute URL"},
		{"bad line item", edit(dl+"content_items", []any{map[string]any{"type": "ltiResourceLink", "lineItem": map[string]any{"scoreMaximum": 0}}}),
			"content_items[0].lineItem.scoreMaximum is a number above 0"},
		{"items not a list", edit(dl+"content_items", "quiz"), "content_items is a list of content items"},
	}
	for _, c := range cases {
		r := ValidateDeepLinkingResponse(context.Background(), dlResponse(t, c.edit), dlExpect(t))
		if r.OK() || strings.Join(failed(r.Checks), "; ") != c.failed || r.Items != nil {
			t.Errorf("%s: failed %q, want %q", c.name, failed(r.Checks), c.failed)
		}
	}

	// One item only when accept_multiple is false.
	ex := dlExpect(t)
	ex.Settings.AcceptMultiple = false
	if r := ValidateDeepLinkingResponse(context.Background(), dlResponse(t, nil), ex); strings.Join(failed(r.Checks), "; ") != "content_items has one item, as accept_multiple is false" {
		t.Errorf("two items, one accepted: %v", failed(r.Checks))
	}
	// Signed by another key, or with no key in the scenario.
	_, b := rsaKeys(t)
	ex = dlExpect(t)
	ex.Keys = StaticKey(&b.PublicKey)
	if r := ValidateDeepLinkingResponse(context.Background(), dlResponse(t, nil), ex); strings.Join(failed(r.Checks), "; ") != "signature is signed by the tool's key" {
		t.Errorf("another key: %v", failed(r.Checks))
	}
	ex.Keys = nil
	if r := ValidateDeepLinkingResponse(context.Background(), dlResponse(t, nil), ex); strings.Join(failed(r.Checks), "; ") != "signature is signed by the tool's key" {
		t.Errorf("no key: %v", failed(r.Checks))
	}
	for name, token := range map[string]string{"missing": "", "not a JWT": "nope"} {
		if r := ValidateDeepLinkingResponse(context.Background(), token, dlExpect(t)); r.OK() || len(r.Checks) != 1 || r.Checks[0].Rule != "is a JWT signed with RS256" {
			t.Errorf("%s: %+v", name, r.Checks)
		}
	}
	if (&DeepLinkingResult{}).OK() {
		t.Error("a result with no rules is OK")
	}
}
