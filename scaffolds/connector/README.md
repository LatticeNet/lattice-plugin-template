# Type 3 Scaffold: Connector (`kind: "connector"`)

A Type 3 `connector` plugin bridges Lattice to external cloud APIs, overlay
networks (such as Tailscale), VPS provider NAT port tables, or IoT edge
gateways. It runs in the same isolated-UID + Landlock `stdio-json-v2` worker
boundary as a sandbox engine and mediates all outbound calls and credentials
through host RPCs (`http:egress`, `secret:read`).

## Manifest Invariants

- `schema`: `"lattice.plugin.manifest.v3"`
- `kind`: `"connector"`
- `runtime.protocol`: `"stdio-json-v2"` with `linux/amd64` and `linux/arm64`
  entrypoints under `bin/`
- `provides_drivers`: non-empty list of driver identifiers (for example
  `provider.nat-sync.example`, `overlay.tailscale.example`,
  `cloud.inventory.example`, `iot.edge-gateway.example`)
- `interfaces`: runtime-backed methods separating read-only observation
  (`effect: "read"`), deterministic planning (`effect: "plan"`), and plan-bound
  narrow mutations (`effect: "write"`), each with signed `budget` bounds

## Observation Contract (`FactBatch`)

External observations emit the standard `lattice.facts.v1` `FactBatch` envelope
defined in `github.com/LatticeNet/lattice-sdk/model` (see
`fact_batch.example.json`):

- Entity IDs stay scoped to their owning node (`node:<node_id>` or
  `<kind>:<node_id>/<name>`).
- Edges use only the closed graph relation vocabulary (`forwards_to`,
  `runs_on`, `resolves_to`, `billed_by`, and siblings).
- Facts use registered keys with explicit `ttl_sec` ceilings and never carry
  plaintext credentials or tokens (metadata such as scope, expiry, and
  fingerprint only).
- Unchanged snapshots may send `hash_only: true` with empty slices to refresh
  TTLs without re-uploading payloads.

## Plan-Bound Narrow Mutations

Connector mutations follow Lattice's plan-approve-apply doctrine:

1. `observe_facts` pulls current provider state and emits a `FactBatch`.
2. `plan_nat_sync` compares desired `NodeReachability` port mappings against
   observed provider state and returns a deterministic, hash-bound plan diff.
3. `apply_approved_plan` executes only after operator approval of that exact
   plan hash, applying only the scoped provider API call declared in the plan.
