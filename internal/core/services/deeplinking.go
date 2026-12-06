package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	jose "github.com/go-jose/go-jose/v4"

	"github.com/mghabin/greenroom/internal/core/events"
	"github.com/mghabin/greenroom/internal/core/jws"
)

// LTI message types, and the deep linking claims and content item types
// (LTI Deep Linking 2.0).
const (
	MessageResourceLinkRequest = "LtiResourceLinkRequest"
	MessageDeepLinkingRequest  = "LtiDeepLinkingRequest"
	MessageDeepLinkingResponse = "LtiDeepLinkingResponse"

	dlClaimPrefix            = "https://purl.imsglobal.org/spec/lti-dl/claim/"
	ClaimDeepLinkingSettings = dlClaimPrefix + "deep_linking_settings"

	ItemResourceLink = "ltiResourceLink"
	ItemLink         = "link"
)

// DeepLinkingSettings is the deep_linking_settings claim of a deep linking
// request (DL-01).
type DeepLinkingSettings struct {
	ReturnURL                         string   `json:"deep_link_return_url"`
	AcceptTypes                       []string `json:"accept_types"`
	AcceptPresentationDocumentTargets []string `json:"accept_presentation_document_targets"`
	AcceptMultiple                    bool     `json:"accept_multiple"`
	AcceptLineItem                    bool     `json:"accept_lineitem"`
	AutoCreate                        bool     `json:"auto_create"`
	Title                             string   `json:"title,omitempty"`
	Data                              string   `json:"data,omitempty"`
}

// NewDeepLinkingSettings returns the settings Greenroom sends: resource links
// and links, several at once, created as soon as they arrive, and the line
// items declared with resource links created with them (accept_lineitem,
// added to Deep Linking 2.0 in 2023).
func NewDeepLinkingSettings(returnURL, title, data string) DeepLinkingSettings {
	return DeepLinkingSettings{
		ReturnURL: returnURL, AcceptTypes: []string{ItemResourceLink, ItemLink},
		AcceptPresentationDocumentTargets: []string{"iframe", "window"},
		AcceptMultiple:                    true, AcceptLineItem: true, AutoCreate: true, Title: title, Data: data,
	}
}

// DeepLinkingExpect is the request a deep linking response must answer.
type DeepLinkingExpect struct {
	ClientID   string
	Issuer     string
	Deployment string
	Settings   DeepLinkingSettings
	// Keys verify the response's signature; nil means the scenario gives no key.
	Keys *ToolKeys
	Tool string
	Now  time.Time
}

// ContentItem is one item a tool sent back (DL-03).
type ContentItem struct {
	Type     string            `json:"type"`
	Title    string            `json:"title,omitempty"`
	Text     string            `json:"text,omitempty"`
	URL      string            `json:"url,omitempty"`
	Custom   map[string]string `json:"custom,omitempty"`
	LineItem *DeclaredLineItem `json:"lineItem,omitempty"`
}

// DeclaredLineItem is the line item a resource link item asks the platform
// to create with it (AGS 2.0, section 4.9).
type DeclaredLineItem struct {
	ScoreMaximum   *float64 `json:"scoreMaximum"`
	Label          string   `json:"label,omitempty"`
	ResourceID     string   `json:"resourceId,omitempty"`
	Tag            string   `json:"tag,omitempty"`
	GradesReleased *bool    `json:"gradesReleased,omitempty"`
}

// DeepLinkingResult is what a deep linking response led to.
type DeepLinkingResult struct {
	Checks []events.Check
	// Token is the response JWT, decoded, if it could be.
	Token *events.Token
	// Items are the content items, when the response passed every rule.
	Items []ContentItem
	// Msg, Log, ErrorMsg and ErrorLog are the tool's messages (DL-04).
	Msg, Log, ErrorMsg, ErrorLog string
}

// OK reports whether the response passed every rule.
func (r *DeepLinkingResult) OK() bool {
	for _, c := range r.Checks {
		if !c.OK {
			return false
		}
	}
	return len(r.Checks) > 0
}

// deepLinkingClaims are the claims a deep linking response carries.
type deepLinkingClaims struct {
	Iss          string          `json:"iss"`
	Aud          audience        `json:"aud"`
	Exp          *float64        `json:"exp"`
	Iat          *float64        `json:"iat"`
	Nonce        string          `json:"nonce"`
	Deployment   string          `json:"https://purl.imsglobal.org/spec/lti/claim/deployment_id"`
	MessageType  string          `json:"https://purl.imsglobal.org/spec/lti/claim/message_type"`
	Version      string          `json:"https://purl.imsglobal.org/spec/lti/claim/version"`
	Data         *string         `json:"https://purl.imsglobal.org/spec/lti-dl/claim/data"`
	ContentItems json.RawMessage `json:"https://purl.imsglobal.org/spec/lti-dl/claim/content_items"`
	Msg          string          `json:"https://purl.imsglobal.org/spec/lti-dl/claim/msg"`
	Log          string          `json:"https://purl.imsglobal.org/spec/lti-dl/claim/log"`
	ErrorMsg     string          `json:"https://purl.imsglobal.org/spec/lti-dl/claim/errormsg"`
	ErrorLog     string          `json:"https://purl.imsglobal.org/spec/lti-dl/claim/errorlog"`
}

// ValidateDeepLinkingResponse checks the JWT a tool posted to the return URL
// (DL-02), reads its content items (DL-03) and its messages (DL-04). Every
// rule is recorded, pass or fail.
func ValidateDeepLinkingResponse(ctx context.Context, compact string, ex DeepLinkingExpect) *DeepLinkingResult {
	r := &DeepLinkingResult{}
	add := func(c events.Check) bool { r.Checks = append(r.Checks, c); return c.OK }

	if h, c, err := jws.Decode(compact); err == nil {
		r.Token = &events.Token{Compact: compact, Header: h, Claims: c}
	}
	parsed, err := jose.ParseSignedCompact(compact, []jose.SignatureAlgorithm{jose.RS256})
	got := "missing"
	switch {
	case compact == "":
	case r.Token == nil:
		got = "not a JWT"
	default:
		got = fmt.Sprintf("alg %v", r.Token.Header["alg"])
	}
	if !add(rule("JWT", "is a JWT signed with RS256", got, "alg RS256", err == nil,
		"Post the response as a form field named JWT: a JWT signed with your private key, with alg RS256.")) {
		return r
	}
	var cl deepLinkingClaims
	if err := json.Unmarshal(parsed.UnsafePayloadWithoutVerification(), &cl); !add(rule("JWT", "has a JSON object of claims", errText(err), "", err == nil,
		"Make the JWT's payload a JSON object with the deep linking response claims.")) {
		return r
	}
	r.Msg, r.Log, r.ErrorMsg, r.ErrorLog = cl.Msg, cl.Log, cl.ErrorMsg, cl.ErrorLog

	add(verifyWith(ctx, ex.Keys, ex.Tool, parsed))
	add(rule("iss", "is the tool's client ID", cl.Iss, ex.ClientID, cl.Iss == ex.ClientID,
		"Set iss to your client ID, "+ex.ClientID+": in a deep linking response the tool is the issuer."))
	add(rule("aud", "names the platform", strings.Join(cl.Aud, ", "), ex.Issuer, slices.Contains(cl.Aud, ex.Issuer),
		"Set aud to the platform's issuer, "+ex.Issuer+", from the request's iss."))
	exp, iat := date(cl.Exp), date(cl.Iat)
	add(rule("exp", "is in the future", stamp(exp), "after "+stamp(&ex.Now), exp != nil && ex.Now.Before(exp.Add(ClockSkew)),
		"Set exp a few minutes after iat, and check your server's clock."))
	add(rule("iat", "is not in the future", stamp(iat), "at most "+stamp(&ex.Now), iat != nil && !iat.After(ex.Now.Add(ClockSkew)),
		"Set iat to the time you sign the response, and check your server's clock."))
	add(rule("nonce", "is present", cl.Nonce, "a new random value", cl.Nonce != "",
		"Give the response a nonce of its own: a new random value."))
	add(rule("deployment_id", "is the request's", cl.Deployment, ex.Deployment, cl.Deployment == ex.Deployment,
		"Copy deployment_id from the deep linking request."))
	add(rule("message_type", "is "+MessageDeepLinkingResponse, cl.MessageType, MessageDeepLinkingResponse, cl.MessageType == MessageDeepLinkingResponse,
		"Set message_type to "+MessageDeepLinkingResponse+"."))
	add(rule("version", "is 1.3.0", cl.Version, "1.3.0", cl.Version == "1.3.0", "Set version to 1.3.0."))
	if ex.Settings.Data != "" {
		echoed := ""
		if cl.Data != nil {
			echoed = *cl.Data
		}
		add(rule("data", "is the request's data, unchanged", echoed, ex.Settings.Data, cl.Data != nil && *cl.Data == ex.Settings.Data,
			"Send back the data value from deep_linking_settings exactly as you received it."))
	}
	items, ok := contentItems(r, cl.ContentItems, ex.Settings)
	if ok && r.OK() {
		r.Items = items
	}
	return r
}

// verifyWith checks a JWT's signature with the tool's keys.
func verifyWith(ctx context.Context, keys *ToolKeys, tool string, parsed *jose.JSONWebSignature) events.Check {
	const desc, want = "is signed by the tool's key", "a signature that the tool's public key verifies"
	if keys == nil {
		return rule("signature", desc, "the scenario gives no key for "+tool, want, false,
			"Set jwks_url, or public_key, for "+tool+" in the scenario, so Greenroom can verify what the tool signs.")
	}
	kid := parsed.Signatures[0].Header.KeyID
	key, err := keys.Key(ctx, kid)
	if err != nil {
		return rule("signature", desc, err.Error(), want, false,
			"Sign with the private key of a key in "+keys.Source()+", and put that key's kid in the JWT header.")
	}
	if _, err := parsed.Verify(key); err != nil {
		return rule("signature", desc, "does not verify with the key "+keyName(kid), want, false,
			"Sign with the private key that matches "+keys.Source()+".")
	}
	return rule("signature", desc, "verified with the key "+keyName(kid)+" from "+keys.Source(), want, true, "")
}

// contentItems reads the content_items claim and records a rule for each item.
func contentItems(r *DeepLinkingResult, raw json.RawMessage, settings DeepLinkingSettings) ([]ContentItem, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return []ContentItem{}, true // no items: the user chose nothing
	}
	var items []ContentItem
	if err := json.Unmarshal(raw, &items); err != nil {
		r.Checks = append(r.Checks, rule("content_items", "is a list of content items", errText(err), "a JSON array", false,
			"Send content_items as an array of objects, each with a type."))
		return nil, false
	}
	ok := true
	if len(items) > 1 && !settings.AcceptMultiple {
		ok = false
		r.Checks = append(r.Checks, rule("content_items", "has one item, as accept_multiple is false", fmt.Sprint(len(items)), "1", false,
			"Send one item when the request's accept_multiple is false."))
	}
	for i, it := range items {
		p := fmt.Sprintf("content_items[%d]", i)
		if !appendRule(r, rule(p+".type", "is a type the platform accepts", it.Type, strings.Join(settings.AcceptTypes, " or "), slices.Contains(settings.AcceptTypes, it.Type),
			"Send only the types in the request's accept_types: "+strings.Join(settings.AcceptTypes, ", ")+".")) {
			ok = false
			continue
		}
		switch it.Type {
		case ItemLink:
			ok = appendRule(r, rule(p+".url", "is an absolute URL", it.URL, "such as https://example.com/page", absolute(it.URL),
				"Give every link item a full http or https URL.")) && ok
		case ItemResourceLink:
			if it.URL != "" {
				ok = appendRule(r, rule(p+".url", "is an absolute URL", it.URL, "the tool's launch URL for this resource", absolute(it.URL),
					"Give the resource link a full launch URL, or leave url out to use the tool's launch URL.")) && ok
			}
			if li := it.LineItem; li != nil {
				ok = appendRule(r, rule(p+".lineItem.scoreMaximum", "is a number above 0", number(li.ScoreMaximum), "above 0", li.ScoreMaximum != nil && *li.ScoreMaximum > 0,
					"Give a declared line item a scoreMaximum above 0, such as 10.")) && ok
			}
		}
	}
	return items, ok
}

// appendRule records a rule in a result and reports whether it passed.
func appendRule(r *DeepLinkingResult, c events.Check) bool {
	r.Checks = append(r.Checks, c)
	return c.OK
}

func absolute(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
