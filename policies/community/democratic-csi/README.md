# democratic-csi

Deploys [democratic-csi](https://github.com/democratic-csi/democratic-csi), a Container Storage
Interface (CSI) driver for ZFS-based storage such as TrueNAS, from `config.democratic-csi`. Each
entry of `config.democratic-csi.instances` is one driver deployment: a controller `Deployment`, a
node `DaemonSet`, a `CSIDriver`, its `StorageClass` objects, optional `VolumeSnapshotClass` objects,
and the RBAC that the upstream chart creates. Several instances run side by side, for example one
for NFS and one for iSCSI.

The objects are modeled on the upstream
[democratic-csi Helm chart](https://github.com/democratic-csi/charts/tree/master/stable/democratic-csi),
chart version 0.15.1, including the `csi-grpc-proxy` sidecar, the socket paths, and the sidecar
arguments. Object names follow the chart's naming for a release whose name contains
`democratic-csi`, so an instance named `democratic-csi-nfs` renders `democratic-csi-nfs-controller`,
`democratic-csi-nfs-node`, and so on. An existing release of the chart can be adopted in place, see
[Adopting a Helm release](#adopting-a-helm-release).

The driver configuration, which holds the storage host and an SSH key or API key, is never part of
the values files and never rendered by this policy. Create it as a `Secret` out of band, for example
with External Secrets, and name it in the instance configuration. The policy only mounts it.

## Policies

| Policy | Remediation | What it does |
|---|---|---|
| `policy-democratic-csi` | `${REMEDIATION}` | Namespace, RBAC, `CSIDriver`, classes, `ConfigMap`, controller `Deployment`, and node `DaemonSet` for every instance |
| `policy-democratic-csi-test` | `inform` | Every controller replica is available, every node pod is ready, and the `CSIDriver` and classes exist |

Depend on `policy-democratic-csi-test` for "the storage driver is up". There is no dependency
between the two: gating the enforcing policy on the readiness check would deadlock. The readiness
check never names the driver configuration `Secret`, so setting it to enforce by hand cannot
create an empty one.

## Placement

Every cluster, hub or managed, with the label `autoshift.io/democratic-csi: 'true'`.
Set the label in the values files, never directly on a cluster. `placement.yaml` holds the
predicate, and both policies use it.

## Enable

Set the label and the configuration in a clusterset or cluster values file:

```yaml
hubClusterSets:
  hub:
    labels:
      democratic-csi: 'true'
    config:
      democratic-csi:
        instances:
          democratic-csi-nfs:
            csiDriverName: org.democratic-csi.nfs
            driver: freenas-api-nfs
            driverConfigSecretName: democratic-csi-nfs-driver-config
            storageClasses:
              storage-nfs:
                fsType: nfs
                mountOptions: [noatime, nfsvers=4]
```

Then create the driver configuration `Secret` in the namespace, key `driver-config-file.yaml`. Its
content is the driver configuration documented in the upstream
[examples](https://github.com/democratic-csi/democratic-csi/tree/master/examples), and its
`driver:` value must equal the instance's `driver`. A minimal NFS example against the TrueNAS API:

```yaml
driver: freenas-api-nfs
httpConnection:
  protocol: https
  host: storage.example.com
  port: 443
  apiKey: <API key>
zfs:
  datasetParentName: tank/k8s/nfs/volumes
  detachedSnapshotsDatasetParentName: tank/k8s/nfs/snapshots
nfs:
  shareHost: storage.example.com
```

```bash
oc create secret generic democratic-csi-nfs-driver-config -n democratic-csi \
  --from-file=driver-config-file.yaml=./driver-config-file.yaml
```

Until the `Secret` exists, the pods stay in `ContainerCreating` and `policy-democratic-csi-test`
reports NonCompliant.

## Configuration

`config.democratic-csi`, read from the cluster's rendered configuration. Instances, storage classes,
and snapshot classes are maps keyed by name, because AutoShift replaces lists whole when it merges
values. A cluster file can therefore change one setting of one instance without restating the
rest, and `false` drops an entry from management.

| Key | Default | Notes |
|---|---|---|
| `namespace` | `democratic-csi` | Created with the `privileged` pod security labels. Every instance runs here |
| `images.<name>` | pinned, see the following table | Overrides one image, for example to point at a mirror. A `:latest` tag is refused |
| `instances.<name>` | required | A DNS-1123 label of at most 49 characters, the prefix of every object name. `false` drops the instance from management. `{}` manages none |
| `instances.<name>.csiDriverName` | required | The CSI driver name, unique in the cluster, for example `org.democratic-csi.nfs`. It is the `provisioner` of every class of the instance and cannot change while volumes exist |
| `instances.<name>.driver` | required | The driver type, matching `driver:` in the driver configuration, for example `freenas-nfs`, `freenas-api-iscsi`, `zfs-generic-nfs`. A type containing `iscsi` mounts the host iSCSI directories, and one containing `nvmeof` mounts `/etc/nvme` |
| `instances.<name>.driverConfigSecretName` | required | The `Secret` with the key `driver-config-file.yaml`, created out of band |
| `instances.<name>.adoptHelmRelease` | `false` | `true` keeps `app.kubernetes.io/managed-by: Helm` in the labels and selectors, see [Adopting a Helm release](#adopting-a-helm-release) |
| `instances.<name>.logLevel` | `info` | `error`, `warn`, `info`, `verbose`, `debug`, or `silly` |
| `instances.<name>.extraCaCerts` | empty | PEM certificates trusted for the storage API, written to the `ConfigMap` `<name>` |
| `instances.<name>.csiDriver.attachRequired` | `true` | `CSIDriver` setting, as in the chart |
| `instances.<name>.csiDriver.podInfoOnMount` | `true` | `CSIDriver` setting, as in the chart |
| `instances.<name>.csiDriver.fsGroupPolicy` | `ReadWriteOnceWithFSType` | `None`, `File`, or `ReadWriteOnceWithFSType` |
| `instances.<name>.controller.replicas` | `1` | 1 to 9. The sidecars use leader election |
| `instances.<name>.controller.nodeSelector` | none | Added to `kubernetes.io/os: linux` |
| `instances.<name>.controller.tolerations` | none | Passed through |
| `instances.<name>.node.hostPID` | `false` | `true` for an iSCSI setup that runs `iscsiadm` through `nsenter` |
| `instances.<name>.node.mountLocaltime` | `true` | `false` drops the `/etc/localtime` host mount, which the upstream OpenShift notes recommend |
| `instances.<name>.node.nodeSelector` | none | Added to `kubernetes.io/os: linux` |
| `instances.<name>.node.tolerations` | none | Passed through. Add tolerations for every tainted node that mounts these volumes |
| `instances.<name>.node.extraEnv` | none | A list of `name` and `value` pairs for the node driver container, for example `ISCSIADM_HOST_STRATEGY` |
| `instances.<name>.storageClasses.<class>` | none | One `StorageClass`. `false` drops it from management |
| `instances.<name>.storageClasses.<class>.default` | `false` | Writes `storageclass.kubernetes.io/is-default-class` as `"true"` or `"false"` |
| `instances.<name>.storageClasses.<class>.reclaimPolicy` | `Delete` | `Delete` or `Retain` |
| `instances.<name>.storageClasses.<class>.allowVolumeExpansion` | `true` | |
| `instances.<name>.storageClasses.<class>.volumeBindingMode` | `Immediate` | `Immediate` or `WaitForFirstConsumer` |
| `instances.<name>.storageClasses.<class>.fsType` | none | Written as `parameters.fsType`, for example `nfs`, `ext4`, `xfs` |
| `instances.<name>.storageClasses.<class>.mountOptions` | none | A list of strings |
| `instances.<name>.storageClasses.<class>.parameters` | none | Passed through as strings |
| `instances.<name>.volumeSnapshotClasses.<class>` | none | One `VolumeSnapshotClass`. `false` drops it from management |
| `instances.<name>.volumeSnapshotClasses.<class>.default` | `false` | Writes `snapshot.storage.kubernetes.io/is-default-class` |
| `instances.<name>.volumeSnapshotClasses.<class>.deletionPolicy` | `Delete` | `Delete` or `Retain` |
| `instances.<name>.volumeSnapshotClasses.<class>.parameters` | none | Passed through as strings, for example `detachedSnapshots: 'true'` |

Default images, the versions of chart 0.15.1 with the driver pinned to a release:

| `images` key | Image |
|---|---|
| `driver` | `ghcr.io/democratic-csi/democratic-csi:v1.9.5` |
| `csiProxy` | `ghcr.io/democratic-csi/csi-grpc-proxy:v0.5.7` |
| `attacher` | `registry.k8s.io/sig-storage/csi-attacher:v4.4.0` |
| `provisioner` | `registry.k8s.io/sig-storage/csi-provisioner:v3.6.0` |
| `resizer` | `registry.k8s.io/sig-storage/csi-resizer:v1.9.0` |
| `snapshotter` | `registry.k8s.io/sig-storage/csi-snapshotter:v8.2.1` |
| `nodeDriverRegistrar` | `registry.k8s.io/sig-storage/csi-node-driver-registrar:v2.9.0` |
| `cleanup` | `docker.io/busybox:1.37.0` |

The chart's default driver tag is `latest`. This policy pins `v1.9.5` instead, so an image pull never
changes the driver version without a change in git. The default images are listed in
`scripts/known-additional-images.json`, so the generated `ImageSetConfiguration` mirrors them for a
disconnected cluster when a clusterset values file sets `democratic-csi: 'true'`. Keep that list in
step with the defaults when changing them.

Any invalid key or value fails the hub template for that cluster with a message naming the key, and
nothing is applied. Two instances with the same `csiDriverName`, and a `StorageClass` or
`VolumeSnapshotClass` name used by two instances, are errors too.

## Adopting a Helm release

An existing installation of the upstream chart can be taken over without uninstalling it. The
`Deployment` and `DaemonSet` selectors are immutable, and the chart puts
`app.kubernetes.io/managed-by: Helm` in them, so the instance must render exactly those selectors:

1. Name the instance after the Helm release. A release `democratic-csi-nfs` becomes the instance
   `democratic-csi-nfs`, so every object name and the `app.kubernetes.io/instance` label match.
   Only a release whose name contains `democratic-csi` can be adopted: for any other name the chart
   appends `-democratic-csi` to the object names but not to the instance label, and the policy
   renders one name for both.
2. Set `adoptHelmRelease: true`.
3. Copy `csiDriverName`, every storage class with its exact `parameters`, `mountOptions`,
   `reclaimPolicy`, and `volumeBindingMode`, and every snapshot class from the release values.
   `StorageClass` parameters are immutable: a difference leaves the policy NonCompliant with an
   update error and changes nothing.
4. Set `driverConfigSecretName` to the `Secret` the release uses: `<release>-driver-config` when
   the chart created it, or the release's `driver.existingConfigSecret`.

Enforcing the policy then updates the objects in place. The pod template changes, because the
images are pinned and the Helm checksum annotations are dropped, so the controller rolls once and
the node pods restart one node at a time. Mounted volumes stay mounted while a node pod restarts.
After that, the Helm release metadata (the `meta.helm.sh/*` annotations, the `helm.sh/chart` label,
and the release `Secret` objects `sh.helm.release.v1.<release>.v*`) is left behind. Delete the
release `Secret` objects so that nobody runs `helm upgrade` or `helm uninstall` against objects the
policy now owns. Do not run `helm uninstall`: it deletes the objects.

## iSCSI and NVMe-oF nodes

An iSCSI driver needs `iscsid` running on every node that mounts its volumes. On Red Hat Enterprise
Linux CoreOS, enable it with a `MachineConfig`, which this policy does not create. The node pod runs
`iscsiadm` on the host by default. Set `node.hostPID: true` and `node.extraEnv` only for a host
strategy that needs them, as the upstream README describes.

## Behavior

- **Compliance types.** The `Deployment`, the `DaemonSet`, the two `ClusterRole` objects, and the
  `ConfigMap` are `mustonlyhave` for their content and `musthave` for metadata. A changed argument,
  a removed volume, or a removed rule is therefore replaced, not merged, while labels and annotations
  set by other tools stay. A pod template annotation that the policy does not render, such as the
  one `oc rollout restart` adds, is removed again, which rolls the pods a second time. Delete pods
  to restart them instead. Everything else is `musthave`.
- **Nothing is deleted.** An instance or class removed from the configuration, or set to `false`,
  stays on the cluster. Delete it by hand after its volumes are gone.
- **Privileged pods.** The node pods are privileged and use the host network, IPC, and paths, as
  the chart requires. The namespace carries the `privileged` pod security labels, and the
  `RoleBinding` `system:openshift:scc:privileged` grants the `privileged` security context
  constraint to the controller and node service accounts of every instance.
- **Snapshots.** A `VolumeSnapshotClass` needs the snapshot CRDs and controller, which OpenShift
  provides.
- **Default class.** Every rendered `StorageClass` carries `storageclass.kubernetes.io/is-default-class`.
  When another policy also sets that annotation on every class, such as the
  `odf-default-storageclass` label of the OpenShift Data Foundation policy, keep `default` in step
  with it, or the two policies overwrite each other on every evaluation.
- **Existing SCC binding.** A `RoleBinding` named `system:openshift:scc:privileged` that already
  exists in the namespace, for example one created by `oc adm policy add-scc-to-user`, is merged:
  the instance service accounts are added and any other subjects stay.

## Verify

```bash
oc get policy -A | grep democratic-csi
oc get deploy,ds,pods -n democratic-csi
oc get csidriver,storageclass | grep -i democratic
oc get csinode -o custom-columns=NODE:.metadata.name,DRIVERS:.spec.drivers[*].name
```

## Layout

```
democratic-csi/
  kustomization.yaml            # entry point: generators: [policy-generator-config.yaml]
  policy-generator-config.yaml  # the PolicyGenerator: policy graph, remediation, evaluation interval
  placement.yaml                # Placement predicate and tolerations
  manifests/
    democratic-csi.yaml         # object-templates-raw: validation and every object of every instance
  test/
    democratic-csi-ready.yaml   # object-templates-raw: inform readiness checks
```

## Test locally

```bash
# Render this directory as the repo-server CMP does (needs: make install-policy-generator)
scripts/pg-render.sh policies/community/democratic-csi

# Full validation: render, hub and spoke template resolution, label contract, scenarios
make test
```

`tools/testdata/scenarios/democratic-csi-adopt-helm-release` renders the policies with the label
set and an adopted release, and `tools/internal/resolver/democratic_csi_test.go` checks that every
invalid key fails the hub template with a message naming it.
