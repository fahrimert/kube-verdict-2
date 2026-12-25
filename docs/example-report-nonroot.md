# KubeVerdict report 20261225-153150-d6f5d6

| Candidate | Verdict | Reason |
|---|---|---|
| patch-c | **FAIL** | the patched container is not allowed to start: container has runAsNonRoot and image will run as root; the baseline did start |
| patch-d | **PASS** | the finding is fixed and the application passed every check that ran |
| patch-e | **FAIL** | the patch causes a new finding: require-run-as-non-root-user |

PASS means that the checks in this report passed under the recorded test conditions. It does not prove that a patch is safe in another environment.

## Checks

| Case | Patch applied | Target policy | Ready | Exit code | Smoke test |
|---|---|---|---|---|---|
| baseline | passed | failed | passed | 0 | passed |
| patch-c | passed | passed | failed | 0 | unknown |
| patch-d | passed | passed | passed | 0 | passed |
| patch-e | passed | passed | passed | 0 | passed |

The baseline is expected to fail the security check: that is the finding to fix.

## Policies

- Target: `require-run-as-nonroot`
- Evaluated: Kyverno v1.20.0 with 20 policies, SHA-256 7fb9dcf3300a8f20021a1d805ea26c5904f79342023d14c86982ec105353b732

| Policy | baseline | patch-c | patch-d | patch-e |
|---|---|---|---|---|
| `require-run-as-nonroot` | violated | passed | passed | passed |
| `require-ro-rootfs` | violated | violated | violated | violated |
| `require-run-as-non-root-user` | passed | passed | passed | violated |

Policies that no case violates are not listed. A policy that only a candidate violates is a new finding and leads to FAIL.

## Case: baseline

- Namespace: `kube-verdict-2-baseline`
- Duration: 1.2s
- Pod: `demo-5d54667fb8-szmhh`, phase Running, 0 restarts
- `demo` ran as root
- Image of `demo`: `docker.io/library/import-2026-12-25@sha256:e23aabf3a8001956d06455fe2a6ef97ed588ed577c21fb8ba4e9736d7cebe438`
- Containers with a writable root filesystem: demo
- Violates `require-ro-rootfs`: Root filesystem must be read-only.
- Violates `require-run-as-nonroot`: Running as root is not allowed. Every container (spec.containers[*], spec.initContainers[*], and spec.ephemeralContainers[*]) must set securityContext.runAsNonRoot to `true`, or inherit `true` from spec.securityContext.runAsNonRoot. Neither spec.securityContext.runAsNonRoot nor container-level securityContext.runAsNonRoot may be set to `false`, unless the Pod sets spec.hostUsers to `false`.
- Smoke test: the application returned the value it was sent

Log of `demo`:

    2026/12/25 15:32:19 demo: listening on :8080

Events:

    Normal Scheduled: Successfully assigned kube-verdict-2-baseline/demo-5d54667fb8-szmhh to kube-verdict-2-20261225-153150-d6f5d6-control-plane
    Normal Pulled: Container image "kube-verdict-2/demo-root:dev" already present on machine and can be accessed by the pod
    Normal Created: Container created
    Normal Started: Container started
    Normal SuccessfulCreate: Created pod: demo-5d54667fb8-szmhh
    Normal ScalingReplicaSet: Scaled up replica set demo-5d54667fb8 from 0 to 1

## Case: patch-c

- Namespace: `kube-verdict-2-candidate-1`
- Duration: 2.2s
- Pod: `demo-7f7df5c899-94225`, phase Pending, 0 restarts
- Not started by Kubernetes: container has runAsNonRoot and image will run as root
- Containers with a writable root filesystem: demo
- Violates `require-ro-rootfs`: Root filesystem must be read-only.

Events:

    Normal ScalingReplicaSet: Scaled up replica set demo-7f7df5c899 from 0 to 1
    Normal Scheduled: Successfully assigned kube-verdict-2-candidate-1/demo-7f7df5c899-94225 to kube-verdict-2-20261225-153150-d6f5d6-control-plane
    Normal Pulled: Container image "kube-verdict-2/demo-root:dev" already present on machine and can be accessed by the pod
    Warning Failed: Error: container has runAsNonRoot and image will run as root (pod: "demo-7f7df5c899-94225_kube-verdict-2-candidate-1(e6397b66-7159-44b7-a803-d7fe769835cc)", container: demo)
    Normal SuccessfulCreate: Created pod: demo-7f7df5c899-94225

## Case: patch-d

- Namespace: `kube-verdict-2-candidate-2`
- Duration: 2.6s
- Pod: `demo-5857c988d9-kj4m9`, phase Running, 0 restarts
- `demo` ran as user 65532
- Image of `demo`: `docker.io/library/import-2026-12-25@sha256:e23aabf3a8001956d06455fe2a6ef97ed588ed577c21fb8ba4e9736d7cebe438`
- Containers with a writable root filesystem: demo
- Violates `require-ro-rootfs`: Root filesystem must be read-only.
- Smoke test: the application returned the value it was sent

Log of `demo`:

    2026/12/25 15:32:24 demo: listening on :8080

Events:

    Normal Scheduled: Successfully assigned kube-verdict-2-candidate-2/demo-5857c988d9-kj4m9 to kube-verdict-2-20261225-153150-d6f5d6-control-plane
    Normal SuccessfulCreate: Created pod: demo-5857c988d9-kj4m9
    Normal ScalingReplicaSet: Scaled up replica set demo-5857c988d9 from 0 to 1
    Normal Pulled: Container image "kube-verdict-2/demo-root:dev" already present on machine and can be accessed by the pod
    Normal Created: Container created
    Normal Started: Container started

## Case: patch-e

- Namespace: `kube-verdict-2-candidate-3`
- Duration: 2.6s
- Pod: `demo-cb5b9f5f4-n9vgb`, phase Running, 0 restarts
- `demo` ran as user 65532
- Image of `demo`: `docker.io/library/import-2026-12-25@sha256:e23aabf3a8001956d06455fe2a6ef97ed588ed577c21fb8ba4e9736d7cebe438`
- Containers with a writable root filesystem: demo
- Violates `require-ro-rootfs`: Root filesystem must be read-only.
- Violates `require-run-as-non-root-user`: Running as root is not allowed. The field spec.securityContext.runAsUser must be unset or set to a number greater than zero, unless the Pod sets spec.hostUsers to `false`.
- Smoke test: the application returned the value it was sent

Log of `demo`:

    2026/12/25 15:32:26 demo: listening on :8080

Events:

    Normal Scheduled: Successfully assigned kube-verdict-2-candidate-3/demo-cb5b9f5f4-n9vgb to kube-verdict-2-20261225-153150-d6f5d6-control-plane
    Normal Pulled: Container image "kube-verdict-2/demo-root:dev" already present on machine and can be accessed by the pod
    Normal Created: Container created
    Normal SuccessfulCreate: Created pod: demo-cb5b9f5f4-n9vgb
    Normal ScalingReplicaSet: Scaled up replica set demo-cb5b9f5f4 from 0 to 1
    Normal Started: Container started

## Conditions

- Started: 2026-12-25T15:31:50Z
- Finished: 2026-12-25T15:32:30Z
- Cluster: `kube-verdict-2-20261225-153150-d6f5d6`
- Kubernetes: v1.36.4
- Pod Security Standard of the test namespaces: baseline
- Kind: 0.33.0, node image `kindest/node:v1.36.4@sha256:099e049362a1526b2db71494e1947aae99bd16290d7c895f2b7ea312e3cbfaed`
- baseline: `demo/manifests/baseline-root.yaml`, SHA-256 `9a37e8fdee39b492bded9f7364b74149195d5de3e9f60d332ed5f29fd26059a7`
- service: `demo/manifests/service.yaml`, SHA-256 `ea6a36fde077a76802131c8bddb0383195d25cda090c5e76491e8faff9d40f1c`
- patch: `demo/manifests/patch-c.yaml`, SHA-256 `a390292bfb0e699873cacf1add70ef82f7ee573cc0a29edbc69370ac461e8ccb`
- patch: `demo/manifests/patch-d.yaml`, SHA-256 `b84c12c99eb4cda7110d1ad85738e7b9e3d3c45866627cba855ceb708afcdae2`
- patch: `demo/manifests/patch-e.yaml`, SHA-256 `2b2ee3ab889c22543e2da702c03b781fd3fe60a987700f22dec40b146aa565fb`
- Not run: resilience, resource cost
- Cleanup: the test cluster was deleted
