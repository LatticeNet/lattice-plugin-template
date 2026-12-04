# Lattice v3 Plugin Taxonomy and Scaffold Starter Kit

`lattice-plugin-template` is the canonical starter kit and reference repository
for building Lattice plugins under the v3 three-kind taxonomy
(`lattice.plugin.manifest.v3`) while preserving compatibility with existing
Bundle v2 packaging and bridge contracts.

It enforces four boundaries that production plugins must keep explicit:

- Ownership: the manifest, optional compiled runtime, and static UI are packaged
  together and bound to a single SHA-256 digest and Ed25519 signature chain.
- Isolation: the UI runs inside a sandboxed iframe over the
  `@latticenet/plugin-bridge` nonce handshake, and compiled workers run under a
  per-plugin unprivileged UID with cleared supplementary groups, empty Linux
  capabilities, and Landlock filesystem confinement.
- Determinism: `tools/pluginpack` produces byte-identical `tar.gz` bundles
  regardless of filesystem timestamps or host UID/GID values.
- Two-tier signing discipline: release trust flows from an offline Ed25519 Root
  Key to a rotatable, scope-limited `SigningCertificate` Subkey. Unsigned
  manifests never load, including in local development.

## The Three-Kind Plugin Taxonomy (v3)

Every v3 plugin (`schema: "lattice.plugin.manifest.v3"`) declares exactly one
canonical `kind` in `manifest.json`. Ready-to-copy templates live under
`scaffolds/` and are validated by `system-go/taxonomy_test.go`.

| Kind | Scaffold | Runtime protocol | Interface backing | Driver registration | Typical use |
| --- | --- | --- | --- | --- | --- |
| `ui-domain` (Type 1) | `scaffolds/ui-domain/manifest.json` | `none` (no binary) | 100% `core` | none | Console extensions over core domains (firewall, VPN, posture) |
| `sandbox-engine` (Type 2) | `scaffolds/sandbox-engine/manifest.json` | `stdio-json-v2` | `runtime` (+ optional `core`) | none | Untrusted parsers, renderers, compilers (Sub-Store) |
| `connector` (Type 3) | `scaffolds/connector/manifest.json` | `stdio-json-v2` | `runtime` | `provides_drivers` required | External cloud, Tailscale, provider NAT sync, IoT gateways |

### Type 1: UI-Domain (`kind: "ui-domain"`)

A Type 1 plugin ships only static sandbox UI assets. Every interface it calls is
backed by core domains (`backing: "core"`), so `runtime` is set to
`{"protocol": "none", "entrypoints": {}}` and the bundle carries no Linux
binary.

Key contract points (see `scaffolds/ui-domain/manifest.json` and
`scaffolds/ui-domain/README.md`):

- `ui.slots` attaches scoped panels directly to core console surfaces such as
  `node.network`, `node.security`, and `overview.card`, each bound to a declared
  sandbox view route.
- Graceful unplugged/plugged behavior: when the plugin is uninstalled or
  disabled, core domains continue serving API and CLI traffic and core views
  hide the slot cleanly. When plugged in, the UI inspects `hostInit.interfaces`
  before enabling controls and degrades to read-only notices whenever a scope or
  method is absent.

### Type 2: Sandbox-Engine (`kind: "sandbox-engine"`)

A Type 2 plugin packages an isolated Go worker alongside its static UI for
parsing, transforming, or rendering untrusted data.

Key contract points (see `scaffolds/sandbox-engine/manifest.json`,
`scaffolds/sandbox-engine/README.md`, and `system-go/`):

- `runtime.protocol` is `"stdio-json-v2"` with explicit `linux/amd64` and
  `linux/arm64` binaries under `bin/`.
- Every runtime-backed method declares a signed `budget` (`timeout_ms`,
  `stdout_bytes`, `stderr_bytes`, `host_calls`, and optional
  `http_response_bytes`).
- The worker in `system-go/` supports both `stdio-json-v2` (persistent pooled
  workers selected via `LATTICE_RUNTIME_PROTOCOL=stdio-json-v2` and a canonical
  positive `LATTICE_RUNTIME_GENERATION`) and `stdio-json-v1` (one-shot fallback).
- Workers enforce a default soft memory limit (`debug.SetMemoryLimit` when
  `GOMEMLIMIT` is unset), respect invocation context cancellation and deadlines,
  allocate fresh per-invocation state, and make zero assumptions about writable
  host paths, `/tmp`, or direct sockets.

### Type 3: Connector (`kind: "connector"`)

A Type 3 plugin integrates external cloud providers, overlay networks such as
Tailscale, VPS provider NAT port-forwarding tables, or IoT edge gateways inside
the same isolated-UID + Landlock `stdio-json-v2` worker boundary.

Key contract points (see `scaffolds/connector/manifest.json`,
`scaffolds/connector/fact_batch.example.json`, and
`scaffolds/connector/README.md`):

- Declares `provides_drivers` (for example `provider.nat-sync.example`,
  `overlay.tailscale.example`, `cloud.inventory.example`,
  `iot.edge-gateway.example`).
- Emits standard `lattice.facts.v1` `FactBatch` observations scoped to owning
  nodes (`node:<id>` and `<kind>:<id>/...`), using only closed graph relations,
  registered fact keys, bounded TTLs, and zero raw credentials.
- Separates read-only observation (`observe_facts`, `effect: "read"`),
  deterministic dry-run planning (`plan_nat_sync`, `effect: "plan"`), and
  plan-bound narrow mutations (`apply_approved_plan`, `effect: "write"`). All
  egress and secret reads flow through brokered host RPCs (`http:egress`,
  `secret:read`).

## Bundle Layout

Type 2 (`sandbox-engine`) and Type 3 (`connector`) bundles contain the Linux
runtime binaries and static UI assets:

```text
bin/linux-amd64/plugin
bin/linux-arm64/plugin
ui/index.html
ui/assets/*
```

Type 1 (`ui-domain`) bundles omit `bin/` completely and contain only `ui/`:

```text
ui/index.html
ui/assets/*
```

The root `manifest.json` remains pinned to the signed Bundle v2 reference
artifact so existing CI verification stays green while new plugins start from
`scaffolds/<kind>/manifest.json`.

## Runtime Surface (`system-go/`)

The reference runtime in `system-go/` speaks both `stdio-json-v1` and
`stdio-json-v2` using `github.com/LatticeNet/lattice-sdk/plugin`:

- `describe` returns stable plugin metadata, kind, supported protocols, and
  interface surface.
- `health` reports worker readiness.
- `plan` renders a deterministic dry-run plan from sorted input keys with
  bounded key counts.
- `call` dispatches `example.lattice-plugin/reference` methods (`describe`,
  `plan`, `probe_operator_target`), routing operator target probes through the
  host `http.operator.do` RPC with zero direct sockets and no leaked host error
  details.

## UI Sandbox Rules

The Vue UI in `ui/` is bundled by Vite and ships as static files inside the
artifact. The reference implementation intentionally avoids:

- imports from `lattice-dashboard`
- `fetch`, XHR, cookies, `localStorage`, and `sessionStorage`
- inline scripts or inline styles in built HTML
- external URLs, top navigation, or breakout attempts

The bridge client (`@latticenet/plugin-bridge`):

- reads `lattice_nonce` from the iframe URL fragment
- posts only to `window.parent`
- sends `ready`, `call`, `cancel`, and `resize`
- accepts host `init`, `result`, `error`, `theme`, and `dispose`

## Local Build And Verification

Run Go tests inside each module (including the v3 taxonomy validator):

```bash
(cd system-go && GOTOOLCHAIN=go1.26.11 GOWORK=off go test -race ./...)
(cd tools/pluginpack && GOTOOLCHAIN=go1.26.11 GOWORK=off go test -race ./...)
```

Install UI dependencies and run the required checks:

```bash
cd ui
npm ci
npm test
npm run typecheck
npm run build
npm run verify:build
```

Verify all three scaffold manifests and package a reproducible bundle inside a
pinned Linux container toolchain:

```bash
make test-scaffolds
make reproducible-bundle
```

`pluginpack` normalizes archive paths, rejects unsafe names and symlinks, stamps
tar entries at the Unix epoch, zeros uid/gid, and uses mode `0700` for
directories and runtime binaries (`bin/**/plugin`) with `0600` for other files.
Local Makefile targets write outputs under `.lattice-dev/` so local builds never
overwrite the checked-in `manifest.json`.

## Local Development With A Dev Key

Local development uses a per-developer publisher named `dev.<handle>` and runs
through the same signature verification path as production.

Generate a local seed and trust file:

```bash
make dev-key
```

This writes `.lattice-dev/publisher.seed` and
`.lattice-dev/plugin-trust.local.json`. Both stay inside the gitignored
`.lattice-dev/` directory. Never copy local dev keys into production trust
files, CI jobs, or release workflows.

Build a local bundle and dev-signed manifest:

```bash
make dev-plugin
```

To package a Type 1 UI-only bundle without compiling `system-go/`:

```bash
make dev-ui-bundle
```

If `lattice-server` is checked out beside this repository, override `DEVPLUGIN`
to use the local branch while testing signing changes:

```bash
make DEVPLUGIN='go run ../lattice-server/tools/devplugin' dev-plugin
```

## Two-Tier Signing Flow (v3)

Production releases use the v3 two-tier Ed25519 trust model documented in
`SECURITY.md`:

1. **Offline Root Key** (air-gapped or hardware-backed): signs a time-bounded,
   scope-limited `SigningCertificate` (`key_id`, `publisher`,
   `subkey_public_ed25519`, `allowed_scopes`, `not_before`, `expires_at`,
   `root_signature_ed25519`). The Root Key never touches CI or build hosts.
2. **Scoped Signing Subkey**: signs the release manifest payload (embedding
   `signing_cert`, `bundle.digest_sha256`, `kind`, `runtime`, `interfaces`, and
   `provides_drivers`) against the exact bytes produced by a reproducible Linux
   container build (`make reproducible-bundle`).

When starting a new plugin from one of the `scaffolds/` templates, set your own
plugin `id`, `publisher`, and `version`, replace the zero placeholder
`bundle.digest_sha256` with the real packaged digest, and sign with your
designated subkey or local dev key.
