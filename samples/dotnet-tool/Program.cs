// A reference LTI 1.3 tool built on the LtiAdvantage library, which Greenroom's
// end-to-end tests launch (CMP-05). It must pass every check.
//
// LtiTokenValidator checks the signature against the platform's key set (RS256
// only), iss, aud, azp, exp, iat, the LTI version, that message_type is present,
// the deployment, and that the nonce is the one this login sent and is used once.
// The rest is the tool's job, and is done here: the state bound to the browser,
// the message type, the resource link, the roles claim and target_link_uri.

using System.Security.Cryptography;
using System.Text.Json;
using LtiAdvantage.IdentityModel.Validation;
using Microsoft.AspNetCore.WebUtilities;

var builder = WebApplication.CreateBuilder(args);
var tool = ToolConfig.FromEnvironment();
builder.Services.AddSingleton(tool);
// One key set cache for every launch: the platform's keys are fetched once and
// fetched again when a token names a key the cache does not have, at most every
// five seconds. Each Greenroom run signs with a new key, so a longer wait would
// reject every launch of a greenroom test started just after greenroom up.
builder.Services.AddSingleton(new JwksCache(new HttpClient(),
    cacheDuration: TimeSpan.FromHours(1), minimumRefreshInterval: TimeSpan.FromSeconds(5)));
builder.Services.AddSingleton<INonceStore>(new InMemoryNonceStore());
var app = builder.Build();

// OIDC login initiation: check who is asking, then send the browser to the
// platform's auth URL with a fresh state and nonce. The state cookie binds the
// login to this browser; its value is the nonce the token must carry.
app.MapMethods("/login", new[] { "GET", "POST" }, async (HttpContext http, ToolConfig cfg) =>
{
    var form = http.Request.HasFormContentType ? await http.Request.ReadFormAsync() : null;
    string? Param(string name) => form?[name].FirstOrDefault() ?? http.Request.Query[name].FirstOrDefault();

    var loginHint = Param("login_hint");
    var target = Param("target_link_uri");
    var clientId = Param("client_id");
    if (Param("iss") != cfg.Issuer || string.IsNullOrEmpty(loginHint) || string.IsNullOrEmpty(target))
        return Results.BadRequest("Unknown issuer, or login_hint or target_link_uri missing.");
    if (!string.IsNullOrEmpty(clientId) && clientId != cfg.ClientId)
        return Results.BadRequest("Unknown client_id.");
    if (!SameOrigin(target, cfg.LaunchUrl))
        return Results.BadRequest("target_link_uri is not this tool.");

    var state = RandomToken();
    var nonce = RandomToken();
    http.Response.Cookies.Append(StateCookie(state), nonce, new CookieOptions
    {
        HttpOnly = true,
        Path = "/",
        MaxAge = TimeSpan.FromMinutes(5),
        // A real LMS is on another site, so over HTTPS the cookie must be
        // SameSite=None; Secure to come back with the launch. Over plain HTTP,
        // as in Greenroom's tests on one site, Lax is what works.
        Secure = http.Request.IsHttps,
        SameSite = http.Request.IsHttps ? SameSiteMode.None : SameSiteMode.Lax,
    });

    var query = new Dictionary<string, string?>
    {
        ["scope"] = "openid",
        ["response_type"] = "id_token",
        ["response_mode"] = "form_post",
        ["prompt"] = "none",
        ["client_id"] = cfg.ClientId,
        ["redirect_uri"] = cfg.LaunchUrl,
        ["login_hint"] = loginHint,
        ["state"] = state,
        ["nonce"] = nonce,
    };
    var messageHint = Param("lti_message_hint");
    if (!string.IsNullOrEmpty(messageHint))
        query["lti_message_hint"] = messageHint;
    return Results.Redirect(QueryHelpers.AddQueryString(cfg.AuthUrl, query));
});

// The launch: the ID token, posted by the browser with the state.
app.MapPost("/launch", async (HttpContext http, ToolConfig cfg, JwksCache jwks, INonceStore nonces, ILogger<ToolConfig> log) =>
{
    IResult Reject(string why)
    {
        log.LogWarning("Launch rejected: {Why}", why);
        return Results.Text("The launch could not be verified: " + why, statusCode: StatusCodes.Status401Unauthorized);
    }

    var form = await http.Request.ReadFormAsync();
    var idToken = form["id_token"].FirstOrDefault();
    var state = form["state"].FirstOrDefault();
    if (string.IsNullOrEmpty(idToken) || string.IsNullOrEmpty(state))
        return Reject("id_token and state are required.");

    // The login must have started in this browser, and a state works once.
    var expectedNonce = http.Request.Cookies[StateCookie(state)];
    http.Response.Cookies.Delete(StateCookie(state), new CookieOptions { Path = "/" });
    if (string.IsNullOrEmpty(expectedNonce))
        return Reject("the state does not match a login started in this browser.");

    var validator = new LtiTokenValidator(new LtiTokenValidationOptions
    {
        Issuer = cfg.Issuer,
        ClientId = cfg.ClientId,
        JwksUri = cfg.JwksUrl,
        NonceStore = nonces,
        DeploymentIds = new List<string> { cfg.DeploymentId },
    }, jwks);
    var result = await validator.ValidateAsync(idToken, expectedNonce, http.RequestAborted);
    if (!result.IsValid)
        return Reject(result.Error);

    // What the library leaves to the tool.
    try
    {
        using var doc = JsonDocument.Parse(result.Payload.SerializeToJson());
        var claims = doc.RootElement;
        const string lti = "https://purl.imsglobal.org/spec/lti/claim/";
        if (!claims.TryGetProperty(lti + "message_type", out var messageType) || messageType.GetString() != "LtiResourceLinkRequest")
            return Reject("this tool handles resource link launches only.");
        if (!claims.TryGetProperty(lti + "resource_link", out var link) || link.ValueKind != JsonValueKind.Object
            || !link.TryGetProperty("id", out var linkId) || string.IsNullOrEmpty(linkId.GetString()))
            return Reject("the resource_link claim has no id.");
        if (!claims.TryGetProperty(lti + "roles", out var roles) || roles.ValueKind != JsonValueKind.Array)
            return Reject("the roles claim is missing.");
        if (!claims.TryGetProperty(lti + "target_link_uri", out var targetLink) || !SameOrigin(targetLink.GetString(), cfg.LaunchUrl))
            return Reject("target_link_uri is not this tool.");
    }
    catch (Exception e) when (e is JsonException or InvalidOperationException)
    {
        return Reject("a claim has the wrong type.");
    }

    return Results.Content("<!doctype html><title>Launched</title><main data-greenroom=\"launched\">Welcome to the course.</main>", "text/html");
});

app.Run();

static string RandomToken() => Convert.ToHexString(RandomNumberGenerator.GetBytes(16));

static string StateCookie(string state) => "lti1p3-state-" + state;

static bool SameOrigin(string? a, string b) =>
    Uri.TryCreate(a, UriKind.Absolute, out var ua) && Uri.TryCreate(b, UriKind.Absolute, out var ub)
    && Uri.Compare(ua, ub, UriComponents.SchemeAndServer, UriFormat.Unescaped, StringComparison.OrdinalIgnoreCase) == 0;

/// <summary>How the tool is registered with the platform, from environment variables.</summary>
public sealed record ToolConfig(string Issuer, string ClientId, string DeploymentId, string ToolUrl)
{
    public string AuthUrl => Issuer + "/auth";
    public string JwksUrl => Issuer + "/.well-known/jwks.json";
    public string LaunchUrl => ToolUrl + "/launch";

    public static ToolConfig FromEnvironment()
    {
        static string Env(string name, string? fallback = null) =>
            (Environment.GetEnvironmentVariable(name) is { Length: > 0 } v ? v : fallback)
            ?? throw new InvalidOperationException($"Set {name}.");
        return new ToolConfig(
            Env("GREENROOM_ISSUER").TrimEnd('/'),
            Env("CLIENT_ID", "dotnet-tool"),
            Env("DEPLOYMENT_ID", "dep-1"),
            Env("TOOL_URL").TrimEnd('/'));
    }
}
