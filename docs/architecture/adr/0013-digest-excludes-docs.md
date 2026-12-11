# ADR 0013: The contract digest excludes documentation

**Status:** Accepted. Amends [ADR 0007](./0007-canonical-digest.md).

## Context

In v0.1.0 the contract digest is the SHA-256 of the canonical form of the **whole** definition, documentation included. A pilot service found the consequence: fixing a typo in a description is a new contract. Every pinned project must re-pin, or the gateway must keep serving the old contract next to the new one, for a change that cannot affect a plan, a state or a request.

The digest has three jobs, and none of them involves documentation:

- **Pins** (`digest = "sha256:…"` in `terralink.hcl`) guarantee that the provider builds the reviewed resource types.
- **`terralink_contract`** and the request `contract` field guarantee that plan, apply and the gateway use the same types and semantics.
- **Gateway routing**: a gateway serving several contracts picks one by digest.

The gateway never reads documentation, and Terraform uses it only for hover text, `providers schema`, deprecation warnings and generated pages.

v0.1.0 compatibility is not a constraint: no project depends on its digests yet. The first plan for the next release kept documentation in the digest only to avoid changing existing digests.

## Decision

The digest is computed over the **contract form** of the document: the document with its documentation members removed. The canonical form of the whole document is unchanged and is still what sources serve and caches store.

```text
digest = "sha256:" + lowercase_hex( SHA-256( canonical_bytes( contract_form(document) ) ) )
```

`contract_form` removes these members wherever they are present, and nothing else:

| Location | Removed members |
|---|---|
| `link` | `name`, `summary`, `description_md` |
| `resources.<type>` and `data_sources.<type>` | `docs`, `deprecation` |
| `resources.<type>.identity` | `import_id_description` |
| `resources.<type>.removed` | `message`, `since` |
| every attribute, at any nesting depth (`….attributes.<name>`) | `description`, `description_md`, `example`, `deprecation` |
| every attribute's `validators` | `one_of_docs` |

The rule is positional: an attribute *named* `description` is kept, only the member `description` of an attribute object is removed. Empty objects left behind (for example `removed: {}`) stay, so the presence of a tombstone still counts. `link.id`, `link.version`, `protocol`, types, flags, validators, defaults, identity, lifecycle, migrations and the presence of `removed` are all part of the contract.

`link.homepage`, `link.support`, `link.auth_notes_md` and `link.runtime_hint` stay in the contract even though they are prose or links. They steer which endpoint a user configures and which credential flow they follow, so a source that could change them under a pin could redirect users to a hostile endpoint or credential flow. A change to them is a new contract, and users review it. Only text that cannot steer a user's configuration (`name`, `summary`, `description_md`, and the per-type and per-attribute documentation) is excluded.

`link.version` stays in the contract: it names the contract, and a docs-only change does not need a new version. `terralink diff` stops asking for a version bump when only documentation changed.

## Alternatives considered

- **Keep documentation in the digest** (v0.1.0). Users review exactly the text they pin, but every typo fix strands pinned projects or forces gateways to serve near-identical contracts side by side. The protection is weak in practice: the committed `.terralink.cache` already shows documentation changes in review when a project refreshes.
- **A second, additive "behaviour digest"** next to the full one. It keeps old digests valid, but doubles what pins, caches, the handshake and gateway routing must understand. Only worth it if existing digests had to stay valid, and they do not.
- **A new format version (`terralink.schema/v2`).** Unnecessary: nothing depends on v0.1.0 digests, and the format itself does not change.

## Consequences

- A documentation-only change keeps the digest. Gateways deploy it without serving a second contract; pinned projects keep working and receive the new text when their cache entry is refreshed (`TERRALINK_REFRESH`), or immediately for file sources.
- Every v0.1.0 digest changes once, including the published examples and pins in the docs. The canonical vectors keep their inputs and canonical forms; vectors whose input has documentation members gain a `contract` field with the canonical contract form, and their digest is over that form. Implementations in other languages must implement `contract_form` (the Python example does).
- A digest pin no longer guarantees documentation text. A source that serves a pinned definition can change descriptions, examples and deprecation messages without breaking the pin. These texts cannot change what Terraform plans or what the gateway does, and the link members that guide configuration (`runtime_hint`, `auth_notes_md`, `homepage`, `support`) are not among them. They are visible in the committed `.terralink.cache` and in `terralink diff`; the threat model records the change.
- Two documents with the same digest can differ in documentation. The cache stores the document it fetched, a gateway serves one document per digest, and registering two definitions with the same digest in one gateway is still an error.
- "The digest algorithm never changes within v1" holds from this release on.
