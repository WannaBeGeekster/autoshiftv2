//go:build integration

package resolver

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	sigsyaml "sigs.k8s.io/yaml"
)

// These tests guard how config.disconnected.mirrorRegistry entries resolve. A mirror whose first
// segment names a registry (contains "." or ":", or is "localhost", the container image reference
// rule) is a full location and is used as written. Any other mirror is a path under host, and an
// entry without one gets host[/path]. host used to be prefixed to every mirror, so a full location
// rendered as host/host/path and no entry could point at another registry.

const disconnectedMirrorPolicy = "stable/disconnected-mirror"

// runDisconnectedMirror renders stable/disconnected-mirror with config.disconnected.mirrorRegistry
// passed through mutate (the example config when mutate is nil), resolves the named Policy for the
// hub, and returns the hub error (if any) and the object-templates-raw items.
func runDisconnectedMirror(t *testing.T, policyName string, mutate func(reg map[string]interface{})) (string, []map[string]interface{}) {
	t.Helper()
	root := repoRoot(t)
	configs, err := ExtractExampleConfigs(filepath.Join(root, "autoshift", "values"))
	if err != nil {
		t.Fatalf("ExtractExampleConfigs: %v", err)
	}
	raw, err := json.Marshal(configs)
	if err != nil {
		t.Fatalf("marshal configs: %v", err)
	}
	var cloned ExampleConfigs
	if err := json.Unmarshal(raw, &cloned); err != nil {
		t.Fatalf("clone configs: %v", err)
	}
	disc, ok := cloned.HubConfig["disconnected"].(map[string]interface{})
	if !ok {
		t.Fatal("_example.yaml config.disconnected is missing")
	}
	reg, ok := disc["mirrorRegistry"].(map[string]interface{})
	if !ok {
		t.Fatal("_example.yaml config.disconnected.mirrorRegistry is missing")
	}
	if mutate != nil {
		mutate(reg)
	}
	ctx := HubContext{ManagedClusterName: "lint-cluster", ManagedClusterLabels: map[string]string{}}
	cms, err := GenerateSyntheticConfigMaps(&cloned, ctx.ManagedClusterName, "policies-autoshift")
	if err != nil {
		t.Fatalf("GenerateSyntheticConfigMaps: %v", err)
	}
	testResources, err := LoadTestResources(filepath.Join(root, "tools", "testdata"))
	if err != nil {
		t.Fatalf("LoadTestResources: %v", err)
	}
	hubR, err := NewResolver(append(cms, testResources...))
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	rendered, err := KustomizeBuild(filepath.Join(root, "policies", disconnectedMirrorPolicy))
	if err != nil {
		t.Fatalf("kustomize build: %v", err)
	}
	var policy string
	for _, doc := range splitYAMLDocuments(rendered) {
		var obj map[string]interface{}
		if err := sigsyaml.Unmarshal([]byte(doc), &obj); err != nil || obj["kind"] != "Policy" {
			continue
		}
		if meta, ok := obj["metadata"].(map[string]interface{}); ok && meta["name"] == policyName {
			policy = doc
		}
	}
	if policy == "" {
		t.Fatalf("no Policy %s in the rendered output", policyName)
	}
	hub := hubR.ResolvePolicy(policy, ctx)
	if len(hub.Errors) > 0 {
		return strings.Join(hub.Errors, "; "), nil
	}
	if strings.Contains(hub.Resolved, "<no value>") {
		t.Error("<no value> leaked into the resolved policy")
	}
	var p map[string]interface{}
	if err := sigsyaml.Unmarshal([]byte(hub.Resolved), &p); err != nil {
		t.Fatalf("resolved Policy: %v", err)
	}
	var items []map[string]interface{}
	for _, tpl := range p["spec"].(map[string]interface{})["policy-templates"].([]interface{}) {
		cp := tpl.(map[string]interface{})["objectDefinition"].(map[string]interface{})["spec"].(map[string]interface{})
		block, _ := cp["object-templates-raw"].(string)
		var part []map[string]interface{}
		if err := sigsyaml.Unmarshal([]byte(block), &part); err != nil {
			t.Fatalf("object-templates-raw is not a YAML list: %v\n%s", err, block)
		}
		items = append(items, part...)
	}
	return "", items
}

// mirrorMap returns source -> first mirror for the named kind's mirror list.
func mirrorMap(t *testing.T, items []map[string]interface{}, kind, listKey string) map[string]string {
	t.Helper()
	for _, item := range items {
		obj := item["objectDefinition"].(map[string]interface{})
		if obj["kind"] != kind {
			continue
		}
		out := map[string]string{}
		for _, e := range obj["spec"].(map[string]interface{})[listKey].([]interface{}) {
			entry := e.(map[string]interface{})
			mirrors := entry["mirrors"].([]interface{})
			out[entry["source"].(string)] = mirrors[0].(string)
		}
		return out
	}
	t.Fatalf("no %s rendered", kind)
	return nil
}

func expectMirrors(t *testing.T, got, want map[string]string) {
	t.Helper()
	for src, w := range want {
		if got[src] != w {
			t.Errorf("source %s: mirror %q, want %q", src, got[src], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d mirrors rendered, want %d: %v", len(got), len(want), got)
	}
}

// The example config mixes relative paths and a full location; none may be prefixed twice.
func TestDisconnectedMirror_ExampleFullAndRelative(t *testing.T) {
	errMsg, items := runDisconnectedMirror(t, "policy-disconnected-image-mirrors", nil)
	if errMsg != "" {
		t.Fatalf("hub resolution: %s", errMsg)
	}
	expectMirrors(t, mirrorMap(t, items, "ImageDigestMirrorSet", "imageDigestMirrors"), map[string]string{
		"registry.redhat.io": "registry.example.com:5000/rhel",
		"quay.io":            "registry.example.com:5000/quay",
		"ghcr.io":            "quay.example.com/ghcr",
	})
	expectMirrors(t, mirrorMap(t, items, "ImageTagMirrorSet", "imageTagMirrors"), map[string]string{
		"docker.io/hashicorp":    "registry.example.com:5000/hashicorp",
		"ghcr.io/cloudnative-pg": "registry.example.com:5000/cloudnative-pg",
	})
}

// Every resolution rule: relative path, full host with a dot, host:port, localhost, and no mirror.
func TestDisconnectedMirror_ResolutionRules(t *testing.T) {
	errMsg, items := runDisconnectedMirror(t, "policy-disconnected-image-mirrors", func(reg map[string]interface{}) {
		reg["host"] = "mirror.example.com:5000"
		reg["path"] = "ocp"
		reg["mirrors"] = []interface{}{
			map[string]interface{}{"source": "a.example.org", "mirror": "team/a"},
			map[string]interface{}{"source": "b.example.org", "mirror": "other.example.net/b"},
			map[string]interface{}{"source": "c.example.org", "mirror": "registry:5000/c"},
			map[string]interface{}{"source": "d.example.org", "mirror": "localhost/d"},
			map[string]interface{}{"source": "e.example.org"},
		}
		reg["tagMirrors"] = []interface{}{
			map[string]interface{}{"source": "f.example.org", "mirror": "quay.example.net/f"},
			map[string]interface{}{"source": "g.example.org", "mirror": "team/g"},
		}
	})
	if errMsg != "" {
		t.Fatalf("hub resolution: %s", errMsg)
	}
	expectMirrors(t, mirrorMap(t, items, "ImageDigestMirrorSet", "imageDigestMirrors"), map[string]string{
		"a.example.org": "mirror.example.com:5000/team/a",
		"b.example.org": "other.example.net/b",
		"c.example.org": "registry:5000/c",
		"d.example.org": "localhost/d",
		"e.example.org": "mirror.example.com:5000/ocp",
	})
	expectMirrors(t, mirrorMap(t, items, "ImageTagMirrorSet", "imageTagMirrors"), map[string]string{
		"f.example.org": "quay.example.net/f",
		"g.example.org": "mirror.example.com:5000/team/g",
	})
}

// host may be omitted when every entry is a full location.
func TestDisconnectedMirror_HostOptionalForFullLocations(t *testing.T) {
	errMsg, items := runDisconnectedMirror(t, "policy-disconnected-image-mirrors", func(reg map[string]interface{}) {
		delete(reg, "host")
		delete(reg, "path")
		reg["mirrors"] = []interface{}{
			map[string]interface{}{"source": "quay.io", "mirror": "quay.example.net/quay"},
		}
		reg["tagMirrors"] = []interface{}{
			map[string]interface{}{"source": "docker.io", "mirror": "localhost:5000/docker"},
		}
	})
	if errMsg != "" {
		t.Fatalf("hub resolution: %s", errMsg)
	}
	expectMirrors(t, mirrorMap(t, items, "ImageDigestMirrorSet", "imageDigestMirrors"), map[string]string{
		"quay.io": "quay.example.net/quay",
	})
	expectMirrors(t, mirrorMap(t, items, "ImageTagMirrorSet", "imageTagMirrors"), map[string]string{
		"docker.io": "localhost:5000/docker",
	})

	// The registry CA policy keys its ConfigMap on host; without host it must render nothing
	// rather than error.
	errMsg, _ = runDisconnectedMirror(t, "policy-disconnected-registry-ca", func(reg map[string]interface{}) {
		delete(reg, "host")
	})
	if errMsg != "" {
		t.Errorf("registry CA without host: hub resolution: %s", errMsg)
	}
}

// Without host, a relative entry and the catalogs fail loudly and name what needed host.
func TestDisconnectedMirror_HostRequiredErrors(t *testing.T) {
	errMsg, _ := runDisconnectedMirror(t, "policy-disconnected-image-mirrors", func(reg map[string]interface{}) {
		delete(reg, "host")
		reg["mirrors"] = []interface{}{
			map[string]interface{}{"source": "quay.io", "mirror": "quay"},
		}
		delete(reg, "tagMirrors")
	})
	if !strings.Contains(errMsg, "mirror 'quay' for source 'quay.io' has no registry host") {
		t.Errorf("relative mirror without host: error %q, want it to name the entry", errMsg)
	}
	errMsg, _ = runDisconnectedMirror(t, "policy-disconnected-catalog-sources", func(reg map[string]interface{}) {
		delete(reg, "host")
	})
	if !strings.Contains(errMsg, "disconnected.catalogs needs mirrorRegistry.host") {
		t.Errorf("catalogs without host: error %q, want the catalogs message", errMsg)
	}
}

// The values validator in the autoshift chart applies the same rule, so a config that the policies
// accept is not rejected by helm template first, and one they reject fails early.
func TestDisconnectedMirror_ValuesValidator(t *testing.T) {
	root := repoRoot(t)
	chartDir := filepath.Join(root, "autoshift")
	globalValues := filepath.Join(root, "autoshift", "values", "global.yaml")

	full := mustWriteFile(t, t.TempDir(), "values.yaml", `
managedClusterSets:
  site-set:
    config:
      disconnected:
        mirrorRegistry:
          mirrors:
            - source: 'quay.io'
              mirror: 'quay.example.net/quay'
          tagMirrors:
            - source: 'docker.io'
              mirror: 'localhost:5000/docker'
`)
	renderChart(t, chartDir, globalValues, full)

	relative := mustWriteFile(t, t.TempDir(), "values.yaml", `
managedClusterSets:
  site-set:
    config:
      disconnected:
        mirrorRegistry:
          mirrors:
            - source: 'quay.io'
              mirror: 'quay.example.net/quay'
          tagMirrors:
            - source: 'docker.io'
              mirror: 'docker'
`)
	_, err := HelmTemplate(chartDir, globalValues, relative)
	if err == nil {
		t.Fatal("helm template accepted a relative tagMirrors entry without host")
	}
	if !strings.Contains(err.Error(), "host is required by tagMirrors[0] (mirror 'docker')") {
		t.Errorf("relative entry without host: error %v, want it to name tagMirrors[0]", err)
	}
	if strings.Contains(err.Error(), "mirrors[0] (mirror 'quay.example.net/quay')") {
		t.Errorf("full location was reported as needing host: %v", err)
	}
}
