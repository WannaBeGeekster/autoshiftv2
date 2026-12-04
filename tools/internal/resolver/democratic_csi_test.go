//go:build integration

package resolver

// Every invalid config.democratic-csi input must fail the hub template of policy-democratic-csi with
// a message naming the key, so nothing reaches a cluster. The rendered objects, including adoption
// of a Helm release, are covered by tools/testdata/scenarios/democratic-csi-adopt-helm-release; a
// scenario cannot cover this, because any hub error fails it.

import (
	"path/filepath"
	"strings"
	"testing"

	sigsyaml "sigs.k8s.io/yaml"
)

const dcsiPolicy = "policy-democratic-csi"

// dcsiHubErr resolves policy-democratic-csi with config.democratic-csi replaced (deleted when dc is
// nil) and returns its hub template errors, "" when it resolved.
func dcsiHubErr(t *testing.T, rendered string, configs *ExampleConfigs, dc interface{}) string {
	t.Helper()
	cloned := deepCloneConfigs(configs)
	if dc == nil {
		delete(cloned.HubConfig, "democratic-csi")
	} else {
		cloned.HubConfig["democratic-csi"] = dc
	}
	ctx := HubContext{ManagedClusterName: "lint-cluster", ManagedClusterLabels: map[string]string{}}
	cms, err := GenerateSyntheticConfigMaps(cloned, ctx.ManagedClusterName, "policies-autoshift")
	if err != nil {
		t.Fatalf("GenerateSyntheticConfigMaps: %v", err)
	}
	hubR, err := NewResolver(cms)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	for _, doc := range splitYAMLDocuments(rendered) {
		var obj map[string]interface{}
		if sigsyaml.Unmarshal([]byte(doc), &obj) != nil || obj["kind"] != "Policy" {
			continue
		}
		if name, _ := nestedString(obj, "metadata", "name"); name == dcsiPolicy {
			return strings.Join(hubR.ResolvePolicy(doc, ctx).Errors, "; ")
		}
	}
	t.Fatalf("no Policy %s", dcsiPolicy)
	return ""
}

func TestDemocraticCsi_InvalidInput(t *testing.T) {
	root := repoRoot(t)
	configs, err := ExtractExampleConfigs(filepath.Join(root, "autoshift", "values"))
	if err != nil {
		t.Fatalf("ExtractExampleConfigs: %v", err)
	}
	if _, ok := configs.HubConfig["democratic-csi"].(map[string]interface{}); !ok {
		t.Fatal("_example.yaml config.democratic-csi is missing")
	}
	rendered, err := KustomizeBuild(filepath.Join(root, "policies", "community", "democratic-csi"))
	if err != nil {
		t.Fatalf("kustomize build: %v", err)
	}

	if got := dcsiHubErr(t, rendered, configs, configs.HubConfig["democratic-csi"]); got != "" {
		t.Fatalf("the example config fails: %s", got)
	}

	instance := func(mutate func(i map[string]interface{})) map[string]interface{} {
		i := map[string]interface{}{
			"csiDriverName":          "org.democratic-csi.nfs",
			"driver":                 "freenas-nfs",
			"driverConfigSecretName": "nfs-config",
		}
		mutate(i)
		return map[string]interface{}{"instances": map[string]interface{}{"nfs": i}}
	}
	cases := []struct {
		name string
		dc   interface{}
		want string
	}{
		{"missing", nil, "config.democratic-csi is not set"},
		{"no instances", map[string]interface{}{}, "instances: is not set"},
		{"unknown top key", map[string]interface{}{"instances": map[string]interface{}{}, "foo": 1}, `"foo": unknown key`},
		{"latest image", map[string]interface{}{"instances": map[string]interface{}{}, "images": map[string]interface{}{"driver": "ghcr.io/democratic-csi/democratic-csi:latest"}}, "images.driver: the latest tag is not allowed"},
		{"unknown image key", map[string]interface{}{"instances": map[string]interface{}{}, "images": map[string]interface{}{"sidecar": "example.com/x:v1"}}, `images: key "sidecar"`},
		{"bad instance name", map[string]interface{}{"instances": map[string]interface{}{"Bad_Name": map[string]interface{}{}}}, `instances: "Bad_Name" is not a DNS-1123 label`},
		{"no csi name", instance(func(i map[string]interface{}) { delete(i, "csiDriverName") }), "instances.nfs.csiDriverName: is required"},
		{"bad driver", instance(func(i map[string]interface{}) { i["driver"] = "ceph" }), "instances.nfs.driver: is required and must be one of"},
		{"no secret", instance(func(i map[string]interface{}) { delete(i, "driverConfigSecretName") }), "instances.nfs.driverConfigSecretName: is required"},
		{"unknown instance key", instance(func(i map[string]interface{}) { i["password"] = "x" }), `instances.nfs.key "password" is not one of`},
		{"adopt not bool", instance(func(i map[string]interface{}) { i["adoptHelmRelease"] = "yes" }), "adoptHelmRelease: is not true or false"},
		{"bad log level", instance(func(i map[string]interface{}) { i["logLevel"] = "trace" }), "logLevel: is not one of"},
		{"bad replicas", instance(func(i map[string]interface{}) { i["controller"] = map[string]interface{}{"replicas": 0} }), "controller.replicas: is not a whole number"},
		{"bad env", instance(func(i map[string]interface{}) {
			i["node"] = map[string]interface{}{"extraEnv": []interface{}{map[string]interface{}{"name": "A", "valueFrom": map[string]interface{}{}}}}
		}), "node.extraEnv: every entry must be a map with exactly a name and a string value"},
		{"bad reclaim", instance(func(i map[string]interface{}) {
			i["storageClasses"] = map[string]interface{}{"sc": map[string]interface{}{"reclaimPolicy": "Recycle"}}
		}), "storageClasses.sc.reclaimPolicy: is not Delete or Retain"},
		{"fsType twice", instance(func(i map[string]interface{}) {
			i["storageClasses"] = map[string]interface{}{"sc": map[string]interface{}{"fsType": "nfs", "parameters": map[string]interface{}{"fsType": "nfs"}}}
		}), "storageClasses.sc: set fsType or parameters.fsType, not both"},
		{"duplicate driver", map[string]interface{}{"instances": map[string]interface{}{
			"a": map[string]interface{}{"csiDriverName": "org.example.nfs", "driver": "freenas-nfs", "driverConfigSecretName": "a"},
			"b": map[string]interface{}{"csiDriverName": "org.example.nfs", "driver": "freenas-nfs", "driverConfigSecretName": "b"},
		}}, "instances.b.csiDriverName: org.example.nfs is also the CSI driver name of instance a"},
		{"duplicate class", map[string]interface{}{"instances": map[string]interface{}{
			"a": map[string]interface{}{"csiDriverName": "org.example.a", "driver": "freenas-nfs", "driverConfigSecretName": "a", "storageClasses": map[string]interface{}{"sc": map[string]interface{}{}}},
			"b": map[string]interface{}{"csiDriverName": "org.example.b", "driver": "freenas-nfs", "driverConfigSecretName": "b", "storageClasses": map[string]interface{}{"sc": map[string]interface{}{}}},
		}}, "instances.b.storageClasses.sc: is also a StorageClass of instance a"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := dcsiHubErr(t, rendered, configs, c.dc)
			if !strings.Contains(got, c.want) {
				t.Errorf("hub error = %q, want it to contain %q", got, c.want)
			}
		})
	}
}
