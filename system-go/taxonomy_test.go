package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/LatticeNet/lattice-sdk/model"
	latticeplugin "github.com/LatticeNet/lattice-sdk/plugin"
)

var (
	v3DriverIDRe = regexp.MustCompile(`^[a-z][a-z0-9._-]{1,63}$`)
	v3SlotNameRe = regexp.MustCompile(`^[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)+$`)
	v3PlatformRe = regexp.MustCompile(`^[a-z0-9]+/[a-z0-9][a-z0-9_]*$`)
)

func TestScaffoldManifestsDecodeAndSatisfyV3Taxonomy(t *testing.T) {
	cases := []struct {
		name              string
		path              string
		wantKind          string
		wantProtocol      string
		wantSlots         []string
		wantDriverCount   int
		wantCoreOnly      bool
		wantRuntimeMethod bool
	}{
		{
			name:         "ui-domain",
			path:         "../scaffolds/ui-domain/manifest.json",
			wantKind:     latticeplugin.KindUIDomain,
			wantProtocol: latticeplugin.RuntimeProtocolNone,
			wantSlots:    []string{"node.network", "node.security", "overview.card"},
			wantCoreOnly: true,
		},
		{
			name:              "sandbox-engine",
			path:              "../scaffolds/sandbox-engine/manifest.json",
			wantKind:          latticeplugin.KindSandboxEngine,
			wantProtocol:      latticeplugin.RuntimeProtocolStdioJSONV2,
			wantRuntimeMethod: true,
		},
		{
			name:              "connector",
			path:              "../scaffolds/connector/manifest.json",
			wantKind:          latticeplugin.KindConnector,
			wantProtocol:      latticeplugin.RuntimeProtocolStdioJSONV2,
			wantSlots:         []string{"node.network"},
			wantDriverCount:   4,
			wantRuntimeMethod: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := os.ReadFile(tc.path)
			if err != nil {
				t.Fatalf("read %s: %v", tc.path, err)
			}
			manifest, err := latticeplugin.DecodeManifest(raw)
			if err != nil {
				t.Fatalf("decode %s: %v", tc.path, err)
			}
			if err := validateV3TaxonomyManifest(manifest); err != nil {
				t.Fatalf("validate %s: %v", tc.path, err)
			}
			if manifest.Kind != tc.wantKind {
				t.Fatalf("kind = %q, want %q", manifest.Kind, tc.wantKind)
			}
			if manifest.Runtime == nil || manifest.Runtime.Protocol != tc.wantProtocol {
				t.Fatalf("runtime.protocol = %+v, want %q", manifest.Runtime, tc.wantProtocol)
			}
			if tc.wantDriverCount > 0 && len(manifest.ProvidesDrivers) != tc.wantDriverCount {
				t.Fatalf("provides_drivers = %d, want %d", len(manifest.ProvidesDrivers), tc.wantDriverCount)
			}
			if len(tc.wantSlots) > 0 {
				if manifest.UI == nil {
					t.Fatalf("ui missing; want slots %v", tc.wantSlots)
				}
				gotSlots := make([]string, 0, len(manifest.UI.Slots))
				for _, slot := range manifest.UI.Slots {
					gotSlots = append(gotSlots, slot.Slot)
				}
				for _, want := range tc.wantSlots {
					if !contains(gotSlots, want) {
						t.Fatalf("slots = %v, missing %q", gotSlots, want)
					}
				}
			}
			if tc.wantCoreOnly {
				for _, iface := range manifest.Interfaces {
					if iface.EffectiveBacking() != latticeplugin.BackingCore {
						t.Fatalf("ui-domain interface %q backing = %q, want core", iface.Service, iface.EffectiveBacking())
					}
				}
			}
			if tc.wantRuntimeMethod {
				hasRuntime := false
				for _, iface := range manifest.Interfaces {
					if iface.EffectiveBacking() == latticeplugin.BackingRuntime && len(iface.MethodContracts()) > 0 {
						hasRuntime = true
					}
				}
				if !hasRuntime {
					t.Fatalf("%s must declare at least one runtime-backed interface method", tc.name)
				}
			}
		})
	}
}

func TestRootManifestDecodesCleanlyWithSDK(t *testing.T) {
	raw, err := os.ReadFile("../manifest.json")
	if err != nil {
		t.Fatalf("read root manifest: %v", err)
	}
	manifest, err := latticeplugin.DecodeManifest(raw)
	if err != nil {
		t.Fatalf("decode root manifest: %v", err)
	}
	if manifest.Schema != latticeplugin.ManifestSchemaV2 {
		t.Fatalf("root manifest schema = %q, want %q", manifest.Schema, latticeplugin.ManifestSchemaV2)
	}
	if manifest.ID != pluginID {
		t.Fatalf("root manifest id = %q, want %q", manifest.ID, pluginID)
	}
}

func TestV3TaxonomyValidatorRejectsInvariantViolations(t *testing.T) {
	load := func(name string) latticeplugin.Manifest {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join("..", "scaffolds", name, "manifest.json"))
		if err != nil {
			t.Fatal(err)
		}
		m, err := latticeplugin.DecodeManifest(raw)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}

	t.Run("ui-domain cannot ship subprocess binary", func(t *testing.T) {
		m := load("ui-domain")
		m.Runtime.Protocol = latticeplugin.RuntimeProtocolStdioJSONV2
		m.Runtime.Entrypoints = map[string]string{"linux/amd64": "bin/linux-amd64/plugin"}
		if err := validateV3TaxonomyManifest(m); err == nil {
			t.Fatal("expected error for ui-domain with runtime binary")
		}
	})

	t.Run("ui-domain cannot declare runtime backing", func(t *testing.T) {
		m := load("ui-domain")
		m.Interfaces[0].Backing = latticeplugin.BackingRuntime
		if err := validateV3TaxonomyManifest(m); err == nil {
			t.Fatal("expected error for ui-domain with runtime backing")
		}
	})

	t.Run("ui-domain slot must reference declared view", func(t *testing.T) {
		m := load("ui-domain")
		m.UI.Slots[0].Route = "missing-view"
		if err := validateV3TaxonomyManifest(m); err == nil {
			t.Fatal("expected error for slot referencing unknown view route")
		}
	})

	t.Run("sandbox-engine requires stdio-json-v2", func(t *testing.T) {
		m := load("sandbox-engine")
		m.Runtime.Protocol = latticeplugin.RuntimeProtocolNone
		if err := validateV3TaxonomyManifest(m); err == nil {
			t.Fatal("expected error for sandbox-engine without stdio-json-v2")
		}
	})

	t.Run("sandbox-engine rejects provides_drivers", func(t *testing.T) {
		m := load("sandbox-engine")
		m.ProvidesDrivers = []string{"provider.nat-sync.example"}
		if err := validateV3TaxonomyManifest(m); err == nil {
			t.Fatal("expected error for sandbox-engine declaring provides_drivers")
		}
	})

	t.Run("connector requires provides_drivers", func(t *testing.T) {
		m := load("connector")
		m.ProvidesDrivers = nil
		if err := validateV3TaxonomyManifest(m); err == nil {
			t.Fatal("expected error for connector without provides_drivers")
		}
	})

	t.Run("rejects unknown kind", func(t *testing.T) {
		m := load("sandbox-engine")
		m.Kind = "daemon"
		if err := validateV3TaxonomyManifest(m); err == nil {
			t.Fatal("expected error for unknown v3 kind")
		}
	})

	t.Run("rejects out-of-range method budget", func(t *testing.T) {
		m := load("sandbox-engine")
		m.Interfaces[0].MethodSpecs[0].Budget.TimeoutMS = latticeplugin.HostMaxInvokeTimeoutMS + 1
		if err := validateV3TaxonomyManifest(m); err == nil {
			t.Fatal("expected error for budget exceeding host maximum")
		}
	})
}

func TestConnectorFactBatchExampleDecodesAndValidates(t *testing.T) {
	raw, err := os.ReadFile("../scaffolds/connector/fact_batch.example.json")
	if err != nil {
		t.Fatalf("read connector fact_batch example: %v", err)
	}
	var batch model.FactBatch
	if err := json.Unmarshal(raw, &batch); err != nil {
		t.Fatalf("unmarshal FactBatch: %v", err)
	}
	if batch.Schema != model.GraphSchemaV1 {
		t.Fatalf("schema = %q, want %q", batch.Schema, model.GraphSchemaV1)
	}
	if strings.TrimSpace(batch.NodeID) == "" || strings.TrimSpace(batch.Collector) == "" || strings.TrimSpace(batch.Hash) == "" {
		t.Fatalf("FactBatch missing required identity fields: %+v", batch)
	}
	if batch.TTLSec <= 0 || batch.TTLSec > 86400 {
		t.Fatalf("FactBatch ttl_sec = %d, want (0, 86400]", batch.TTLSec)
	}
	if len(batch.Entities) == 0 || len(batch.Edges) == 0 || len(batch.Facts) == 0 {
		t.Fatalf("FactBatch example must populate entities, edges, and facts")
	}
	for _, entity := range batch.Entities {
		if len(entity.Declared) > 0 {
			t.Fatalf("observed FactBatch entity %q must not set declared metadata", entity.ID)
		}
		if !entityBelongsToNode(entity.ID, batch.NodeID) {
			t.Fatalf("entity %q does not belong to node %q", entity.ID, batch.NodeID)
		}
	}
	for _, edge := range batch.Edges {
		if !entityBelongsToNode(edge.From, batch.NodeID) || !entityBelongsToNode(edge.To, batch.NodeID) {
			t.Fatalf("edge %q -> %q crosses node %q boundary", edge.From, edge.To, batch.NodeID)
		}
	}
	for _, fact := range batch.Facts {
		if !entityBelongsToNode(fact.Entity, batch.NodeID) {
			t.Fatalf("fact entity %q does not belong to node %q", fact.Entity, batch.NodeID)
		}
		if !json.Valid(fact.Value) {
			t.Fatalf("fact %s/%s has invalid JSON value", fact.Entity, fact.Key)
		}
	}
}

func entityBelongsToNode(entityID, nodeID string) bool {
	if entityID == "node:"+nodeID {
		return true
	}
	kind, rest, ok := strings.Cut(entityID, ":")
	if !ok || kind == "" {
		return false
	}
	return strings.HasPrefix(rest, nodeID+"/")
}

func validateV3TaxonomyManifest(m latticeplugin.Manifest) error {
	if m.Schema != latticeplugin.ManifestSchemaV3 {
		return fmt.Errorf("schema must be %q, got %q", latticeplugin.ManifestSchemaV3, m.Schema)
	}
	if strings.TrimSpace(m.ID) == "" || strings.TrimSpace(m.Name) == "" || strings.TrimSpace(m.Version) == "" {
		return errors.New("id, name, and version are required")
	}
	if m.Type != latticeplugin.TypeSystem {
		return fmt.Errorf("type must be %q, got %q", latticeplugin.TypeSystem, m.Type)
	}
	if m.Bundle == nil || m.Bundle.Format != latticeplugin.BundleFormatTarGzip {
		return fmt.Errorf("bundle.format must be %q", latticeplugin.BundleFormatTarGzip)
	}
	if len(m.Bundle.DigestSHA256) != 64 {
		return fmt.Errorf("bundle.digest_sha256 must be 64 hex chars, got %d", len(m.Bundle.DigestSHA256))
	}
	if m.Compatibility == nil || m.Compatibility.Server == "" || m.Compatibility.DashboardHost == "" || m.Compatibility.RuntimeProtocol == "" {
		return errors.New("compatibility.server, dashboard_host, and runtime_protocol are required")
	}
	if m.Runtime == nil {
		return errors.New("runtime spec is required")
	}
	if len(m.Interfaces) == 0 {
		return errors.New("at least one interface contract is required")
	}

	if err := validateUISlotsAndViews(m); err != nil {
		return err
	}
	if err := validateInterfaceBudgets(m); err != nil {
		return err
	}

	switch m.Kind {
	case latticeplugin.KindUIDomain:
		if m.Runtime.Protocol != latticeplugin.RuntimeProtocolNone {
			return fmt.Errorf("ui-domain runtime.protocol must be %q, got %q", latticeplugin.RuntimeProtocolNone, m.Runtime.Protocol)
		}
		if len(m.Runtime.Entrypoints) != 0 {
			return errors.New("ui-domain must not declare subprocess runtime entrypoints")
		}
		if m.UIRuntime == nil || m.UIRuntime.Mode != latticeplugin.UIRuntimeModeSandbox || m.UIRuntime.BridgeVersion != latticeplugin.UIBridgeVersion1 {
			return errors.New("ui-domain requires sandbox ui_runtime with bridge_version 1")
		}
		if len(m.ProvidesDrivers) != 0 {
			return errors.New("ui-domain must not declare provides_drivers")
		}
		for _, iface := range m.Interfaces {
			if iface.EffectiveBacking() != latticeplugin.BackingCore {
				return fmt.Errorf("ui-domain interface %q must use backing %q, got %q", iface.Service, latticeplugin.BackingCore, iface.EffectiveBacking())
			}
		}
		return nil

	case latticeplugin.KindSandboxEngine:
		if err := validateSubprocessV2Runtime(m.Runtime); err != nil {
			return fmt.Errorf("sandbox-engine: %w", err)
		}
		if len(m.ProvidesDrivers) != 0 {
			return errors.New("sandbox-engine must not declare provides_drivers")
		}
		if !hasRuntimeBackedInterface(m.Interfaces) {
			return errors.New("sandbox-engine must declare at least one runtime-backed interface")
		}
		return nil

	case latticeplugin.KindConnector:
		if err := validateSubprocessV2Runtime(m.Runtime); err != nil {
			return fmt.Errorf("connector: %w", err)
		}
		if len(m.ProvidesDrivers) == 0 {
			return errors.New("connector must declare at least one driver in provides_drivers")
		}
		seen := map[string]bool{}
		for _, driver := range m.ProvidesDrivers {
			if !v3DriverIDRe.MatchString(driver) {
				return fmt.Errorf("connector has invalid driver identifier %q", driver)
			}
			if seen[driver] {
				return fmt.Errorf("connector has duplicate driver identifier %q", driver)
			}
			seen[driver] = true
		}
		if !hasRuntimeBackedInterface(m.Interfaces) {
			return errors.New("connector must declare at least one runtime-backed interface")
		}
		return nil

	default:
		return fmt.Errorf("unsupported v3 kind %q", m.Kind)
	}
}

func validateSubprocessV2Runtime(rt *latticeplugin.RuntimeSpec) error {
	if rt.Protocol != latticeplugin.RuntimeProtocolStdioJSONV2 {
		return fmt.Errorf("runtime.protocol must be %q, got %q", latticeplugin.RuntimeProtocolStdioJSONV2, rt.Protocol)
	}
	if len(rt.Entrypoints) == 0 {
		return errors.New("runtime.entrypoints must not be empty")
	}
	for platform, entry := range rt.Entrypoints {
		if !v3PlatformRe.MatchString(platform) {
			return fmt.Errorf("invalid runtime platform %q", platform)
		}
		if !strings.HasPrefix(entry, "bin/") || strings.Contains(entry, "..") {
			return fmt.Errorf("invalid runtime entrypoint %q", entry)
		}
	}
	return nil
}

func validateUISlotsAndViews(m latticeplugin.Manifest) error {
	if m.UI == nil {
		return nil
	}
	routes := map[string]bool{}
	for _, view := range m.UI.Views {
		if strings.TrimSpace(view.Route) == "" {
			return errors.New("ui view route must not be empty")
		}
		routes[view.Route] = true
	}
	for _, slot := range m.UI.Slots {
		if !v3SlotNameRe.MatchString(slot.Slot) {
			return fmt.Errorf("invalid ui slot name %q", slot.Slot)
		}
		if !routes[slot.Route] {
			return fmt.Errorf("ui slot %q references undeclared view route %q", slot.Slot, slot.Route)
		}
		if strings.TrimSpace(slot.Title) == "" {
			return fmt.Errorf("ui slot %q must have a non-empty title", slot.Slot)
		}
	}
	return nil
}

func validateInterfaceBudgets(m latticeplugin.Manifest) error {
	for _, iface := range m.Interfaces {
		if !strings.HasPrefix(iface.Service, m.ID+"/") {
			return fmt.Errorf("interface service %q must be scoped under %q", iface.Service, m.ID+"/")
		}
		for _, method := range iface.MethodContracts() {
			switch method.Effect {
			case latticeplugin.InterfaceEffectRead, latticeplugin.InterfaceEffectWrite, latticeplugin.InterfaceEffectPlan:
			default:
				return fmt.Errorf("interface %s.%s has invalid effect %q", iface.Service, method.Name, method.Effect)
			}
			if method.Budget != nil {
				if err := latticeplugin.ValidateInvokeBudgetSpec(*method.Budget); err != nil {
					return fmt.Errorf("interface %s.%s budget: %w", iface.Service, method.Name, err)
				}
			}
		}
	}
	return nil
}

func hasRuntimeBackedInterface(ifaces []latticeplugin.InterfaceContract) bool {
	for _, iface := range ifaces {
		if iface.EffectiveBacking() == latticeplugin.BackingRuntime {
			return true
		}
	}
	return false
}
