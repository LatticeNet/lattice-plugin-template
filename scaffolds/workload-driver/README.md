# Custom Distributed Workload Driver & UI Plugin SDK (`LWP v1`)

This scaffold shows how to register a third-party or multi-node distributed
service onto Lattice's **Cloud Services** plane while providing a custom,
opaque-origin-sandboxed management UI via `@latticenet/plugin-bridge/chassis`.

## 1. Runtime & Inspect Contract (`LWP v1`)

Any custom workload (or lightweight sidecar) exposes `GET /__lattice/v1/inspect`
over either a local Unix socket (`/run/lattice-workload/<slug>.sock`) or
loopback (`127.0.0.1:<port>/__lattice/v1/inspect`), returning:

```json
{
  "protocol_version": "lwp.v1",
  "workload_slug": "my-distributed-worker",
  "state": "ready",
  "build_version": "1.0.0",
  "p95_latency_ms": 2.4,
  "upstreams": {
    "wg0:10.66.0.4:5432": "healthy"
  }
}
```

For internal Go services, use `github.com/LatticeNet/lattice-sdk/workload`:

```go
ins := workload.NewInspector(workload.Options{
    Slug:         "my-worker",
    BuildVersion: "1.0.0",
})
http.ListenAndServe("127.0.0.1:8080", ins.Wrap(mux))
```

## 2. UI Plugin Chassis SDK

Build the management lens using `@latticenet/plugin-bridge/chassis` components
(`PcPanel`, `PcPanelHeader`, `PcTable`, `PcQueryBar`, `PcButton`, `PcNotice`) so
typography, dark/light tokens, keyboard navigation, and strict CSP isolation
match the host workbench automatically.
