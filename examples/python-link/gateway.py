#!/usr/bin/env python3
"""Foo Link over TerraLink protocol v1, in one standard-library Python file.

This is a reference, not production code: widgets live in memory and are
lost when the process stops, and the tokens are static. It exists to show
that a Link is plain HTTP+JSON that any language can serve.

    FOO_API_TOKEN=dev-token python3 gateway.py --addr 127.0.0.1:8080

  FOO_API_TOKEN     required bearer token for lifecycle operations
  FOO_SCHEMA_TOKEN  optional bearer token for discovery and schema endpoints
                    (public if unset)
  FOO_SCHEMA_FILE   definition document (default: ../foo-link/schemas/foo.schema.json)

The normative protocol is docs/reference/protocol.md; the digest rules are
docs/reference/canonical-json.md. Requires Python 3.9+.
"""

import argparse
import hashlib
import hmac
import json
import os
import secrets
import sys
import threading
from datetime import datetime, timezone
from decimal import Decimal
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PROTOCOL = "1"
MAX_BODY = 16 << 20

# ---------------------------------------------------------------------------
# 1. Contract digest: sha256 over the canonical form (RFC 8785 subset) of
#    the document without its documentation members (contract_form)
# ---------------------------------------------------------------------------

MAX_DOC, MAX_DEPTH, MAX_SAFE = 4 << 20, 64, 2**53 - 1


class CanonicalError(ValueError):
    pass


def _members(pairs):  # object_pairs_hook: keys arrive already unescaped
    obj = {}
    for k, v in pairs:
        if k in obj:
            raise CanonicalError("duplicate object key %r" % k)
        obj[k] = v
    return obj


def _integer(text):
    n = int(text)  # "-0" becomes 0, as the canonical form requires
    if abs(n) > MAX_SAFE:
        _not_integer(text)
    return n


def _not_integer(text):
    raise CanonicalError("number %s is not an integer in [-(2^53-1), 2^53-1]" % text)


def _check_tree(v, depth):
    if depth > MAX_DEPTH:  # the top-level value is depth 0, as in the Go SDK
        raise CanonicalError("JSON nesting deeper than %d levels" % MAX_DEPTH)
    if isinstance(v, dict):
        for k, x in v.items():
            _check_tree(k, depth + 1)  # keys may hold lone surrogates too
            _check_tree(x, depth + 1)
    elif isinstance(v, list):
        for x in v:
            _check_tree(x, depth + 1)
    elif isinstance(v, str) and any("\ud800" <= c <= "\udfff" for c in v):
        # json.loads decodes "\ud83d\ude00" to one code point, so any
        # surrogate left in a string came from an unpaired escape.
        raise CanonicalError("string contains an unpaired UTF-16 surrogate")


def parse_document(data):
    """Decode a document, enforcing the accepted-input rules."""
    if len(data) > MAX_DOC:
        raise CanonicalError("document is larger than %d bytes" % MAX_DOC)
    try:
        text = data.decode("utf-8")
        doc = json.loads(text, object_pairs_hook=_members, parse_int=_integer,
                         parse_float=_not_integer, parse_constant=_not_integer)
    except UnicodeDecodeError:
        raise CanonicalError("document is not valid UTF-8")
    except json.JSONDecodeError as e:
        raise CanonicalError("unexpected data after the top-level JSON value"
                             if e.msg == "Extra data" else "invalid JSON: %s" % e)
    _check_tree(doc, 0)
    return doc


def canonical(v):
    """Canonical text; its UTF-8 bytes are hashed. Members sort by UTF-16
    code units (big-endian UTF-16 bytes compare the same way). json.dumps with ensure_ascii=False escapes
    exactly what the spec escapes: '"', '\\', \\b \\t \\n \\f \\r and other
    controls below U+0020 as lowercase \\u00xx; '/', U+007F and U+2028 stay
    literal."""
    if isinstance(v, dict):
        keys = sorted(v, key=lambda k: k.encode("utf-16-be"))
        return "{" + ",".join(canonical(k) + ":" + canonical(v[k]) for k in keys) + "}"
    if isinstance(v, list):
        return "[" + ",".join(canonical(x) for x in v) + "]"
    return json.dumps(v, ensure_ascii=False)  # str, int, True/False/None


LINK_DOCS = ("name", "summary", "description_md", "homepage", "support", "auth_notes_md", "runtime_hint")
TYPE_DOCS = ("docs", "deprecation")
ATTRIBUTE_DOCS = ("description", "description_md", "example", "deprecation")


def _drop(obj, names):
    return {k: v for k, v in obj.items() if k not in names} if isinstance(obj, dict) else obj


def _attributes(attrs):
    if not isinstance(attrs, dict):
        return attrs
    out = {}
    for name, a in attrs.items():
        a = _drop(a, ATTRIBUTE_DOCS)
        if isinstance(a, dict):
            if "validators" in a:
                a["validators"] = _drop(a["validators"], ("one_of_docs",))
            if "attributes" in a:
                a["attributes"] = _attributes(a["attributes"])
        out[name] = a
    return out


def contract_form(doc):
    """The document without its documentation members, removed by position
    (an attribute named "description" stays). See ADR 0013."""
    if not isinstance(doc, dict):
        return doc
    doc = dict(doc)
    if "link" in doc:
        doc["link"] = _drop(doc["link"], LINK_DOCS)
    for key in ("resources", "data_sources"):
        if not isinstance(doc.get(key), dict):
            continue
        types = {}
        for tid, t in doc[key].items():
            t = _drop(t, TYPE_DOCS)
            if isinstance(t, dict):
                if "identity" in t:
                    t["identity"] = _drop(t["identity"], ("import_id_description",))
                if "removed" in t:
                    t["removed"] = _drop(t["removed"], ("message", "since"))
                if "attributes" in t:
                    t["attributes"] = _attributes(t["attributes"])
            types[tid] = t
        doc[key] = types
    return doc


def digest(doc):
    return "sha256:" + hashlib.sha256(canonical(contract_form(doc)).encode("utf-8")).hexdigest()


# ---------------------------------------------------------------------------
# 2. Errors and request decoding
# ---------------------------------------------------------------------------

STATUS = {"not_found": 404, "conflict": 409, "incompatible_contract": 409,
          "invalid_argument": 400, "unauthenticated": 401, "permission_denied": 403,
          "rate_limited": 429, "unavailable": 503, "unsupported": 501, "internal": 500}


class ProtocolError(Exception):
    """Becomes the error envelope {"diagnostics": [...]} with a non-2xx status."""

    def __init__(self, code, summary, detail="", path="", status=None, headers=None):
        super().__init__(summary)
        self.status, self.headers = status or STATUS[code], headers or {}
        diag = {"severity": "error", "code": code, "summary": summary}
        if detail:
            diag["detail"] = detail
        if path:
            diag["path"] = path  # a JSON Pointer; Terraform attaches it to the attribute
        self.body = {"diagnostics": [diag]}


def invalid(detail, summary="Malformed protocol request", path=""):
    return ProtocolError("invalid_argument", summary, detail, path)


# Envelope fields per request kind. Gateways must reject unknown fields (400).
STR, STRS, RAW = "string", "list of strings", "any JSON"
CONTRACT = {"link": STR, "version": STR, "digest": STR}
HANDSHAKE = {"protocol": STR, "contract": CONTRACT, "capabilities": STRS}
RESOURCE = {"protocol": STR, "contract": CONTRACT, "request_id": STR, "idempotency_key": STR,
            "deadline": STR, "config": RAW, "prior": RAW, "planned": RAW, "unknown_paths": STRS,
            "private": RAW, "import_id": STR, "operation_id": STR, "operation": STR}
DATA_SOURCE = {"protocol": STR, "contract": CONTRACT, "request_id": STR, "deadline": STR,
               "config": RAW, "unknown_paths": STRS}


def check_fields(obj, fields, where="request"):
    if not isinstance(obj, dict):
        raise invalid("%s must be a JSON object" % where)
    for name, value in obj.items():
        kind = fields.get(name)
        if kind is None:
            raise invalid('%s: unknown field "%s"' % (where, name))
        if value is None or kind == RAW:
            continue
        if isinstance(kind, dict):
            check_fields(value, kind, name)
        elif kind == STR and not isinstance(value, str):
            raise invalid("%s: field %s must be a string" % (where, name))
        elif kind == STRS and not (isinstance(value, list) and all(isinstance(x, str) for x in value)):
            raise invalid("%s: field %s must be a list of strings" % (where, name))
    return obj


def decode_body(body, fields):
    try:
        # Numbers must decode without loss: Decimal keeps "number" attributes
        # exact (Foo has none). NaN and Infinity are not JSON.
        obj = json.loads(body.decode("utf-8"), parse_float=Decimal, parse_constant=_not_integer)
    except ValueError as e:  # includes UnicodeDecodeError and JSONDecodeError
        raise invalid(str(e))
    return check_fields(obj, fields)


# Values follow the Link's schema. Requests may carry null anywhere (unknown
# values travel as null), so attribute names and types are checked, not
# validators; the provider enforces those before calling.
SCALAR = {"string": lambda v: isinstance(v, str), "bool": lambda v: isinstance(v, bool),
          "int64": lambda v: type(v) is int and -2**63 <= v < 2**63,
          "number": lambda v: type(v) in (int, Decimal)}


def mismatch(detail):
    return invalid(detail, "Request does not match the contract")


def check_object(attrs, obj, path=""):
    """Check a config/planned/prior object (null is allowed) against attributes."""
    if obj is None:
        return {}
    if not isinstance(obj, dict):
        raise mismatch("%s: expected an object" % (path or "/"))
    for name, v in obj.items():
        if name not in attrs:
            raise mismatch("%s/%s: attribute is not defined in the schema" % (path, name))
        check_value(attrs[name], v, path + "/" + name)
    return obj


def check_value(spec, v, path):
    t = spec["type"]
    if v is None:
        return
    if t == "nested":  # a block: one object of attributes, or a list/set/map of them
        block = {"type": "block", "attributes": spec["attributes"]}
        nesting = spec.get("nesting", "single")
        check_value(block if nesting == "single" else {"type": nesting, "element": block}, v, path)
    elif t == "block":
        check_object(spec["attributes"], v, path)
    elif t in SCALAR:
        if not SCALAR[t](v):
            raise mismatch("%s: expected %s" % (path, t))
    elif t in ("list", "set"):
        if not isinstance(v, list):
            raise mismatch("%s: expected an array" % path)
        for i, e in enumerate(v):
            check_value(spec["element"], e, "%s/%d" % (path, i))
    elif t in ("map", "object"):
        if not isinstance(v, dict):
            raise mismatch("%s: expected an object" % path)
        for k, e in v.items():
            if t == "object" and k not in spec["fields"]:
                raise mismatch("%s/%s: unknown object field" % (path, k))
            check_value(spec["element"] if t == "map" else spec["fields"][k], e, path + "/" + k)
    else:
        raise mismatch("%s: unsupported type %r" % (path, t))


# ---------------------------------------------------------------------------
# 3. Foo Link: the service's own logic (mirrors examples/foo-link/foolink)
# ---------------------------------------------------------------------------

widgets, lock = {}, threading.Lock()


def widget_create(planned):
    with lock:
        for w in widgets.values():
            if w["name"] == planned.get("name") and w["region"] == planned.get("region"):
                raise invalid('A widget named "%s" already exists in %s (id %s). Import it instead of '
                              "creating a duplicate." % (w["name"], w["region"], w["id"]),
                              "Widget name already in use", "/name")
        # Return every attribute. Known planned values come back unchanged;
        # only the unknown ones (id, created_at, token) are filled in here.
        w = {"id": "wdg-" + secrets.token_hex(6), "name": planned.get("name"),
             "region": planned.get("region"), "size": planned.get("size"), "tags": planned.get("tags"),
             "created_at": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
             "token": secrets.token_hex(16)}
        widgets[w["id"]] = w
        return w


def widget_get(wid):
    with lock:
        if wid not in widgets:
            raise ProtocolError("not_found", "widget %s does not exist" % wid)
        return dict(widgets[wid])


def widget_update(prior, planned):
    with lock:
        w = widgets.get(prior.get("id"))
        if w is None:
            raise ProtocolError("not_found", "widget %s does not exist" % prior.get("id"))
        # region is replace_on_change, so Terraform never sends an update for it.
        w.update(name=planned.get("name"), size=planned.get("size"), tags=planned.get("tags"))
        return dict(w)


def resource_widget(op, req, config, planned, prior):
    if op == "create":
        return {"state": widget_create(planned)}
    if op == "read":  # after an import by identity, prior holds only the id
        return {"state": widget_get(prior.get("id"))}
    if op == "update":
        return {"state": widget_update(prior, planned)}
    if op == "delete":
        with lock:
            widgets.pop(prior.get("id"), None)  # deleting a missing widget succeeds
        return {}
    if op == "import":
        if not (req.get("import_id") or "").strip():
            raise invalid("Provide the identifier of the instance to import.", "Import ID is empty")
        return {"state": widget_get(req["import_id"])}
    raise ProtocolError("unsupported", 'resource type "widget" does not support %s' % op)


def data_source_widget(config):
    wid = config.get("id")
    with lock:
        w = widgets.get(wid)
    if w is None:
        raise invalid('No widget has id "%s".' % wid, "Widget not found", "/id")
    return {"state": {k: w[k] for k in ("id", "name", "region", "size", "tags", "created_at")}}


RESOURCES = {"widget": resource_widget}
DATA_SOURCES = {"widget": data_source_widget}

# ---------------------------------------------------------------------------
# 4. HTTP: routing, contract checks and the service's auth middleware
# ---------------------------------------------------------------------------

BASE = "/terralink/v1/links/"
RESOURCE_OPS = ("create", "read", "update", "delete", "import", "poll", "lookup")


class Gateway:
    def __init__(self, path, api_token, schema_token):
        with open(path, "rb") as f:
            self.raw = f.read()
        self.doc = parse_document(self.raw)
        self.digest = digest(self.doc)
        link = self.doc["link"]
        self.contract = {"link": link["id"], "version": link["version"], "digest": self.digest}
        self.api_token, self.schema_token = api_token, schema_token

    def select_contract(self, req):
        """The provider never adopts another contract: it names one, we serve it or say 409."""
        c = req.get("contract") or {}
        if req.get("protocol") != PROTOCOL:
            raise ProtocolError("incompatible_contract", "Unsupported protocol version %r" % req.get("protocol"),
                                "This gateway speaks protocol version %s." % PROTOCOL)
        if c.get("link") != self.contract["link"] or c.get("digest") != self.digest:
            raise ProtocolError("incompatible_contract",
                                'Link "%s" contract %s is not served by this gateway' % (self.contract["link"], c.get("digest")),
                                "Served contracts: %s (%s)." % (self.contract["version"], self.digest))

    def route(self, method, path, body):
        """Returns (status, JSON body, extra headers) or raises ProtocolError."""
        def want(m):
            if method != m:
                raise ProtocolError("unsupported", "Method not allowed", "Use %s." % m, status=405, headers={"Allow": m})

        if path == "/.well-known/terralink":
            want("GET")
            link = {"name": self.doc["link"]["name"],
                    "contracts": [{"version": self.contract["version"], "digest": self.digest}]}
            return 200, {"protocols": [PROTOCOL], "links": {self.contract["link"]: link}}, {}
        if not path.startswith(BASE):
            raise ProtocolError("unsupported", "Not a TerraLink route", "no route for " + path, status=404)
        parts = path[len(BASE):].split("/")
        if parts[0] != self.contract["link"]:
            raise ProtocolError("unsupported", 'Link "%s" is not served by this gateway' % parts[0], status=404)

        if parts[1:] == ["schema"] or parts[1:2] == ["schemas"] and len(parts) == 3:
            want("GET")
            if len(parts) == 3 and parts[2] != self.digest:
                raise ProtocolError("not_found", "No schema with digest " + parts[2])
            # Serve the file's own bytes: the digest is over its canonical form.
            return 200, self.raw, {"Terralink-Contract": self.digest, "ETag": '"%s"' % self.digest}
        if parts[1:] == ["handshake"]:
            want("POST")
            self.select_contract(decode_body(body, HANDSHAKE))
            return 200, {"protocol": PROTOCOL, "contract": self.contract}, {}
        if len(parts) == 4 and parts[1] == "resources" and parts[3] in RESOURCE_OPS:
            want("POST")
            req = decode_body(body, RESOURCE)
            self.select_contract(req)  # (this reference ignores "deadline")
            handler, rdef = RESOURCES.get(parts[2]), self.doc.get("resources", {}).get(parts[2])
            if handler is None or rdef is None:
                raise ProtocolError("unsupported", 'resource type "%s" is not served' % parts[2])
            if parts[3] == "update" and not rdef["lifecycle"].get("update"):
                raise ProtocolError("unsupported", 'resource type "%s" does not support in-place update' % parts[2])
            attrs = rdef["attributes"]
            config, planned, prior = (check_object(attrs, req.get(k), "") for k in ("config", "planned", "prior"))
            return 200, handler(parts[3], req, config, planned, prior), {}
        if len(parts) == 4 and parts[1] == "data-sources" and parts[3] == "read":
            want("POST")
            req = decode_body(body, DATA_SOURCE)
            self.select_contract(req)
            handler, ddef = DATA_SOURCES.get(parts[2]), self.doc.get("data_sources", {}).get(parts[2])
            if handler is None or ddef is None:
                raise ProtocolError("unsupported", 'data source "%s" is not served' % parts[2])
            return 200, handler(check_object(ddef["attributes"], req.get("config"))), {}
        raise ProtocolError("unsupported", "Not a TerraLink route", "no route for " + path, status=404)

    def authorized(self, method, path, header):
        """Authentication is the service's business, not the protocol's."""
        is_schema = method == "GET" and (path.endswith("/schema") or "/schemas/" in path
                                         or path == "/.well-known/terralink")
        want = self.schema_token if is_schema else self.api_token
        got = header[len("Bearer "):] if (header or "").startswith("Bearer ") else None
        return not want or (got is not None and hmac.compare_digest(got.encode(), want.encode()))


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    gateway = None  # set in main()

    def handle_any(self):
        length = int(self.headers.get("Content-Length") or 0)
        path = self.path.split("?", 1)[0]
        headers = {}
        try:
            if length > MAX_BODY:
                self.close_connection = True
                raise ProtocolError("invalid_argument", "Request body too large", status=413)
            body = self.rfile.read(length)
            if not self.gateway.authorized(self.command, path, self.headers.get("Authorization")):
                raise ProtocolError("unauthenticated", "Missing or invalid bearer token")
            status, payload, headers = self.gateway.route(self.command, path, body)
        except ProtocolError as e:
            status, payload, headers = e.status, e.body, e.headers
        except Exception as e:  # never leak internals to Terraform users
            self.log_error("internal error: %r", e)
            status, payload = 500, ProtocolError("internal", "Internal error in Link gateway").body
        out = payload if isinstance(payload, bytes) else json.dumps(payload).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Cache-Control", "no-store")
        self.send_header("Content-Length", str(len(out)))
        # Echo the correlation ID so provider and gateway logs line up.
        self.send_header("X-Request-Id", self.headers.get("X-Request-Id") or secrets.token_hex(12))
        for k, v in headers.items():
            self.send_header(k, v)
        self.end_headers()
        self.wfile.write(out)

    do_GET = do_POST = do_PUT = do_PATCH = do_DELETE = handle_any


def main():
    here = os.path.dirname(os.path.abspath(__file__))
    default_schema = os.path.join(here, "..", "foo-link", "schemas", "foo.schema.json")
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--addr", default="127.0.0.1:8080", help="listen address host:port (port 0 picks one)")
    ap.add_argument("--schema", default=os.environ.get("FOO_SCHEMA_FILE", default_schema), help="definition document")
    args = ap.parse_args()
    api_token = os.environ.get("FOO_API_TOKEN")
    if not api_token:
        sys.exit("FOO_API_TOKEN must be set")
    Handler.gateway = Gateway(args.schema, api_token, os.environ.get("FOO_SCHEMA_TOKEN"))
    host, _, port = args.addr.rpartition(":")
    server = ThreadingHTTPServer((host or "127.0.0.1", int(port)), Handler)
    c = Handler.gateway.contract
    print("serving %s %s (%s) on http://%s:%d" % (c["link"], c["version"], c["digest"], *server.server_address[:2]),
          flush=True)
    server.serve_forever()


if __name__ == "__main__":
    main()
