// A reference LTI 1.3 tool built on the LtiAdvantage library, which Greenroom's
// end-to-end tests launch (CMP-05). It must pass every check.
//
// LtiTokenValidator checks the signature against the platform's key set (RS256
// only), iss, aud, azp, exp, iat, the LTI version, that message_type is present,
// the deployment, and that the nonce is the one this login sent and is used once.
// The rest is the tool's job, and is done here: the state bound to the browser,
// the message type, the resource link, the roles claim and target_link_uri.
//
// After a launch, GET /api/roster and POST /api/grade call the platform's
// services, for the scenario's actions (CFG-08): they read the roster page by
// page and post a score for the user who launched. A deep linking request is
// answered at once with one resource link. The tool's own key signs its client
// assertions and deep linking responses; GET /jwks publishes it.

using System.Collections.Concurrent;
using System.IdentityModel.Tokens.Jwt;
using System.Net.Http.Headers;
using System.Security.Cryptography;
using System.Text.Encodings.Web;
using System.Text.Json;
using LtiAdvantage.AssignmentGradeServices;
using LtiAdvantage.DeepLinking;
using LtiAdvantage.IdentityModel.Client;
using LtiAdvantage.IdentityModel.Validation;
using Microsoft.AspNetCore.WebUtilities;
using Microsoft.IdentityModel.Tokens;

// The cookie that names a launch's session, for the actions after it.
const string SessionCookie = "dotnet-tool-session";

var builder = WebApplication.CreateBuilder(args);
var tool = ToolConfig.FromEnvironment();
builder.Services.AddSingleton(tool);
// One key set cache for every launch: the platform's keys are fetched once and
// fetched again whenever a token names a key the cache does not have. Each
// Greenroom run signs with a new key, so any wait between fetches would reject
// every launch of a run started just after another. A production tool should
// still limit how often a forged kid can make it fetch, to a few seconds.
builder.Services.AddSingleton(new JwksCache(new HttpClient(),
    cacheDuration: TimeSpan.FromHours(1), minimumRefreshInterval: TimeSpan.Zero));
builder.Services.AddSingleton<INonceStore>(new InMemoryNonceStore());
// The tool's key: a new one each start is fine for a test tool.
builder.Services.AddSingleton(ToolKey.Generate());
// The launches this tool has seen, by session cookie, for the service calls
// the scenario's actions make after a launch.
builder.Services.AddSingleton(new ConcurrentDictionary<string, LaunchSession>());
builder.Services.AddHttpClient();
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
app.MapPost("/launch", async (HttpContext http, ToolConfig cfg, JwksCache jwks, INonceStore nonces, ToolKey key,
    ConcurrentDictionary<string, LaunchSession> sessions, ILogger<ToolConfig> log) =>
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
        var messageType = claims.TryGetProperty(lti + "message_type", out var mt) ? mt.GetString() : null;
        if (messageType is not ("LtiResourceLinkRequest" or "LtiDeepLinkingRequest"))
            return Reject("this tool handles resource link launches and deep linking requests only.");
        if (messageType == "LtiResourceLinkRequest" && (!claims.TryGetProperty(lti + "resource_link", out var link)
            || link.ValueKind != JsonValueKind.Object || !link.TryGetProperty("id", out var linkId) || string.IsNullOrEmpty(linkId.GetString())))
            return Reject("the resource_link claim has no id.");
        if (!claims.TryGetProperty(lti + "roles", out var roles) || roles.ValueKind != JsonValueKind.Array)
            return Reject("the roles claim is missing.");
        if (!claims.TryGetProperty(lti + "target_link_uri", out var targetLink) || !SameOrigin(targetLink.GetString(), cfg.LaunchUrl))
            return Reject("target_link_uri is not this tool.");

        if (messageType == "LtiDeepLinkingRequest")
            return DeepLinkingResponse(claims, cfg, key);

        // Remember the launch's services for the actions that follow it.
        var session = RandomToken();
        sessions[session] = LaunchSession.From(claims);
        http.Response.Cookies.Append(SessionCookie, session, new CookieOptions
        {
            HttpOnly = true,
            Path = "/",
            Secure = http.Request.IsHttps,
            SameSite = SameSiteMode.Lax,
        });
    }
    catch (Exception e) when (e is JsonException or InvalidOperationException or KeyNotFoundException)
    {
        return Reject("a claim is missing or has the wrong type.");
    }

    return Results.Content("<!doctype html><title>Launched</title><main data-greenroom=\"launched\">Welcome to the course.</main>", "text/html");
});

// The tool's public key, which verifies its client assertions and deep linking
// responses.
app.MapGet("/jwks", (ToolKey key) => Results.Json(new { keys = new[] { key.PublicJwk() } }));

// Reads the roster of the course the browser launched into, every page of it.
app.MapGet("/api/roster", async (HttpContext http, ConcurrentDictionary<string, LaunchSession> sessions, ToolConfig cfg,
    ToolKey key, IHttpClientFactory clients) =>
{
    if (!Launched(http, sessions, out var launch))
        return Results.Text("No session: launch first.", statusCode: StatusCodes.Status401Unauthorized);
    if (launch.MembershipsUrl is null)
        return Results.Text("The launch has no roster service.", statusCode: StatusCodes.Status409Conflict);
    var client = clients.CreateClient();
    var token = await AccessToken(client, cfg, key, "https://purl.imsglobal.org/spec/lti-nrps/scope/contextmembership.readonly", http.RequestAborted);
    if (token is null)
        return Results.Text("The platform refused a token.", statusCode: StatusCodes.Status502BadGateway);

    var members = 0;
    for (Uri? page = new(launch.MembershipsUrl); page is not null;)
    {
        using var request = new HttpRequestMessage(HttpMethod.Get, page);
        request.Headers.Authorization = new AuthenticationHeaderValue("Bearer", token);
        request.Headers.Accept.ParseAdd("application/vnd.ims.lti-nrps.v2.membershipcontainer+json");
        using var response = await client.SendAsync(request, http.RequestAborted);
        if (!response.IsSuccessStatusCode)
            return Results.Text($"The platform refused: {(int)response.StatusCode}.", statusCode: StatusCodes.Status502BadGateway);
        using var doc = await JsonDocument.ParseAsync(await response.Content.ReadAsStreamAsync(http.RequestAborted), cancellationToken: http.RequestAborted);
        if (doc.RootElement.TryGetProperty("members", out var list) && list.ValueKind == JsonValueKind.Array)
            members += list.GetArrayLength();
        page = response.GetNextPageUrl(page);
    }
    return Results.Json(new { members });
});

// Posts a score for the user who launched, to the launch's line item.
app.MapPost("/api/grade", async (HttpContext http, ConcurrentDictionary<string, LaunchSession> sessions, ToolConfig cfg,
    ToolKey key, IHttpClientFactory clients) =>
{
    if (!Launched(http, sessions, out var launch))
        return Results.Text("No session: launch first.", statusCode: StatusCodes.Status401Unauthorized);
    const string scoreScope = "https://purl.imsglobal.org/spec/lti-ags/scope/score";
    if (launch.LineItemUrl is null || !launch.AgsScopes.Contains(scoreScope))
        return Results.Text("The launch has no line item to post a score to.", statusCode: StatusCodes.Status409Conflict);
    var client = clients.CreateClient();
    var token = await AccessToken(client, cfg, key, scoreScope, http.RequestAborted);
    if (token is null)
        return Results.Text("The platform refused a token.", statusCode: StatusCodes.Status502BadGateway);
    var score = new Score
    {
        UserId = launch.UserId,
        ScoreGiven = 7,
        ScoreMaximum = 10,
        ActivityProgress = ActivityProgress.Completed,
        GradingProgress = GradingProgress.FullyGraded,
        TimeStamp = DateTime.UtcNow,
    };
    // Posted here rather than with LtiAdvantage's PostScoreAsync, which takes
    // only https line items: Greenroom's tests run the platform over http.
    var scores = new UriBuilder(launch.LineItemUrl);
    scores.Path = scores.Path.TrimEnd('/') + "/scores";
    using var request = new HttpRequestMessage(HttpMethod.Post, scores.Uri)
    {
        Content = new StringContent(JsonSerializer.Serialize(score), null, "application/vnd.ims.lis.v1.score+json"),
    };
    request.Headers.Authorization = new AuthenticationHeaderValue("Bearer", token);
    using var response = await client.SendAsync(request, http.RequestAborted);
    if (!response.IsSuccessStatusCode)
        return Results.Text($"The platform refused: {(int)response.StatusCode}.", statusCode: StatusCodes.Status502BadGateway);
    return Results.Json(new { posted = true });
});

app.Run();

static string RandomToken() => Convert.ToHexString(RandomNumberGenerator.GetBytes(16));

static string StateCookie(string state) => "lti1p3-state-" + state;

static bool Launched(HttpContext http, ConcurrentDictionary<string, LaunchSession> sessions, out LaunchSession launch)
{
    launch = null!;
    return http.Request.Cookies[SessionCookie] is { } id && sessions.TryGetValue(id, out launch!);
}

// AccessToken asks the platform's token endpoint for one scope, with a client
// assertion signed by the tool's key; null when the platform refuses.
static async Task<string?> AccessToken(HttpClient client, ToolConfig cfg, ToolKey key, string scope, CancellationToken ct)
{
    var response = await AccessTokenUtil.GetAccessTokenAsync(client, cfg.ClientId, new[] { scope }, cfg.ClientId,
        cfg.TokenUrl, key.PrivatePem, key.KeyId, ct);
    return response.IsError ? null : response.AccessToken;
}

// DeepLinkingResponse answers a deep linking request with one resource link,
// signed by the tool's key, in a form the browser posts back to the platform.
static IResult DeepLinkingResponse(JsonElement claims, ToolConfig cfg, ToolKey key)
{
    var settings = claims.GetProperty("https://purl.imsglobal.org/spec/lti-dl/claim/deep_linking_settings");
    var returnUrl = settings.GetProperty("deep_link_return_url").GetString()!;
    var now = DateTimeOffset.UtcNow;
    var response = new LtiDeepLinkingResponse
    {
        DeploymentId = claims.GetProperty("https://purl.imsglobal.org/spec/lti/claim/deployment_id").GetString(),
        MessageType = "LtiDeepLinkingResponse",
        Version = "1.3.0",
        Nonce = RandomToken(),
        ContentItems = new ContentItem[] { new LtiLinkItem { Title = "Quiz from the .NET tool", Url = cfg.LaunchUrl } },
    };
    if (settings.TryGetProperty("data", out var data) && data.ValueKind == JsonValueKind.String)
        response.Data = data.GetString();
    response["iss"] = cfg.ClientId;
    response["aud"] = cfg.Issuer;
    response["iat"] = now.ToUnixTimeSeconds();
    response["exp"] = now.AddMinutes(5).ToUnixTimeSeconds();
    var jwt = new JwtSecurityTokenHandler().WriteToken(new JwtSecurityToken(new JwtHeader(key.Signing), response));

    var html = HtmlEncoder.Default;
    return Results.Content(
        "<!doctype html><title>Adding content</title><body>" +
        $"<form method=\"post\" action=\"{html.Encode(returnUrl)}\"><input type=\"hidden\" name=\"JWT\" value=\"{html.Encode(jwt)}\"></form>" +
        "<script>document.forms[0].submit();</script></body>", "text/html");
}

static bool SameOrigin(string? a, string b) =>
    Uri.TryCreate(a, UriKind.Absolute, out var ua) && Uri.TryCreate(b, UriKind.Absolute, out var ub)
    && Uri.Compare(ua, ub, UriComponents.SchemeAndServer, UriFormat.Unescaped, StringComparison.OrdinalIgnoreCase) == 0;

/// <summary>How the tool is registered with the platform, from environment variables.</summary>
public sealed record ToolConfig(string Issuer, string ClientId, string DeploymentId, string ToolUrl)
{
    public string AuthUrl => Issuer + "/auth";
    public string JwksUrl => Issuer + "/.well-known/jwks.json";
    public string TokenUrl => Issuer + "/token";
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

/// <summary>The tool's signing key: it signs client assertions and deep linking responses.</summary>
public sealed class ToolKey
{
    public required string KeyId { get; init; }
    public required string PrivatePem { get; init; }
    public required RsaSecurityKey Public { get; init; }
    public required SigningCredentials Signing { get; init; }

    public static ToolKey Generate()
    {
        var pair = RsaPemKeys.GenerateKeyPair();
        return new ToolKey
        {
            KeyId = pair.KeyId,
            PrivatePem = pair.PrivateKey,
            Public = RsaPemKeys.PublicKeyFromPem(pair.PublicKey, pair.KeyId),
            Signing = RsaPemKeys.SigningCredentialsFromPem(pair.PrivateKey, pair.KeyId),
        };
    }

    /// <summary>The public key as a JWK, for GET /jwks.</summary>
    public object PublicJwk()
    {
        var jwk = JsonWebKeyConverter.ConvertFromRSASecurityKey(Public);
        return new { kty = jwk.Kty, kid = KeyId, use = "sig", alg = SecurityAlgorithms.RsaSha256, n = jwk.N, e = jwk.E };
    }
}

/// <summary>What a resource link launch gave the tool to call the platform's services with.</summary>
public sealed record LaunchSession(string UserId, string? LineItemUrl, string[] AgsScopes, string? MembershipsUrl)
{
    public static LaunchSession From(JsonElement claims)
    {
        string? lineItem = null, memberships = null;
        var scopes = Array.Empty<string>();
        if (claims.TryGetProperty("https://purl.imsglobal.org/spec/lti-ags/claim/endpoint", out var ags) && ags.ValueKind == JsonValueKind.Object)
        {
            lineItem = ags.TryGetProperty("lineitem", out var li) ? li.GetString() : null;
            if (ags.TryGetProperty("scope", out var sc) && sc.ValueKind == JsonValueKind.Array)
                scopes = sc.EnumerateArray().Select(x => x.GetString() ?? "").ToArray();
        }
        if (claims.TryGetProperty("https://purl.imsglobal.org/spec/lti-nrps/claim/namesroleservice", out var nrps) && nrps.ValueKind == JsonValueKind.Object)
            memberships = nrps.TryGetProperty("context_memberships_url", out var m) ? m.GetString() : null;
        return new LaunchSession(claims.GetProperty("sub").GetString() ?? "", lineItem, scopes, memberships);
    }
}
