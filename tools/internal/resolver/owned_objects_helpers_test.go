//go:build integration

package resolver

// Shared runner for tests that assert on the objects one policy directory renders: run that
// directory alone through the pipeline with the example configs optionally mutated, and return the
// objects of the named Policies.

import (
	"path/filepath"
	"testing"

	"github.com/auto-shift/autoshiftv2/tools/internal/labels"
	sigsyaml "sigs.k8s.io/yaml"
)

// policyObject is one object template of a resolved ConfigurationPolicy.
type policyObject struct {
	policy         string                 // Policy name
	configPolicy   string                 // ConfigurationPolicy name
	complianceType string                 // musthave, mustonlyhave, mustnothave
	item           map[string]interface{} // the whole object template entry
	obj            map[string]interface{} // its objectDefinition
}

// runOwnedPolicies runs policyDir against testdataDir ("" for tools/testdata) with the hub config of
// _example.yaml mutated, and returns the objects of every ConfigurationPolicy of the given Policies.
// Any render or resolve error fails the test.
func runOwnedPolicies(t *testing.T, policyDir, testdataDir string, mutate func(cfg map[string]interface{}), policies ...string) []policyObject {
	t.Helper()
	res := ownedPolicyResultConfigs(t, policyDir, testdataDir, func(cfg *ExampleConfigs) {
		if mutate != nil {
			mutate(cfg.HubConfig)
		}
	})
	if res.Err != nil || !res.ResolveOK || len(res.SpokeWarns) > 0 || len(res.YAMLErrors) > 0 {
		t.Fatalf("%s did not resolve: err=%v warns=%v spoke=%v yaml=%v",
			policyDir, res.Err, res.ResolveWarns, res.SpokeWarns, res.YAMLErrors)
	}
	return policyObjects(t, res.ResolvedYAML, policies...)
}

// ownedPolicyResultConfigs returns the pipeline result of policyDir alone, rendered against
// testdataDir ("" for tools/testdata) with a deep copy of the example configs passed through
// mutate, so a test can change the clusterset config (HubConfig) or a cluster-install example
// (ClusterInstallExtra). It does not check the result, so a test can assert a template that is
// meant to fail.
func ownedPolicyResultConfigs(t *testing.T, policyDir, testdataDir string, mutate func(cfg *ExampleConfigs)) ChartResult {
	t.Helper()
	root := repoRoot(t)
	if testdataDir == "" {
		testdataDir = filepath.Join(root, "tools", "testdata")
	}
	valuesDir := filepath.Join(root, "autoshift", "values")
	configs, err := ExtractExampleConfigs(valuesDir)
	if err != nil {
		t.Fatalf("ExtractExampleConfigs: %v", err)
	}
	cloned := deepCloneConfigs(configs)
	if mutate != nil {
		mutate(cloned)
	}
	declared, err := labels.ExtractDeclaredFromTree(valuesDir, false)
	if err != nil {
		t.Fatalf("ExtractDeclaredFromTree: %v", err)
	}
	ctx := HubContext{ManagedClusterName: "lint-cluster", ManagedClusterLabels: BuildSyntheticLabels(declared)}
	cms, err := GenerateSyntheticConfigMaps(cloned, ctx.ManagedClusterName, "policies-autoshift")
	if err != nil {
		t.Fatalf("GenerateSyntheticConfigMaps: %v", err)
	}
	stubs, err := LoadTestResources(testdataDir)
	if err != nil {
		t.Fatalf("LoadTestResources: %v", err)
	}
	seed := append(cms, stubs...)
	r, err := NewResolver(seed)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	spokeR, err := NewSpokeResolver(seed)
	if err != nil {
		t.Fatalf("NewSpokeResolver: %v", err)
	}
	_, results, err := RunPipelineWithOptions(filepath.Join(root, "policies"), ctx, nil, r, spokeR, declared, cloned, testdataDir,
		PipelineOptions{TestResources: stubs, Include: func(policy string) bool { return policy == policyDir }})
	if err != nil {
		t.Fatalf("RunPipelineWithOptions: %v", err)
	}
	for _, res := range results {
		if res.Policy == policyDir {
			return res
		}
	}
	t.Fatalf("%s not in pipeline results", policyDir)
	return ChartResult{}
}

// policyObjects parses the object-templates-raw blocks of the named Policies. Every named Policy must
// be present.
func policyObjects(t *testing.T, resolved string, policies ...string) []policyObject {
	t.Helper()
	want := map[string]bool{}
	for _, p := range policies {
		want[p] = true
	}
	seen := map[string]bool{}
	var out []policyObject
	for _, doc := range splitYAMLDocuments(resolved) {
		var policy map[string]interface{}
		if err := sigsyaml.Unmarshal([]byte(doc), &policy); err != nil || policy["kind"] != "Policy" {
			continue
		}
		pname, _ := policy["metadata"].(map[string]interface{})["name"].(string)
		if !want[pname] {
			continue
		}
		seen[pname] = true
		for _, tpl := range policy["spec"].(map[string]interface{})["policy-templates"].([]interface{}) {
			def := tpl.(map[string]interface{})["objectDefinition"].(map[string]interface{})
			name := def["metadata"].(map[string]interface{})["name"].(string)
			spec := def["spec"].(map[string]interface{})
			rawBlock, _ := spec["object-templates-raw"].(string)
			var items []map[string]interface{}
			if err := sigsyaml.Unmarshal([]byte(rawBlock), &items); err != nil {
				t.Fatalf("object-templates-raw of %s is not a YAML list: %v\n%s", name, err, rawBlock)
			}
			for _, item := range items {
				obj, _ := item["objectDefinition"].(map[string]interface{})
				ct, _ := item["complianceType"].(string)
				out = append(out, policyObject{policy: pname, configPolicy: name, complianceType: ct, item: item, obj: obj})
			}
		}
	}
	for p := range want {
		if !seen[p] {
			t.Fatalf("no Policy %s in the resolved output", p)
		}
	}
	return out
}
