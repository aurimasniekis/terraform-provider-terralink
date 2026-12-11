#!/usr/bin/env python3
"""Checks gateway.py's canonical form and digest against the shared vectors.

    python3 -I test_canonical.py [path/to/canonical-vectors.json]

The vectors (docs/public/schemas/canonical-vectors.json) were written by
hand from RFC 8785 and ADR 0013; the Go SDK is tested against the same file.
"""

import importlib.util
import json
import os
import sys

here = os.path.dirname(os.path.abspath(__file__))
sys.dont_write_bytecode = True  # do not leave __pycache__ next to the example
spec = importlib.util.spec_from_file_location("gateway", os.path.join(here, "gateway.py"))
gateway = importlib.util.module_from_spec(spec)
spec.loader.exec_module(gateway)

path = sys.argv[1] if len(sys.argv) > 1 else os.path.join(here, "..", "..", "docs", "public", "schemas", "canonical-vectors.json")
with open(path, encoding="utf-8") as f:
    vectors = json.load(f)["vectors"]

failures = 0
for v in vectors:
    try:
        doc = gateway.parse_document(v["input"].encode("utf-8"))
        got = gateway.canonical(doc)
        if "error" in v:
            problem = "accepted, want an error containing %r" % v["error"]
        elif got != v["canonical"]:
            problem = "canonical %r, want %r" % (got, v["canonical"])
        elif gateway.canonical(gateway.contract_form(doc)) != v.get("contract", v["canonical"]):
            problem = "contract form %r, want %r" % (gateway.canonical(gateway.contract_form(doc)), v.get("contract", v["canonical"]))
        elif gateway.digest(doc) != v["digest"]:
            problem = "digest %s, want %s" % (gateway.digest(doc), v["digest"])
        else:
            problem = None
    except gateway.CanonicalError as e:
        problem = None if v.get("error", "\0") in str(e) else "rejected: %s" % e
    print("%s %s%s" % ("FAIL" if problem else "ok  ", v["name"], ": " + problem if problem else ""))
    failures += bool(problem)

print("%d vectors, %d failed" % (len(vectors), failures))
sys.exit(1 if failures or not vectors else 0)
