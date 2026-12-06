# Temporary: finds 1EdTech's AGS OpenAPI description and summarises its shape
# (versions, operations, media types, schema keywords), for AGS-06's design.
import hashlib, json, re, urllib.parse, urllib.request

def get(u):
    req = urllib.request.Request(u, headers={"User-Agent": "greenroom-ci-probe"})
    with urllib.request.urlopen(req, timeout=30) as r:
        return r.geturl(), r.headers.get("Content-Type", ""), r.read()

def notice(title, msg):
    msg = msg[:3800].replace("%", "%25").replace("\r", "%0D").replace("\n", "%0A")
    print(f"::notice title={title}::{msg}", flush=True)

base = "https://www.imsglobal.org/spec/lti-ags/v2p0/openapi/"
final, ctype, page = get(base)
text = page.decode("utf-8", "replace")
refs = sorted(set(re.findall(r'(?:src|href)\s*=\s*["\']([^"\']+)["\']', text)))
notice("Page", f"{final} {ctype} {len(page)} bytes\n" + "\n".join(refs))
config = []
for m in re.finditer(r'SwaggerUI|swagger_url|\burls?\s*:', text):
    config.append(text[max(0, m.start() - 300): m.start() + 700])
notice("Config in the page", "\n----\n".join(config[:3]) or "none")

# Drupal's swagger_ui formatter keeps each field's file in Drupal.settings, as
# JSON with escaped slashes.
for m in re.finditer(r'swagger_fields|file_name', text):
    notice("Settings in the page", text[max(0, m.start() - 200): m.start() + 1200])
    break
unescaped = text.replace("\\/", "/")
candidates = set(re.findall(r'["\']([^"\'\s]+\.(?:json|ya?ml))["\']', unescaped, re.I))
for js in refs:
    if js.endswith(".js") and not re.search(r'bundle|standalone|swagger-ui\.js|jquery|min\.js$', js, re.I):
        try:
            _, _, body = get(urllib.parse.urljoin(final, js))
            t = body.decode("utf-8", "replace").replace("\\/", "/")
            candidates |= set(re.findall(r'["\']([^"\'\s]+\.(?:json|ya?ml))["\']', t, re.I))
        except Exception as e:
            notice("Could not read " + js[-60:], repr(e))

shown = 0
for c in sorted(candidates):
    u = urllib.parse.urljoin(final, c)
    try:
        f, ct, body = get(u)
    except Exception as e:
        notice("Could not fetch", f"{u}: {e!r}")
        continue
    try:
        doc = json.loads(body)
    except Exception:
        notice("Not JSON", f"{f} {ct} {len(body)} bytes: {body[:200]!r}")
        continue
    if not isinstance(doc, dict) or not ("openapi" in doc or "swagger" in doc):
        continue
    keywords, formats = set(), set()
    def walk(n, in_schema=False):
        if isinstance(n, dict):
            for k, v in n.items():
                if in_schema:
                    keywords.add(k)
                    if k == "format":
                        formats.add(str(v))
                walk(v, in_schema or k in ("schema", "schemas", "definitions", "items", "properties"))
        elif isinstance(n, list):
            for v in n:
                walk(v, in_schema)
    walk(doc)
    ops = []
    for path, item in doc.get("paths", {}).items():
        for method, op in item.items():
            if not isinstance(op, dict) or method.startswith("x-"):
                continue
            rs = []
            for code, resp in (op.get("responses") or {}).items():
                media = list((resp.get("content") or {}).keys()) if isinstance(resp, dict) else []
                schema = ""
                if isinstance(resp, dict):
                    s = resp.get("schema") or next(iter((resp.get("content") or {}).values()), {}).get("schema")
                    schema = json.dumps(s)[:80] if s else ""
                rs.append(f"{code} {','.join(media)} {schema}")
            ops.append(f"{method.upper()} {path} id={op.get('operationId')} produces={op.get('produces')} -> " + " | ".join(rs))
    comps = list((doc.get("components", {}) or {}).get("schemas", {}).keys()) or list(doc.get("definitions", {}).keys())
    notice("Description", f"{f} {ct}\nsha256 {hashlib.sha256(body).hexdigest()} {len(body)} bytes\n"
           f"openapi={doc.get('openapi')} swagger={doc.get('swagger')} info={json.dumps(doc.get('info', {}))[:300]}\n"
           f"schemas: {comps}\nschema keywords: {sorted(keywords)}\nformats: {sorted(formats)}")
    notice("Operations", "\n".join(ops))
    shown += 1
    if shown >= 2:
        break
if not shown:
    notice("No description found", "candidates: " + ", ".join(sorted(candidates)))
