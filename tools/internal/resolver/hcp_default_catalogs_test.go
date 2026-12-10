//go:build integration

package resolver

// config.disconnected.disableDefaultCatalogs on a hosted control plane cluster: HyperShift owns the
// hosted cluster's OperatorHub and reverts edits made inside it, so cluster-install sets
// HostedCluster spec.configuration.operatorhub.disableAllDefaultSources from the same value, and
// disconnected-mirror skips OperatorHub on a cluster whose Infrastructure controlPlaneTopology is
// External.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hostedClusterOperatorHub resolves cluster-install with the hypershift example's
// config.disconnected passed through mutate, and returns spec.configuration of its HostedCluster.
func hostedClusterOperatorHub(t *testing.T, mutate func(disc map[string]interface{})) (map[string]interface{}, bool) {
	t.Helper()
	res := ownedPolicyResultConfigs(t, "stable/cluster-install", "", func(cfg *ExampleConfigs) {
		// The rendered-config merges the clusterset config under the cluster's own, so clear the
		// clusterset value and let the hypershift cluster decide.
		if hubDisc, ok := cfg.HubConfig["disconnected"].(map[string]interface{}); ok {
			delete(hubDisc, "disableDefaultCatalogs")
		}
		hcp, ok := cfg.ClusterInstallExtra["hypershift"]
		if !ok {
			t.Fatal("no hypershift cluster-install example")
		}
		disc, _ := hcp["disconnected"].(map[string]interface{})
		if disc == nil {
			disc = map[string]interface{}{}
			hcp["disconnected"] = disc
		}
		mutate(disc)
	})
	if res.Err != nil || !res.ResolveOK || len(res.SpokeWarns) > 0 || len(res.YAMLErrors) > 0 {
		t.Fatalf("cluster-install did not resolve: err=%v warns=%v spoke=%v yaml=%v", res.Err, res.ResolveWarns, res.SpokeWarns, res.YAMLErrors)
	}
	found := false
	for _, o := range policyObjects(t, res.ResolvedYAML, "policy-cluster-install-hypershift") {
		if o.obj["kind"] != "HostedCluster" {
			continue
		}
		found = true
		spec, _ := o.obj["spec"].(map[string]interface{})
		if c, ok := spec["configuration"].(map[string]interface{}); ok {
			return c, true
		}
	}
	if !found {
		t.Fatal("no HostedCluster rendered for the hypershift example")
	}
	return nil, false
}

func TestHostedClusterDisableDefaultCatalogs(t *testing.T) {
	t.Parallel()
	if c, ok := hostedClusterOperatorHub(t, func(disc map[string]interface{}) { delete(disc, "disableDefaultCatalogs") }); ok {
		t.Errorf("spec.configuration = %v without disableDefaultCatalogs, want none", c)
	}
	for _, tc := range []struct {
		value interface{}
		want  bool
	}{{true, true}, {"true", true}, {false, false}} {
		c, ok := hostedClusterOperatorHub(t, func(disc map[string]interface{}) { disc["disableDefaultCatalogs"] = tc.value })
		if !ok {
			t.Errorf("disableDefaultCatalogs %v: no spec.configuration rendered", tc.value)
			continue
		}
		oh, _ := c["operatorhub"].(map[string]interface{})
		if got := oh["disableAllDefaultSources"]; got != tc.want {
			t.Errorf("disableDefaultCatalogs %v: disableAllDefaultSources = %v, want %v", tc.value, got, tc.want)
		}
		if len(c) != 1 || len(oh) != 1 {
			t.Errorf("disableDefaultCatalogs %v: spec.configuration = %v, want only operatorhub.disableAllDefaultSources", tc.value, c)
		}
	}
}

// topologyStubs copies tools/testdata with the Infrastructure controlPlaneTopology replaced.
func topologyStubs(t *testing.T, topology string) string {
	t.Helper()
	src := filepath.Join(repoRoot(t), "tools", "testdata")
	dst := t.TempDir()
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	replaced := false
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		if strings.Contains(s, "controlPlaneTopology: HighlyAvailable") {
			s = strings.Replace(s, "controlPlaneTopology: HighlyAvailable", "controlPlaneTopology: "+topology, 1)
			replaced = true
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if !replaced {
		t.Fatal("no Infrastructure stub with controlPlaneTopology in tools/testdata")
	}
	return dst
}

func TestDisconnectedDisableCatalogsSkipsHostedClusters(t *testing.T) {
	t.Parallel()
	on := func(cfg map[string]interface{}) {
		cfg["disconnected"].(map[string]interface{})["disableDefaultCatalogs"] = true
	}
	operatorHubs := func(dir string) int {
		n := 0
		for _, o := range runOwnedPolicies(t, "stable/disconnected-mirror", dir, on, "policy-disconnected-disable-catalogs") {
			if o.obj["kind"] == "OperatorHub" {
				n++
			}
		}
		return n
	}
	if n := operatorHubs(""); n != 1 {
		t.Errorf("standalone cluster: %d OperatorHub objects, want 1", n)
	}
	if n := operatorHubs(topologyStubs(t, "External")); n != 0 {
		t.Errorf("hosted control plane cluster: %d OperatorHub objects, want 0 (HyperShift owns it)", n)
	}
}
