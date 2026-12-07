# CIFS/SMB CSI Driver Operator policy

Installs the Red Hat CIFS/SMB CSI Driver Operator, turns on the driver it manages, and optionally
creates StorageClasses for SMB shares. Persistent volumes backed by the driver mount CIFS/SMB shares
from Windows file servers, Samba, and other SMB-compatible storage, with `ReadWriteMany` access.

## Status

Validated on OpenShift Container Platform 4.22: the operator CSV reaches `Succeeded`, the policy
creates the `ClusterCSIDriver`, the controller and node pods become ready on every node, and an
existing static SMB persistent volume mounts through the driver.

Dynamic provisioning through a StorageClass from `config.smb-csi-driver.storageClasses` is not yet
validated on a live cluster. The StorageClass rendering is covered by the validation suite and the
`smb-csi-driver` scenario only.

## Why the stable tier

The operator is published by Red Hat in the `redhat-operators` catalog, is supported under
OpenShift Container Platform and OpenShift Platform Plus subscriptions, and follows the OpenShift
release versioning. Policies for Red Hat supported operators live in `policies/stable/`.

## What it deploys

| Policy | Action | What it does |
|---|---|---|
| `policy-smb-csi-driver-operator-install` | enforce | `OperatorPolicy` for `smb-csi-driver-operator` in `openshift-cluster-csi-drivers` |
| `policy-smb-csi-driver-operator-test` | inform | The operator CSV reports `Succeeded` |
| `policy-smb-csi-driver-config` | enforce | `ClusterCSIDriver` `smb.csi.k8s.io` with `managementState: Managed` |
| `policy-smb-csi-driver-test` | inform | The driver is running: `ClusterCSIDriver` conditions, controller Deployment, node DaemonSet |
| `policy-smb-csi-driver-storage-classes` | enforce | StorageClasses from `config.smb-csi-driver.storageClasses`, if any |

Each policy depends on the one above it, and a dependency must report Compliant before the next
policy is evaluated:

```
operator-install -> operator-test -> config -> test -> storage-classes
```

- The `ClusterCSIDriver` waits on the CSV, because the operator only acts on it once running.
- The StorageClasses wait on the running driver, so a claim made against a new class is provisioned
  at once instead of retrying. They are a separate policy so that an invalid entry in values, which
  fails the hub template, cannot hold back the driver.

### Install namespace and OperatorGroup

The operator supports only the `AllNamespaces` install mode, and Red Hat documents installing it
into `openshift-cluster-csi-drivers`. That namespace exists on every cluster and belongs to the
cluster storage operator, so this policy never creates, labels, or deletes it: the
`operator-install` kustomization drops the namespace that the shared `components/operator-install`
chart would otherwise emit.

The `OperatorPolicy` reuses an `OperatorGroup` that already exists in the namespace, for example one
created by another CSI driver operator, and otherwise creates an `AllNamespaces` one named
`openshift-cluster-csi-drivers`. It never creates a second one, which would stop Operator Lifecycle
Manager from installing anything in that namespace.

### The ClusterCSIDriver

Installing the operator alone deploys no driver. The operator waits for a `ClusterCSIDriver` named
`smb.csi.k8s.io`, then deploys the controller Deployment `smb-csi-driver-controller`, the node
DaemonSet `smb-csi-driver-node`, and the `smb.csi.k8s.io` `CSIDriver` object. The policy creates it
with `musthave`, so fields that the operator or an administrator sets, such as `logLevel`, are left
alone. The operator creates no StorageClass.

## Enable on clusters

Labels are defined in values files only, never directly on managed clusters. The `cluster-labels`
policy propagates them.

```yaml
hubClusterSets:
  hub:
    labels:
      smb-csi-driver: 'true'
      smb-csi-driver-subscription-name: smb-csi-driver-operator
      smb-csi-driver-channel: stable
      smb-csi-driver-source: redhat-operators
      smb-csi-driver-source-namespace: openshift-marketplace
      # smb-csi-driver-version: 'smb-csi-driver-operator.vX.Y.Z'
```

| Label | Default | Notes |
|---|---|---|
| `smb-csi-driver` | not set | `'true'` enables this policy |
| `smb-csi-driver-subscription-name` | `smb-csi-driver-operator` | Operator Lifecycle Manager package name |
| `smb-csi-driver-channel` | `stable` | Operator channel |
| `smb-csi-driver-source` | `redhat-operators` | Catalog source. With `disconnected-mirror: 'true'` the `mirror-catalog-suffix` is appended |
| `smb-csi-driver-source-namespace` | `openshift-marketplace` | Catalog namespace |
| `smb-csi-driver-version` | not set | Pins a CSV, which sets manual approval through `startingCSV` and `versions` |

`config.smb-csi-driver.versions` and `config.smb-csi-driver.startingCSV` pin a list of allowed CSVs
in place of the version label, the same as other operator policies.

### Another driver that registers smb.csi.k8s.io

The CSI driver name `smb.csi.k8s.io` can be registered by only one driver on a cluster. If another
driver already registers it, for example the upstream
[kubernetes-csi/csi-driver-smb](https://github.com/kubernetes-csi/csi-driver-smb), remove that driver
before you enable this policy, including its `CSIDriver` object, which the operator cannot adopt.

Existing persistent volumes that name `smb.csi.k8s.io` keep working with the new driver, and their
`nodeStageSecretRef` Secrets must stay in place. A volume that is in use on a node must be fully
unstaged before the new node plugin can stage it, so scale every workload that mounts such a volume
to zero, and wait until its pods are gone, before you remove the old driver. Otherwise the kubelet
still treats the volume as staged, and a pod that starts on that node later sees an empty directory
on the local disk in place of the share, without an error. After the cutover, check that the mount
type inside a consuming pod is `cifs`.

## StorageClasses

StorageClasses are optional and come from `config.smb-csi-driver.storageClasses`, a map keyed by
StorageClass name. A map rather than a list lets a cluster file override or drop one class without
restating the others.

```yaml
config:
  smb-csi-driver:
    storageClasses:
      smb-example:
        source: //smb.example.com/share    # required, //<server>/<share>
        subDir: team-a                     # optional, a directory under the share
        secretRef:                         # required
          name: smb-credentials
          namespace: smb-secrets
        mountOptions:                      # optional, passed through as given
          - dir_mode=0777
          - file_mode=0777
          - vers=3.0
        reclaimPolicy: Delete              # optional, Delete (default) or Retain
        volumeBindingMode: Immediate       # optional, Immediate (default) or WaitForFirstConsumer
      old-class: false                     # false: not managed
```

| Key | Required | Rendered as |
|---|---|---|
| `source` | yes | `parameters.source` |
| `subDir` | no | `parameters.subDir` |
| `secretRef.name`, `secretRef.namespace` | yes | The provisioner and node-stage secret parameters, both pointing at the same Secret |
| `mountOptions` | no | `mountOptions` |
| `reclaimPolicy` | no | `reclaimPolicy`, default `Delete` |
| `volumeBindingMode` | no | `volumeBindingMode`, default `Immediate` |

Every entry is validated on the hub. An unknown key, a missing `source` or `secretRef`, or a value
outside the allowed set fails the hub template with every error listed, and no StorageClass is
changed until it is fixed.

The Secret is never managed by this policy. Create it on each cluster, for example through the
External Secrets Operator, with the keys `username` and `password`, and `domain` for a domain
account:

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: smb-credentials
  namespace: smb-secrets
type: Opaque
stringData:
  username: <username>
  password: <password>
```

StorageClass parameters, `mountOptions`, and `reclaimPolicy` cannot be changed on a live object. After
changing one in values, delete the StorageClass by hand and the policy creates it again. Persistent
volumes that already exist keep the values they were provisioned with. A class removed from values is
not deleted.

## Removing the driver

This policy does not prune. After setting `smb-csi-driver: 'false'`, remove the driver by hand: set
the `ClusterCSIDriver` to `managementState: Removed`, wait for the controller and node pods to go,
then delete the `ClusterCSIDriver`, the Subscription and CSV in `openshift-cluster-csi-drivers`, and
the `CSIDriver` `smb.csi.k8s.io`. Leave the `OperatorGroup` in place when another operator in that
namespace uses it.

## Troubleshooting

- **Nothing installs, and no smb-csi-driver policy is on the cluster**: check the labels with
  `oc get managedcluster <cluster> --show-labels`. `smb-csi-driver: 'true'` is needed.
- **The CSV never succeeds**: `oc get subscription,installplan -n openshift-cluster-csi-drivers` and
  `oc get operatorgroup -n openshift-cluster-csi-drivers`. More than one `OperatorGroup` in the
  namespace blocks Operator Lifecycle Manager.
- **The driver test stays NonCompliant**: `oc get clustercsidriver smb.csi.k8s.io -o yaml` shows the
  operator conditions. `oc get deploy -n openshift-cluster-csi-drivers` lists the operator
  Deployment, whose log explains why the driver is not deployed. A `CSIDriver` `smb.csi.k8s.io` left
  by another driver also blocks it; see
  [Another driver that registers smb.csi.k8s.io](#another-driver-that-registers-smbcsik8sio).
- **A mount fails**: check that the Secret named in the StorageClass or `nodeStageSecretRef` exists
  with the right keys, and that nodes reach the server on port 445. The driver does not support
  Kerberos, Windows Distributed File System, or reaching the server through an HTTP proxy, and with
  FIPS mode enabled NTLM authentication fails.

Check the state of each step:

```bash
oc get policy -n policies-autoshift | grep smb-csi-driver
oc get csv -n openshift-cluster-csi-drivers | grep smb-csi-driver-operator
oc get clustercsidriver smb.csi.k8s.io -o jsonpath='{range .status.conditions[*]}{.type}={.status}{"\n"}{end}'
oc get deploy,ds -n openshift-cluster-csi-drivers | grep smb-csi-driver
```

## Test locally

```bash
# Render the policy exactly as the CMP and CI do (needs: make install-policy-generator)
KUSTOMIZE_PLUGIN_HOME=$PWD/.tools/kustomize-plugin .tools/kustomize build \
  --enable-alpha-plugins --enable-helm --load-restrictor LoadRestrictionsNone \
  policies/stable/smb-csi-driver

# Full validation, including the smb-csi-driver scenario
make test
```

The `${POLICY_NAMESPACE}`, `${REMEDIATION}`, `${EVAL_COMPLIANT}`, and `${EVAL_NONCOMPLIANT}` tokens in
`policy-generator-config.yaml`, `placement.yaml`, and `manifests/operator-install/kustomization.yaml`
are substituted by the repository server plugin before `kustomize build` runs.

## References

- [CIFS/SMB CSI Driver Operator, OpenShift Container Platform storage documentation](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/storage/using-container-storage-interface-csi)
- [Operator source, openshift/csi-operator](https://github.com/openshift/csi-operator)
- [AutoShift developer guide](../../../docs/developer-guide.md)
