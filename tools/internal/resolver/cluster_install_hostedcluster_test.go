//go:build integration

package resolver

// The HostedCluster of cluster-install must never be recreated: deleting it destroys the hosted
// cluster. HyperShift writes immutable fields (clusterID, infraID) after creation, so mustonlyhave
// fails every update, and recreateOption then turns that failure into delete and create.

import (
	"testing"
)

func TestClusterInstallHostedClusterNeverRecreated(t *testing.T) {
	t.Parallel()
	res := ownedPolicyResultConfigs(t, "stable/cluster-install", "", nil)
	if res.Err != nil || !res.ResolveOK || len(res.SpokeWarns) > 0 || len(res.YAMLErrors) > 0 {
		t.Fatalf("cluster-install did not resolve: err=%v warns=%v spoke=%v yaml=%v", res.Err, res.ResolveWarns, res.SpokeWarns, res.YAMLErrors)
	}
	found := 0
	for _, o := range policyObjects(t, res.ResolvedYAML, "policy-cluster-install-hypershift") {
		if o.obj["kind"] != "HostedCluster" {
			continue
		}
		found++
		if o.complianceType != "musthave" {
			t.Errorf("HostedCluster complianceType = %s, want musthave", o.complianceType)
		}
		if v, ok := o.item["recreateOption"]; ok {
			t.Errorf("HostedCluster carries recreateOption: %v", v)
		}
	}
	if found == 0 {
		t.Fatal("no HostedCluster rendered for the hypershift cluster-install example")
	}
}
