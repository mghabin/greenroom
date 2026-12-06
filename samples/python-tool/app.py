"""A reference LTI 1.3 tool built on PyLTI1p3 and Flask, which Greenroom's
end-to-end tests launch (CMP-05). It must pass every check.

PyLTI1p3 checks the state against the cookie its login set, the signature
against the platform's key set (RS256, with the key the header's kid names),
exp through PyJWT, the issuer and the first audience against the
registration, the deployment, the message type, version, resource link and
roles, and that the nonce is one this tool issued. The rest is the tool's job,
and is done here:

- azp: PyLTI1p3 turns PyJWT's audience check off and compares only the first
  audience with the client ID, so a token for several audiences must also
  name this tool in azp;
- iat not in the future, with a minute of clock skew: not every PyJWT version
  checks it;
- each nonce is used once: PyLTI1p3 keeps a nonce after the launch that used
  it, so a captured launch would work again until its cache forgets it;
- target_link_uri must be this tool.

After a launch, GET /api/roster and POST /api/grade call the platform's
services, for the scenario's actions (CFG-08): they read the roster page by
page and post a score for the user who launched. A deep linking request is
answered at once with one resource link.
"""

import datetime
import os
import secrets
import threading
import time
from urllib.parse import urlsplit

from cryptography.hazmat.primitives import serialization
from cryptography.hazmat.primitives.asymmetric import rsa
from flask import Flask, jsonify, session
from flask_caching import Cache
from pylti1p3.contrib.flask import (
    FlaskCacheDataStorage,
    FlaskMessageLaunch,
    FlaskOIDCLogin,
    FlaskRequest,
)
from pylti1p3.deep_link_resource import DeepLinkResource
from pylti1p3.exception import LtiException, OIDCException
from pylti1p3.grade import Grade
from pylti1p3.tool_config import ToolConfDict

ISSUER = os.environ["GREENROOM_ISSUER"].rstrip("/")
TOOL_URL = os.environ["TOOL_URL"].rstrip("/")
CLIENT_ID = os.environ.get("CLIENT_ID", "python-tool")
DEPLOYMENT_ID = os.environ.get("DEPLOYMENT_ID", "dep-1")

CLAIM = "https://purl.imsglobal.org/spec/lti/claim/"

# SKEW is how far the platform's clock may be ahead of this tool's, in seconds.
SKEW = 60

# The tool's key signs its client assertions and deep linking responses; GET
# /jwks publishes it. A new one each start is fine for a test tool.
_key = rsa.generate_private_key(public_exponent=65537, key_size=2048)
TOOL_CONF = ToolConfDict(
    {
        ISSUER: {
            "client_id": CLIENT_ID,
            "auth_login_url": ISSUER + "/auth",
            "auth_token_url": ISSUER + "/token",
            "key_set_url": ISSUER + "/.well-known/jwks.json",
            "key_set": None,
            "deployment_ids": [DEPLOYMENT_ID],
        }
    }
)
TOOL_CONF.set_private_key(
    ISSUER,
    _key.private_bytes(
        serialization.Encoding.PEM, serialization.PrivateFormat.PKCS8, serialization.NoEncryption()
    ).decode(),
)
TOOL_CONF.set_public_key(
    ISSUER,
    _key.public_key()
    .public_bytes(serialization.Encoding.PEM, serialization.PublicFormat.SubjectPublicKeyInfo)
    .decode(),
)

app = Flask(__name__)
app.config.update(
    SECRET_KEY=secrets.token_hex(32),
    CACHE_TYPE="SimpleCache",
    CACHE_DEFAULT_TIMEOUT=600,
    SESSION_COOKIE_HTTPONLY=True,
    SESSION_COOKIE_SAMESITE="Lax",
)
cache = Cache(app)


def storage():
    """Where PyLTI1p3 keeps states, nonces and launches: this process's cache."""
    return FlaskCacheDataStorage(cache)


def text(body, status):
    return body, status, {"Content-Type": "text/plain; charset=utf-8"}


def same_origin(url):
    """Whether a URL is on this tool: its scheme, host and port."""
    a, b = urlsplit(url or ""), urlsplit(TOOL_URL)
    return (a.scheme, a.hostname, a.port) == (b.scheme, b.hostname, b.port)


_used_nonces = {}  # issuer and nonce -> when the tool may forget it
_lock = threading.Lock()


def first_use(issuer, nonce):
    """Records a nonce, and reports whether it was new."""
    now = time.time()
    with _lock:
        for k in [k for k, until in _used_nonces.items() if until < now]:
            del _used_nonces[k]
        key = issuer + " " + nonce
        if key in _used_nonces:
            return False
        _used_nonces[key] = now + 3600
        return True


def refusal(claims):
    """What PyLTI1p3 leaves to the tool. Returns why the launch is refused, or None."""
    aud = claims.get("aud")
    audiences = aud if isinstance(aud, list) else [aud]
    if CLIENT_ID not in audiences:
        return "aud does not name this tool."
    azp = claims.get("azp")
    if (len(audiences) > 1 or azp is not None) and azp != CLIENT_ID:
        return "the token is for several audiences, and azp is not this tool."
    iat = claims.get("iat")
    if not isinstance(iat, (int, float)) or iat > time.time() + SKEW:
        return "iat is in the future."
    if not same_origin(claims.get(CLAIM + "target_link_uri")):
        return "target_link_uri is not this tool."
    if not first_use(claims.get("iss", ""), claims.get("nonce", "")):
        return "the nonce was used before."
    return None


@app.route("/login", methods=["GET", "POST"])
def login():
    request = FlaskRequest()
    target = request.get_param("target_link_uri")
    if not same_origin(target):
        return text("target_link_uri is not this tool.", 400)
    try:
        return FlaskOIDCLogin(request, TOOL_CONF, launch_data_storage=storage()).redirect(target)
    except (LtiException, OIDCException) as e:
        return text("Login refused: " + str(e), 400)


@app.post("/launch")
def launch():
    try:
        message = FlaskMessageLaunch(FlaskRequest(), TOOL_CONF, launch_data_storage=storage())
        claims = message.get_launch_data()  # validates the launch
    except LtiException as e:
        return text("Launch refused: " + str(e), 401)
    why = refusal(claims)
    if why:
        return text("Launch refused: " + why, 403)

    if message.is_deep_link_launch():
        item = DeepLinkResource().set_url(TOOL_URL + "/launch").set_title("Quiz from the Python tool")
        return message.get_deep_link().output_response_form([item])

    session["launch_id"] = message.get_launch_id()
    name = claims.get("name") or "there"
    return (
        '<!doctype html><title>Python tool</title>'
        f'<main data-greenroom="launched">Hello, {escape(name)}.</main>'
    )


def escape(s):
    return str(s).replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;").replace('"', "&quot;")


def launched():
    """The launch this browser session made, or None."""
    launch_id = session.get("launch_id")
    if not launch_id:
        return None
    try:
        return FlaskMessageLaunch.from_cache(launch_id, FlaskRequest(), TOOL_CONF, launch_data_storage=storage())
    except LtiException:
        return None


@app.get("/api/roster")
def roster():
    message = launched()
    if message is None:
        return text("No session: launch first.", 401)
    if not message.has_nrps():
        return text("The launch has no roster service.", 409)
    try:
        members = message.get_nrps().get_members()  # follows Link: rel="next"
    except LtiException as e:
        return text("The platform refused: " + str(e), 502)
    return jsonify(members=len(members))


@app.post("/api/grade")
def grade():
    message = launched()
    if message is None:
        return text("No session: launch first.", 401)
    if not message.has_ags():
        return text("The launch has no grade service.", 409)
    now = datetime.datetime.now(datetime.timezone.utc)
    score = (
        Grade()
        .set_score_given(7)
        .set_score_maximum(10)
        .set_timestamp(now.isoformat(timespec="milliseconds").replace("+00:00", "Z"))
        .set_activity_progress("Completed")
        .set_grading_progress("FullyGraded")
        .set_user_id(message.get_launch_data()["sub"])
    )
    try:
        message.get_ags().put_grade(score)
    except LtiException as e:
        return text("The platform refused: " + str(e), 502)
    return jsonify(posted=True)


@app.get("/jwks")
def jwks():
    # get_jwks() with no issuer returns no keys: the key belongs to a registration.
    return jsonify(TOOL_CONF.get_jwks(iss=ISSUER))
