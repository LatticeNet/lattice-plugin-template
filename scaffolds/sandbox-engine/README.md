# Type 2 Scaffold: Sandbox-Engine (`kind: "sandbox-engine"`)

A Type 2 `sandbox-engine` plugin ships a compiled Go worker binary alongside its
sandboxed UI for untrusted parsing, transformation, or protocol rendering (for
example, Sub-Store subscription compilation).

## Manifest Invariants

- `schema`: `"lattice.plugin.manifest.v3"`
- `kind`: `"sandbox-engine"`
- `runtime.protocol`: `"stdio-json-v2"` (persistent pooled worker) with explicit
  `linux/amd64` and `linux/arm64` entrypoints under `bin/`
- `interfaces`: at least one `backing: "runtime"` interface, with signed
  per-method `budget` blocks (`timeout_ms`, `stdout_bytes`, `stderr_bytes`,
  `host_calls`, and optional `http_response_bytes`)
- `provides_drivers`: empty (reserve driver registration for Type 3 connectors)

## Isolation And Runtime Rules

The reference implementation in `system-go/` enforces the Type 2 boundary:

- **Isolated UID + Landlock:** The server runs each plugin under its own
  unprivileged numeric UID with cleared supplementary groups and an empty
  capability set, paired with Landlock filesystem confinement. The runtime makes
  zero assumptions about a writable working directory, `/tmp`, `/etc`, or host
  sockets.
- **stdio-json-v1 / v2 support:** When `LATTICE_RUNTIME_PROTOCOL=stdio-json-v2`
  and a canonical positive `LATTICE_RUNTIME_GENERATION` are set, the process
  serves correlated pooled invocations via `Runtime.ServeV2`. Without those
  variables (or with `stdio-json-v1`), it falls back cleanly to one-shot
  `Runtime.Serve`. Unknown protocol values or invalid generations fail closed.
- **Per-invocation isolation:** Pooled workers allocate fresh per-invocation
  state and expire the scoped `HostClient` and `InvocationStderr` stream after
  every request so no handle or diagnostic leaks between callers.
- **Memory and timeout awareness:** The binary applies a soft `GOMEMLIMIT` floor
  (`debug.SetMemoryLimit`) when the host has not configured one, caps request
  and plan sizes, and checks `ctx.Err()` before and after host calls.
