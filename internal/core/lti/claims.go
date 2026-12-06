// Package lti holds LTI 1.3 vocabulary shared by everything that shows or
// checks messages: claim names, what they mean and where the spec defines
// them, so the inspector, reports and MCP server use the same words (USE-03).
package lti

import "strings"

// ClaimPrefix starts every LTI claim name.
const ClaimPrefix = "https://purl.imsglobal.org/spec/lti/claim/"

const (
	coreSpec = "https://www.imsglobal.org/spec/lti/v1p3/"
	agsSpec  = "https://www.imsglobal.org/spec/lti-ags/v2p0/"
	nrpsSpec = "https://www.imsglobal.org/spec/lti-nrps/v2p0"
	oidc     = "https://openid.net/specs/openid-connect-core-1_0.html"
	jwtSpec  = "https://www.rfc-editor.org/rfc/rfc7519"
	jwsSpec  = "https://www.rfc-editor.org/rfc/rfc7515"
)

// Claim describes one claim or JOSE header parameter.
type Claim struct {
	// Short is the name to show: the claim name without ClaimPrefix.
	Short   string
	Meaning string
	// Spec links to the section that defines the claim.
	Spec string
}

var claims = map[string]Claim{
	"iss":         {Meaning: "Issuer: the platform that made the token. The tool checks it against its registration.", Spec: oidc + "#IDToken"},
	"aud":         {Meaning: "Audience: the client ID the token is for. The tool must reject tokens meant for anyone else.", Spec: oidc + "#IDToken"},
	"azp":         {Meaning: "Authorized party: the client ID, required when aud lists more than one value.", Spec: oidc + "#IDToken"},
	"sub":         {Meaning: "Subject: the platform's stable ID for the user who launched.", Spec: coreSpec + "#user-identity-claims"},
	"exp":         {Meaning: "Expiry time, in seconds since 1970. The tool must reject the token after it.", Spec: oidc + "#IDToken"},
	"iat":         {Meaning: "Issued-at time, in seconds since 1970.", Spec: oidc + "#IDToken"},
	"nonce":       {Meaning: "The value the tool sent in its authentication request. The tool must check it and accept each one only once.", Spec: oidc + "#IDToken"},
	"name":        {Meaning: "The user's full name.", Spec: coreSpec + "#user-identity-claims"},
	"given_name":  {Meaning: "The user's given or first names.", Spec: coreSpec + "#user-identity-claims"},
	"family_name": {Meaning: "The user's family or last names.", Spec: coreSpec + "#user-identity-claims"},
	"email":       {Meaning: "The user's email address. Greenroom only sends reserved example addresses.", Spec: coreSpec + "#user-identity-claims"},
	"locale":      {Meaning: "The user's preferred language, as a BCP 47 tag.", Spec: coreSpec + "#user-identity-claims"},

	ClaimPrefix + "message_type":        {Meaning: "What kind of LTI message this is, such as LtiResourceLinkRequest.", Spec: coreSpec + "#message-type-claim"},
	ClaimPrefix + "version":             {Meaning: "The LTI version the message follows: 1.3.0.", Spec: coreSpec + "#lti-version-claim"},
	ClaimPrefix + "deployment_id":       {Meaning: "Which deployment of the tool this launch belongs to. Tools often map it to an account.", Spec: coreSpec + "#lti-deployment-id-claim"},
	ClaimPrefix + "target_link_uri":     {Meaning: "Where the tool should take the user. Trust this signed value, not the unsigned one from the login initiation.", Spec: coreSpec + "#target-link-uri"},
	ClaimPrefix + "resource_link":       {Meaning: "The placement of the tool in the course that was launched: a stable ID and a title.", Spec: coreSpec + "#resource-link-claim"},
	ClaimPrefix + "roles":               {Meaning: "The user's roles as LIS role URIs: context roles such as Learner, plus institution and system roles.", Spec: coreSpec + "#roles-claim"},
	ClaimPrefix + "context":             {Meaning: "The course or group the launch came from.", Spec: coreSpec + "#context-claim"},
	ClaimPrefix + "tool_platform":       {Meaning: "The platform instance that sent the launch.", Spec: coreSpec + "#platform-instance-claim"},
	ClaimPrefix + "launch_presentation": {Meaning: "How the platform shows the tool (window, iframe) and where to send the user back.", Spec: coreSpec + "#launch-presentation-claim"},
	ClaimPrefix + "custom":              {Meaning: "Custom parameters set for this tool or link. Values are always strings.", Spec: coreSpec + "#custom-properties-and-variable-substitution"},
	ClaimPrefix + "role_scope_mentor":   {Meaning: "Users the launching mentor may see, such as a parent's children.", Spec: coreSpec + "#role-scope-mentor-claims"},
	ClaimPrefix + "lis":                 {Meaning: "Identifiers from the student information system.", Spec: coreSpec + "#learning-information-services-lis-claim"},

	"https://purl.imsglobal.org/spec/lti-nrps/claim/namesroleservice": {Meaning: "The roster: where the tool reads the course's members and their roles, and the service versions it may use.", Spec: nrpsSpec + "#claim-for-inclusion-in-lti-messages"},
	"https://purl.imsglobal.org/spec/lti-ags/claim/endpoint":          {Meaning: "Grade passback: the scopes the tool may ask a token for, the course's line items URL, and the line item of this link when it has exactly one.", Spec: agsSpec + "#assignment-and-grade-service-claim"},
}

var headers = map[string]Claim{
	"alg": {Meaning: "The signing algorithm. LTI 1.3 uses RS256; a tool must never accept none.", Spec: jwsSpec + "#section-4.1.1"},
	"kid": {Meaning: "The ID of the key that signed the token. The tool looks it up in the platform's key set.", Spec: jwsSpec + "#section-4.1.4"},
	"typ": {Meaning: "The token type, JWT.", Spec: jwtSpec + "#section-5.1"},
}

// DescribeClaim returns what a claim means. Unknown claims get their short name only.
func DescribeClaim(name string) (Claim, bool) {
	c, ok := claims[name]
	c.Short = strings.TrimPrefix(name, ClaimPrefix)
	return c, ok
}

// DescribeHeader returns what a JOSE header parameter means.
func DescribeHeader(name string) (Claim, bool) {
	c, ok := headers[name]
	c.Short = name
	return c, ok
}
