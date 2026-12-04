# Plugin Security

This repository defines the security baseline for Lattice v3 plugins across all
three canonical kinds (`ui-domain`, `sandbox-engine`, and `connector`). Treat it
as the minimum safety bar, not as a shortcut around review.

## Ownership And Two-Tier Signing (v3)

Unsigned v2 and v3 manifests never load, including on a local development
server. `VerifyManifest` enforces publisher trust for every bundle manifest, and
the legacy `AllowUnsignedHostRisk` flag does not relax it.

Lattice v3 separates long-term publisher root trust from day-to-day release
signing through a two-tier Ed25519 chain (`plugin.SigningCertificate` in
`lattice-sdk/plugin`):

1. **Tier 1: Offline Root Key (long-lived, air-gapped)**
   - Held offline by the publisher operator and pinned in the server's trust
     policy (`-plugin-trust`).
   - Never stored on CI runners, build containers, or developer laptops.
   - Used only to issue or rotate a `SigningCertificate` binding:
     - `key_id`: unique subkey identifier for rotation and revocation
     - `publisher`: exact publisher namespace delegated to the subkey
     - `subkey_public_ed25519`: Ed25519 public key of the subkey
     - `allowed_scopes`: narrow scope patterns (for example `["plugin:*"]` or
       `["plugin:example.sandbox-engine"]`)
     - `not_before` and `expires_at`: mandatory validity window
     - `root_signature_ed25519`: offline Root Key signature over the canonical
       certificate payload

2. **Tier 2: Scoped Signing Subkey (rotatable, time-bounded)**
   - Signs the canonical manifest payload for a built artifact, embedding both
     `signing_cert` and `signature_ed25519`.
   - Must match the exact `bundle.digest_sha256` computed over the reproducible
     `tar.gz` archive produced in a pinned Linux container build.
   - Rotating or revoking a compromised subkey invalidates future releases
     without changing the operator's offline Root Key trust anchor.

Local development uses a per-developer `dev.<handle>` publisher key inside
`.lattice-dev/` (`make dev-key` and `make dev-plugin`) so every local load tests
the same verification code path as production. Never commit `.seed`, `.key`,
`.pem`, or `.bin` files.

## Process And Sandbox Isolation

Isolation scales with the plugin kind:

- **Type 1 (`ui-domain`):** Ships no executable binary (`runtime.protocol:
  "none"`, empty `runtime.entrypoints`). All interfaces use `backing: "core"`,
  so no subprocess is ever spawned.
- **Type 2 (`sandbox-engine`) and Type 3 (`connector`):** Run as persistent
  `stdio-json-v2` (or legacy one-shot `stdio-json-v1`) workers under a
  per-plugin unprivileged numeric UID with:
  - cleared supplementary groups (no access to server state, `master.key`,
    audit WAL, or probe sockets)
  - empty Linux capability sets at `execve`
  - Landlock filesystem confinement with zero writable working directory
  - per-method signed `budget` limits (`timeout_ms`, `stdout_bytes`,
    `stderr_bytes`, `host_calls`, `http_response_bytes`)
  - fresh per-invocation state and expired host/stderr handles between pooled
    invocations
  - soft Go memory limit (`GOMEMLIMIT` / `debug.SetMemoryLimit`) and context
    timeout checks

Connector plugins (`kind: "connector"`) must emit observations only as standard
`lattice.facts.v1` `FactBatch` payloads (never embedding raw secrets in fact
values) and must gate any external mutation behind an explicit plan hash
approved by an operator.

## UI Sandbox Rules

- The UI runs in a sandboxed iframe and communicates exclusively through
  `@latticenet/plugin-bridge` using the `lattice_nonce` from `location.hash`.
- Built UI assets must not use `fetch`, XHR, local/session storage, cookies,
  inline scripts, inline styles, external URLs, or top-level navigation.
- Built assets must stay self-contained under `ui/index.html` and `ui/assets/`
  and pass `npm run verify:build`.

## Reproducible Container Builds And Packaging Guarantees

- Official and release artifacts must be built in a pinned Linux container
  (`make reproducible-bundle`, pinned Go and Node.js base images, `CGO_ENABLED=0`,
  `-trimpath`, `-buildvcs=false`) so two independent builds produce identical
  SHA-256 digests before signing.
- `tools/pluginpack` emits deterministic `tar.gz` archives with sorted paths,
  Unix-epoch timestamps, and zeroed UID/GID metadata.
- Directories and runtime binaries (`bin/**/plugin`) use mode `0700`; all other
  files use mode `0600`.
- Unsafe archive paths, symlinks, and non-regular filesystem entries are
  rejected before packaging.

## Review Expectations

- Keep `kind`, `runtime.protocol`, `provides_drivers`, `ui.slots`, and
  `interfaces[].backing` consistent with the v3 taxonomy invariants verified by
  `system-go/taxonomy_test.go`.
- Keep runtime entrypoints limited to manifest-declared Linux binaries under
  `bin/` and avoid adding any dependency on `lattice-dashboard` internals.
- Treat `network:plan`, `http:egress`, `http:operator-target`, `secret:read`,
  and mutating `effect: "write"` methods as reviewed scopes requiring explicit
  signed budgets, unit tests, and signer approval.
