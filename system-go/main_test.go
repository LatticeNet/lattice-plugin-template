package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	latticeplugin "github.com/LatticeNet/lattice-sdk/plugin"
)

type manifestContract struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Capabilities []string `json:"capabilities"`
	Interfaces   []struct {
		Service string `json:"service"`
		Backing string `json:"backing"`
		Methods []struct {
			Name                 string   `json:"name"`
			OperatorTargetFields []string `json:"operator_target_fields"`
		} `json:"methods"`
	} `json:"interfaces"`
}

func TestDescribeMatchesManifestContract(t *testing.T) {
	manifest := readManifest(t)

	resp := handle(request{Action: "describe"})
	if !resp.OK {
		t.Fatalf("describe ok = false, error = %q", resp.Error)
	}
	var body struct {
		ID           string   `json:"id"`
		Name         string   `json:"name"`
		Version      string   `json:"version"`
		Capabilities []string `json:"capabilities"`
	}
	if err := json.Unmarshal(resp.Result, &body); err != nil {
		t.Fatal(err)
	}
	if body.ID != manifest.ID {
		t.Fatalf("describe id = %q, manifest id = %q", body.ID, manifest.ID)
	}
	if body.Name != manifest.Name {
		t.Fatalf("describe name = %q, manifest name = %q", body.Name, manifest.Name)
	}
	if body.Version != manifest.Version {
		t.Fatalf("describe version = %q, manifest version = %q", body.Version, manifest.Version)
	}
	if !sameStrings(body.Capabilities, manifest.Capabilities) {
		t.Fatalf("describe capabilities = %+v, manifest capabilities = %+v", body.Capabilities, manifest.Capabilities)
	}
}

func TestManifestDeclaresRuntimeBackingAndOperatorTargetBinding(t *testing.T) {
	manifest := readManifest(t)

	if len(manifest.Interfaces) != 1 {
		t.Fatalf("manifest interfaces = %d, want 1", len(manifest.Interfaces))
	}
	if manifest.Interfaces[0].Backing != "runtime" {
		t.Fatalf("manifest backing = %q, want runtime", manifest.Interfaces[0].Backing)
	}
	if !contains(manifest.Capabilities, "http:operator-target") {
		t.Fatal("manifest must declare http:operator-target for the operator probe method")
	}

	found := false
	for _, method := range manifest.Interfaces[0].Methods {
		if method.Name != "probe_operator_target" {
			continue
		}
		found = true
		if !sameStrings(method.OperatorTargetFields, []string{"base_url"}) {
			t.Fatalf("operator target fields = %+v, want [base_url]", method.OperatorTargetFields)
		}
	}
	if !found {
		t.Fatal("manifest missing probe_operator_target method")
	}
}

func TestHealthReportsReady(t *testing.T) {
	resp := handle(request{Action: "health"})

	if !resp.OK {
		t.Fatalf("health ok = false, error = %q", resp.Error)
	}
	if !strings.Contains(resp.Message, "healthy") {
		t.Fatalf("health message = %q, want healthy", resp.Message)
	}
}

func TestRenderPlanIsDeterministicAndNonMutating(t *testing.T) {
	plan, err := renderPlan(mustRaw(t, map[string]any{
		"public_tcp": []any{80, 443},
		"node_id":    "node-a",
	}))
	if err != nil {
		t.Fatal(err)
	}

	nodeAt := strings.Index(plan, "# node_id = node-a")
	tcpAt := strings.Index(plan, "# public_tcp = [80 443]")
	if nodeAt < 0 || tcpAt < 0 {
		t.Fatalf("plan missing expected keys:\n%s", plan)
	}
	if nodeAt > tcpAt {
		t.Fatalf("plan keys are not sorted:\n%s", plan)
	}
	if !strings.Contains(plan, "No host changes are made by this template.") {
		t.Fatalf("plan must state dry-run behavior:\n%s", plan)
	}
}

func TestCallActionSupportsManifestDeclaredRuntimeMethods(t *testing.T) {
	manifest := readManifest(t)
	host := &fakeHostCaller{responses: []json.RawMessage{json.RawMessage(`{"status_code":204}`)}}
	rt := &runtime{host: host}

	for _, iface := range manifest.Interfaces {
		if iface.Backing != "runtime" {
			continue
		}
		for _, method := range iface.Methods {
			payload := json.RawMessage(`{}`)
			if method.Name == "plan" {
				payload = mustRaw(t, map[string]any{
					"node_id":    "node-a",
					"public_tcp": []any{80, 443},
				})
			}
			if method.Name == "probe_operator_target" {
				payload = mustRaw(t, map[string]any{
					"base_url": "http://127.0.0.1:3000/health",
				})
			}
			resp := rt.handle(request{
				Action: "call",
				Payload: mustRaw(t, callPayload{
					Service: iface.Service,
					Method:  method.Name,
					Payload: payload,
				}),
			})
			if !resp.OK {
				t.Fatalf("%s/%s ok = false, error = %q", iface.Service, method.Name, resp.Error)
			}
		}
	}

	if len(host.calls) != 1 || host.calls[0].method != latticeplugin.HostMethodHTTPOperatorDo {
		t.Fatalf("operator probe should use exactly one host call, got %+v", host.calls)
	}
	if got := host.calls[0].params["url"]; got != "http://127.0.0.1:3000/health" {
		t.Fatalf("operator probe url = %v", got)
	}
}

func TestOperatorTargetProbeFailsClosedBeforeHostCall(t *testing.T) {
	host := &fakeHostCaller{}
	rt := &runtime{host: host}

	resp := rt.handle(request{
		Action: "call",
		Payload: mustRaw(t, callPayload{
			Service: pluginID + "/reference",
			Method:  "probe_operator_target",
			Payload: mustRaw(t, map[string]any{"base_url": "file:///etc/passwd"}),
		}),
	})
	if resp.OK {
		t.Fatal("invalid operator target returned ok=true")
	}
	if !strings.Contains(resp.Error, "absolute http(s) URL") {
		t.Fatalf("unexpected error: %q", resp.Error)
	}
	if len(host.calls) != 0 {
		t.Fatalf("invalid operator target reached host: %+v", host.calls)
	}

	secretURL := "http://127.0.0.1:3000/very-secret"
	host = &fakeHostCaller{errs: []error{errors.New("dial " + secretURL + ": refused")}}
	resp = (&runtime{host: host}).handle(request{
		Action: "call",
		Payload: mustRaw(t, callPayload{
			Service: pluginID + "/reference",
			Method:  "probe_operator_target",
			Payload: mustRaw(t, map[string]any{"base_url": secretURL}),
		}),
	})
	if resp.OK {
		t.Fatal("host failure returned ok=true")
	}
	if strings.Contains(resp.Error, "very-secret") || resp.Error != "operator target probe failed" {
		t.Fatalf("operator target error leaked host detail: %q", resp.Error)
	}
}

func TestSDKHostClientRoundTrip(t *testing.T) {
	responses := strings.NewReader(`{"host_response":{"id":"h1","ok":true,"result":{"status_code":204}}}` + "\n")
	var output bytes.Buffer
	host := latticeplugin.NewHostClient(latticeplugin.HostClientOptions{
		Output:    &output,
		Responses: responses,
	})

	raw, err := host.Call(context.Background(), latticeplugin.HostMethodHTTPOperatorDo, map[string]any{
		"method": "GET",
		"url":    "http://127.0.0.1:3000/health",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(`"status_code":204`)) {
		t.Fatalf("host result = %s, want status_code 204", raw)
	}
	var out struct {
		HostCall struct {
			ID     string         `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		} `json:"host_call"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &out); err != nil {
		t.Fatalf("decode host call %q: %v", output.String(), err)
	}
	if out.HostCall.ID != "h1" || out.HostCall.Method != latticeplugin.HostMethodHTTPOperatorDo {
		t.Fatalf("host call envelope = %+v", out.HostCall)
	}
}

func TestUnsupportedActionFailsClosed(t *testing.T) {
	resp := handle(request{Action: "apply"})

	if resp.OK {
		t.Fatal("unsupported action returned ok=true")
	}
	if !strings.Contains(resp.Error, `unsupported action "apply"`) {
		t.Fatalf("unexpected error: %q", resp.Error)
	}
}

func TestCallActionFailsClosedForUnknownServiceOrMethod(t *testing.T) {
	serviceResp := handle(request{
		Action: "call",
		Payload: mustRaw(t, callPayload{
			Service: "example.lattice-plugin/other",
			Method:  "plan",
		}),
	})
	if serviceResp.OK {
		t.Fatal("unknown service returned ok=true")
	}
	if !strings.Contains(serviceResp.Error, "unsupported service") {
		t.Fatalf("unexpected service error: %q", serviceResp.Error)
	}

	methodResp := handle(request{
		Action: "call",
		Payload: mustRaw(t, callPayload{
			Service: "example.lattice-plugin/reference",
			Method:  "apply",
		}),
	})
	if methodResp.OK {
		t.Fatal("unknown method returned ok=true")
	}
	if !strings.Contains(methodResp.Error, "unsupported method") {
		t.Fatalf("unexpected method error: %q", methodResp.Error)
	}
}

func TestParseRuntimeEnvironmentSupportsV1AndV2AndFailsClosed(t *testing.T) {
	t.Run("default empty env selects v1", func(t *testing.T) {
		proto, gen, err := parseRuntimeEnvironment(func(string) string { return "" })
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if proto != latticeplugin.RuntimeProtocolStdioJSONV1 || gen != 0 {
			t.Fatalf("got (%q, %d), want (%q, 0)", proto, gen, latticeplugin.RuntimeProtocolStdioJSONV1)
		}
	})

	t.Run("explicit v1 selects v1", func(t *testing.T) {
		proto, gen, err := parseRuntimeEnvironment(mapEnv(map[string]string{
			"LATTICE_RUNTIME_PROTOCOL": latticeplugin.RuntimeProtocolStdioJSONV1,
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if proto != latticeplugin.RuntimeProtocolStdioJSONV1 || gen != 0 {
			t.Fatalf("got (%q, %d), want (%q, 0)", proto, gen, latticeplugin.RuntimeProtocolStdioJSONV1)
		}
	})

	t.Run("explicit v2 parses canonical generation", func(t *testing.T) {
		proto, gen, err := parseRuntimeEnvironment(mapEnv(map[string]string{
			"LATTICE_RUNTIME_PROTOCOL":   latticeplugin.RuntimeProtocolStdioJSONV2,
			"LATTICE_RUNTIME_GENERATION": "7",
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if proto != latticeplugin.RuntimeProtocolStdioJSONV2 || gen != 7 {
			t.Fatalf("got (%q, %d), want (%q, 7)", proto, gen, latticeplugin.RuntimeProtocolStdioJSONV2)
		}
	})

	badCases := map[string]map[string]string{
		"unknown protocol":    {"LATTICE_RUNTIME_PROTOCOL": "stdio-json-v9"},
		"missing generation":  {"LATTICE_RUNTIME_PROTOCOL": latticeplugin.RuntimeProtocolStdioJSONV2},
		"zero generation":     {"LATTICE_RUNTIME_PROTOCOL": latticeplugin.RuntimeProtocolStdioJSONV2, "LATTICE_RUNTIME_GENERATION": "0"},
		"non-canonical zero":  {"LATTICE_RUNTIME_PROTOCOL": latticeplugin.RuntimeProtocolStdioJSONV2, "LATTICE_RUNTIME_GENERATION": "07"},
		"negative generation": {"LATTICE_RUNTIME_PROTOCOL": latticeplugin.RuntimeProtocolStdioJSONV2, "LATTICE_RUNTIME_GENERATION": "-1"},
	}
	for name, env := range badCases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := parseRuntimeEnvironment(mapEnv(env)); err == nil {
				t.Fatalf("expected error for %s", name)
			}
		})
	}
}

func TestServeRuntimeV1RoundTrip(t *testing.T) {
	in := strings.NewReader(`{"action":"health"}` + "\n" + `{"action":"describe"}` + "\n")
	var out bytes.Buffer
	opts := latticeplugin.RuntimeOptions{
		In:              in,
		Out:             &out,
		MaxRequestBytes: defaultMaxRequestBytes,
	}
	err := serveRuntime(context.Background(), opts, mapEnv(map[string]string{
		"LATTICE_RUNTIME_PROTOCOL": latticeplugin.RuntimeProtocolStdioJSONV1,
	}))
	if err != nil {
		t.Fatalf("serveRuntime v1: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("v1 output lines = %d, want 2: %q", len(lines), out.String())
	}
	var healthResp, describeResp response
	if err := json.Unmarshal([]byte(lines[0]), &healthResp); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(lines[1]), &describeResp); err != nil {
		t.Fatal(err)
	}
	if !healthResp.OK || !describeResp.OK {
		t.Fatalf("unexpected v1 responses: health=%+v describe=%+v", healthResp, describeResp)
	}
}

func TestServeRuntimeV2PooledLifecycleAndHostCall(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	hostRespR, hostRespW := io.Pipe()

	rt := latticeplugin.NewRuntime(latticeplugin.RuntimeOptions{
		In:              inR,
		Out:             outW,
		Host:            latticeplugin.NewHostClient(latticeplugin.HostClientOptions{Output: outW, Responses: hostRespR}),
		MaxRequestBytes: defaultMaxRequestBytes,
	})
	done := make(chan error, 1)
	go func() {
		defer outW.Close()
		done <- rt.ServeV2(context.Background(), newInvocationHandler(), 7)
	}()

	reader := bufio.NewReader(outR)
	readFrame := func() map[string]any {
		t.Helper()
		line, err := reader.ReadBytes('\n')
		if err != nil {
			t.Fatalf("read v2 frame: %v", err)
		}
		var frame map[string]any
		if err := json.Unmarshal(line, &frame); err != nil {
			t.Fatalf("decode v2 frame %q: %v", string(line), err)
		}
		return frame
	}

	ready := readFrame()
	if ready["kind"] != "runtime_ready" || ready["generation"] != float64(7) {
		t.Fatalf("unexpected ready frame: %+v", ready)
	}

	// Invocation 1: pure plan call (no host calls).
	invoke1 := map[string]any{
		"protocol":      2,
		"kind":          "invoke",
		"generation":    7,
		"invocation_id": "1",
		"request": request{
			Action: latticeplugin.ActionCall,
			Payload: mustRaw(t, callPayload{
				Service: pluginID + "/reference",
				Method:  "plan",
				Payload: mustRaw(t, map[string]any{"node_id": "node-a"}),
			}),
		},
	}
	if err := json.NewEncoder(inW).Encode(invoke1); err != nil {
		t.Fatal(err)
	}
	res1 := readFrame()
	if res1["kind"] != "invoke_result" || res1["invocation_id"] != "1" {
		t.Fatalf("unexpected invoke_result 1: %+v", res1)
	}
	if resp1, _ := res1["response"].(map[string]any); resp1["ok"] != true {
		t.Fatalf("invoke_result 1 not ok: %+v", res1)
	}
	if sc := readFrame(); sc["kind"] != "stderr_complete" {
		t.Fatalf("expected stderr_complete, got %+v", sc)
	}
	if ir := readFrame(); ir["kind"] != "invoke_ready" {
		t.Fatalf("expected invoke_ready, got %+v", ir)
	}

	// Invocation 2: host-routed probe_operator_target inside the same worker.
	invoke2 := map[string]any{
		"protocol":      2,
		"kind":          "invoke",
		"generation":    7,
		"invocation_id": "2",
		"request": request{
			Action: latticeplugin.ActionCall,
			Payload: mustRaw(t, callPayload{
				Service: pluginID + "/reference",
				Method:  "probe_operator_target",
				Payload: mustRaw(t, map[string]any{"base_url": "http://127.0.0.1:3000/health"}),
			}),
		},
	}
	if err := json.NewEncoder(inW).Encode(invoke2); err != nil {
		t.Fatal(err)
	}
	hc := readFrame()
	if hc["kind"] != "host_call" || hc["invocation_id"] != "2" {
		t.Fatalf("expected host_call frame, got %+v", hc)
	}
	hostCallID, _ := hc["host_call_id"].(string)
	if hostCallID == "" {
		t.Fatalf("missing host_call_id in frame: %+v", hc)
	}
	if err := json.NewEncoder(hostRespW).Encode(map[string]any{
		"protocol":      2,
		"kind":          "host_response",
		"generation":    7,
		"invocation_id": "2",
		"host_call_id":  hostCallID,
		"host_response": map[string]any{
			"id":     hostCallID,
			"ok":     true,
			"result": map[string]any{"status_code": 204},
		},
	}); err != nil {
		t.Fatal(err)
	}
	res2 := readFrame()
	if res2["kind"] != "invoke_result" || res2["invocation_id"] != "2" {
		t.Fatalf("unexpected invoke_result 2: %+v", res2)
	}
	if resp2, _ := res2["response"].(map[string]any); resp2["ok"] != true {
		t.Fatalf("invoke_result 2 not ok: %+v", res2)
	}
	if sc := readFrame(); sc["kind"] != "stderr_complete" {
		t.Fatalf("expected stderr_complete 2, got %+v", sc)
	}
	if ir := readFrame(); ir["kind"] != "invoke_ready" {
		t.Fatalf("expected invoke_ready 2, got %+v", ir)
	}

	_ = inW.Close()
	_ = hostRespW.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ServeV2 returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ServeV2 did not exit after stdin EOF")
	}
}

func TestInvocationRespectsCancelledAndTimedOutContext(t *testing.T) {
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()

	rt := &runtime{ctx: ctx}
	resp := rt.handle(request{Action: latticeplugin.ActionHealth})
	if resp.OK {
		t.Fatal("expired context returned ok=true")
	}
	if !strings.Contains(resp.Error, "timed out") {
		t.Fatalf("unexpected timeout error: %q", resp.Error)
	}

	cCtx, cCancel := context.WithCancel(context.Background())
	cCancel()
	resp = (&runtime{ctx: cCtx}).handle(request{Action: latticeplugin.ActionHealth})
	if resp.OK || !strings.Contains(resp.Error, "cancelled") {
		t.Fatalf("unexpected cancel response: %+v", resp)
	}
}

func TestRenderPlanRejectsExcessiveKeyCount(t *testing.T) {
	many := make(map[string]any, maxPlanKeys+1)
	for i := 0; i <= maxPlanKeys; i++ {
		many[fmt.Sprintf("k%03d", i)] = i
	}
	if _, err := renderPlan(mustRaw(t, many)); err == nil {
		t.Fatal("expected error when plan payload exceeds maxPlanKeys")
	}
}

func mapEnv(values map[string]string) func(string) string {
	return func(key string) string {
		return values[key]
	}
}

type recordedHostCall struct {
	method string
	params map[string]any
}

type fakeHostCaller struct {
	responses []json.RawMessage
	errs      []error
	calls     []recordedHostCall
}

func (f *fakeHostCaller) call(method string, params any) (json.RawMessage, error) {
	raw, _ := json.Marshal(params)
	decoded := map[string]any{}
	_ = json.Unmarshal(raw, &decoded)
	f.calls = append(f.calls, recordedHostCall{method: method, params: decoded})
	if len(f.errs) > 0 {
		err := f.errs[0]
		f.errs = f.errs[1:]
		return nil, err
	}
	if len(f.responses) == 0 {
		return nil, errors.New("missing fake host response")
	}
	out := f.responses[0]
	f.responses = f.responses[1:]
	return out, nil
}

func readManifest(t *testing.T) manifestContract {
	t.Helper()
	raw, err := os.ReadFile("../manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest manifestContract
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	return manifest
}

func mustRaw(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func sameStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}
