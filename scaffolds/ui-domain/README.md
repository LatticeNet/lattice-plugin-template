# Type 1 Scaffold: UI-Domain (`kind: "ui-domain"`)

A Type 1 `ui-domain` plugin packages static sandbox UI assets without any
subprocess binary. Core domains serve 100% of its interfaces (`backing: "core"`),
so installing or removing the plugin never spawns a worker process, never opens
an additional OS privilege boundary, and never disrupts core fleet operations.

## Manifest Invariants

- `schema`: `"lattice.plugin.manifest.v3"`
- `kind`: `"ui-domain"`
- `runtime.protocol`: `"none"` and `runtime.entrypoints`: `{}` (no Linux binary)
- `ui_runtime`: required (`mode: "sandbox"`, `entrypoint: "ui/index.html"`,
  `bridge_version: "1"`)
- `interfaces`: every interface must declare `backing: "core"`
- `provides_drivers`: empty

## Slot Contributions

`manifest.json` demonstrates three standard dashboard slot anchors:

- `node.network`: mounts a network posture panel inside a node detail view.
- `node.security`: mounts a security rule summary inside a node security tab.
- `overview.card`: mounts a compact summary card on the fleet overview surface.

Each slot entry references a declared sandbox view route and the scopes required
for the host to render it.

## Graceful Plugged / Unplugged Contract

A Type 1 UI-domain plugin must behave cleanly across both states:

1. **Unplugged (plugin disabled or uninstalled):** Core domains keep running and
   serving API and CLI workflows. Core pages render their own baseline views and
   hide slot placeholders when no plugin registers a slot contribution.
2. **Plugged (plugin enabled):** The dashboard injects the plugin's sandboxed
   iframe into the declared nav and slot routes. The UI inspects
   `hostInit.interfaces` from the `@latticenet/plugin-bridge` handshake before
   enabling actions, and degrades cleanly to read-only or unavailable notices if
   the operator session lacks a scope or a core method is not exposed.
3. **Unmounted / disposed:** On `dispose` from the host or route unload, the UI
   cancels in-flight bridge calls and releases `ResizeObserver` and theme
   subscriptions without storing state in browser storage.
