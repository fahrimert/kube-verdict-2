# KubeVerdict report 20261222-200740-1120d9

| Candidate | Verdict | Reason |
|---|---|---|
| patch-a | **FAIL** | the application exited with code 1; the baseline did not |
| patch-b | **PASS** | the finding is fixed and the application passed every check that ran |

PASS means that the checks in this report passed under the recorded test conditions. It does not prove that a patch is safe in another environment.

## Checks

| Case | Patch applied | Security setting | Ready | Exit code | Smoke test |
|---|---|---|---|---|---|
| baseline | passed | failed | passed | 0 | passed |
| patch-a | passed | passed | failed | 1 | unknown |
| patch-b | passed | passed | passed | 0 | passed |

The baseline is expected to fail the security check: that is the finding to fix.

## Case: baseline

- Namespace: `kube-verdict-2-baseline`
- Duration: 600ms
- Pod: `demo-79fffb7848-d9786`, phase Running, 0 restarts
- Image of `demo`: `docker.io/library/import-2026-12-22@sha256:a8fef2dc3ab0a469c0cde77bab321e8da8a7c9c1f440a8b88bdc67889aeb21b3`
- Containers with a writable root filesystem: demo
- Smoke test: the application returned the value it was sent

Log of `demo`:

    2026/12/22 20:08:11 demo: listening on :8080

Events:

    Normal Scheduled: Successfully assigned kube-verdict-2-baseline/demo-79fffb7848-d9786 to kube-verdict-2-20261222-200740-1120d9-control-plane
    Normal Pulled: Container image "kube-verdict-2/demo:dev" already present on machine and can be accessed by the pod
    Normal Created: Container created
    Normal SuccessfulCreate: Created pod: demo-79fffb7848-d9786
    Normal ScalingReplicaSet: Scaled up replica set demo-79fffb7848 from 0 to 1
    Normal Started: Container started

## Case: patch-a

- Namespace: `kube-verdict-2-candidate-1`
- Duration: 3.4s
- Pod: `demo-69568585d5-2r75z`, phase Running, 1 restarts
- Image of `demo`: `docker.io/library/import-2026-12-22@sha256:a8fef2dc3ab0a469c0cde77bab321e8da8a7c9c1f440a8b88bdc67889aeb21b3`

Log of `demo`:

    2026/12/22 20:08:12 demo: write startup file: open /tmp/kube-verdict-2-demo.started: read-only file system

Events:

    Normal Scheduled: Successfully assigned kube-verdict-2-candidate-1/demo-69568585d5-2r75z to kube-verdict-2-20261222-200740-1120d9-control-plane
    Normal SuccessfulCreate: Created pod: demo-69568585d5-2r75z
    Normal ScalingReplicaSet: Scaled up replica set demo-69568585d5 from 0 to 1
    Normal Pulled: Container image "kube-verdict-2/demo:dev" already present on machine and can be accessed by the pod
    Normal Created: Container created
    Normal Started: Container started
    Warning Unhealthy: Readiness probe failed: Get "http://10.244.0.6:8080/healthz": dial tcp 10.244.0.6:8080: connect: connection refused

## Case: patch-b

- Namespace: `kube-verdict-2-candidate-2`
- Duration: 1.2s
- Pod: `demo-5d5689b446-89dst`, phase Running, 0 restarts
- Image of `demo`: `docker.io/library/import-2026-12-22@sha256:a8fef2dc3ab0a469c0cde77bab321e8da8a7c9c1f440a8b88bdc67889aeb21b3`
- Smoke test: the application returned the value it was sent

Log of `demo`:

    2026/12/22 20:08:15 demo: listening on :8080

Events:

    Normal Scheduled: Successfully assigned kube-verdict-2-candidate-2/demo-5d5689b446-89dst to kube-verdict-2-20261222-200740-1120d9-control-plane
    Normal SuccessfulCreate: Created pod: demo-5d5689b446-89dst
    Normal ScalingReplicaSet: Scaled up replica set demo-5d5689b446 from 0 to 1
    Normal Pulled: Container image "kube-verdict-2/demo:dev" already present on machine and can be accessed by the pod
    Normal Created: Container created
    Normal Started: Container started

## Conditions

- Started: 2026-12-22T20:07:40Z
- Finished: 2026-12-22T20:08:17Z
- Cluster: `kube-verdict-2-20261222-200740-1120d9`
- Kubernetes: v1.36.4
- Kind: 0.33.0, node image `kindest/node:v1.36.4@sha256:099e049362a1526b2db71494e1947aae99bd16290d7c895f2b7ea312e3cbfaed`
- baseline: `demo/manifests/baseline.yaml`, SHA-256 `4c556b1eabaa30a1611c2a4711cd712a9dc630ef5e69c9811352905b9f020ee6`
- service: `demo/manifests/service.yaml`, SHA-256 `ea6a36fde077a76802131c8bddb0383195d25cda090c5e76491e8faff9d40f1c`
- patch: `demo/manifests/patch-a.yaml`, SHA-256 `cff9cc09c761fa876780c687b1e97c51dd1b4cda2fba7f7b329f30f8265e7010`
- patch: `demo/manifests/patch-b.yaml`, SHA-256 `b8331185e15e7511faa8623b1d4abce89799c4769bee8a3d5e5f2902e71bb124`
- Not run: resilience, resource cost
- Cleanup: the test cluster was deleted
