# Canonical form and contract digest

A Link contract is identified by its **digest**:

```
digest = "sha256:" + lowercase_hex( SHA-256( canonical_bytes( contract_form(document) ) ) )
```

The [contract form](#contract-form) is the document without its documentation, so a documentation fix keeps the digest. The canonical bytes follow [RFC 8785](https://www.rfc-editor.org/rfc/rfc8785) (JSON Canonicalization Scheme, JCS), restricted to a subset that every language can reproduce exactly. A gateway, a static file, and an implementation in any language must compute the same digest for the same document. This page is the normative specification.

## Accepted input

A schema document is accepted only if:

1. It is at most 4 MiB, valid UTF-8, and a single JSON value with nothing after it except whitespace.
2. No value is nested inside more than 64 arrays or objects. The top-level value is inside none, so 64 arrays around a number are accepted and 65 are rejected.
3. No object has duplicate member names, compared **after** escapes are decoded (`{"\u0061":1,"a":2}` is a duplicate).
4. No string, including member names, contains an escape for an unpaired UTF-16 surrogate. This is required by I-JSON ([RFC 7493](https://www.rfc-editor.org/rfc/rfc7493)), which RFC 8785 builds on.
5. Every number is an integer written without a fraction or exponent, in the range ±(2^53−1). Write decimals and larger numbers as strings, for example `"default": "0.25"`.

Rule 5 removes the only part of JCS that is hard to implement identically (ECMAScript number serialization). Within this subset, the canonical form equals RFC 8785 output.

## Canonical output

- No whitespace outside strings.
- Object members are sorted by their names as sequences of **UTF-16 code units** (not UTF-8 bytes or code points). For example, `"a"` < `"😀"` (U+D83D U+DE00) < `"\uE000"`.
- Array order is preserved.
- `true`, `false` and `null` are written as is.
- Integers are written in plain decimal: no leading zeros, no plus sign, and `-0` becomes `0`.
- Strings: `"` and `\` are escaped as `\"` and `\\`. U+0008, U+0009, U+000A, U+000C and U+000D become `\b`, `\t`, `\n`, `\f` and `\r`. Other characters below U+0020 become `\u00xx` with lowercase hex. Everything else, including `/`, U+007F and U+2028, is written literally as UTF-8.

## Contract form

The digest covers the contract, not its documentation ([ADR 0013](../architecture/adr/0013-digest-excludes-docs.md)). `contract_form` removes these members wherever they are present, and nothing else:

| Location | Removed members |
|---|---|
| `link` | `name`, `summary`, `description_md`, `homepage`, `support`, `auth_notes_md`, `runtime_hint` |
| `resources.<type>` and `data_sources.<type>` | `docs`, `deprecation` |
| `resources.<type>.identity` | `import_id_description` |
| `resources.<type>.removed` | `message`, `since` |
| every attribute object, at any depth of `attributes` | `description`, `description_md`, `example`, `deprecation` |
| an attribute's `validators` | `one_of_docs` |

Removal is by position: an attribute *named* `description` stays, only the member `description` of an attribute object goes. Objects left empty (for example `"removed": {}`) stay. The canonical form of the whole document is still what sources serve and caches store; in Go, `schema.ContractForm` returns the contract form's canonical bytes.

## Test vectors

[`canonical-vectors.json`](/schemas/canonical-vectors.json) lists inputs with their canonical form, their contract form when it differs, and their digest, plus inputs that must be rejected. The canonical forms were written by hand from RFC 8785, and the digests were computed independently of the Go SDK. The Go SDK is tested against this file.

```json
{ "name": "utf-16 key order",
  "input": "{\"\\ue000\":1,\"\\ud83d\\ude00\":2,\"a\":3}",
  "canonical": "{\"a\":3,\"😀\":2,\"\":1}",
  "digest": "sha256:…" }
```

## JSON Schema

[`terralink.schema.v1.json`](/schemas/terralink.schema.v1.json) (draft 2020-12) describes the structure of a document: fields, types and enums. Use it for editor completion and as a first check in other languages. It does not express every semantic rule, for example which attribute flags may be combined or whether a default matches its type. The Go SDK's `schema.Validate` and the [schema reference](../authoring/schema.md) are authoritative for those. In Go, `schema.JSONSchema()` returns the same file.
