# Temporary: summarises 1EdTech's AGS OpenAPI description for AGS-06's
# design. python3 probe-ags-openapi.py PART: 0 = header and operations,
# 1.. = component schemas, ten notices per step at most.
import hashlib, json, os, sys

import traceback
sys.excepthook = lambda t, v, tb: print("::error title=Probe::" + "".join(traceback.format_exception(t, v, tb)).replace("%", "%25").replace("\n", "%0A"), flush=True)
part = int(sys.argv[1])
tmp = os.environ["RUNNER_TEMP"]
raw = open(os.path.join(tmp, "ags.yaml"), "rb").read()
doc = json.load(open(os.path.join(tmp, "ags.json")))

def notice(title, msg):
    msg = msg.replace("%", "%25").replace("\r", "%0D").replace("\n", "%0A")
    print(f"::notice title={title}::{msg}", flush=True)

def chunks(lines, size=3800):
    out, cur = [], ""
    for l in lines:
        while len(l) > size:
            if cur:
                out.append(cur)
                cur = ""
            out.append(l[:size])
            l = l[size:]
        if len(cur) + len(l) + 1 > size:
            out.append(cur)
            cur = ""
        cur += l + "\n"
    if cur:
        out.append(cur)
    return out

c = lambda v: json.dumps(v, separators=(",", ":"), sort_keys=True)
if part == 0:
    head = [f"sha256 {hashlib.sha256(raw).hexdigest()} {len(raw)} bytes",
            f"openapi {doc.get('openapi')} info {c(doc.get('info'))}",
            f"servers {c(doc.get('servers'))} security {c(doc.get('security'))}",
            f"top-level keys {sorted(doc)} component kinds {sorted(doc.get('components', {}))}"]
    lines = []
    for path, item in doc.get("paths", {}).items():
        for method, op in item.items():
            if not isinstance(op, dict) or method == "parameters":
                lines.append(f"{path} {method} {c(op)}")
                continue
            lines.append(f"{method.upper()} {path} {op.get('operationId')}: params {c(op.get('parameters'))} body {c(op.get('requestBody'))} responses {c(op.get('responses'))}")
    for i, t in enumerate(chunks(head + lines)[:10]):
        notice(f"Operations {i}", t)
else:
    comp = doc.get("components", {})
    lines = [f"{kind}.{name} {c(v)}" for kind in sorted(comp) for name, v in comp[kind].items()]
    parts = chunks(lines)
    for i, t in enumerate(parts[(part - 1) * 10: part * 10]):
        notice(f"Components {(part - 1) * 10 + i} of {len(parts)}", t)
