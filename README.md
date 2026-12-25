# KubeVerdict

**Don't trust the patch. Trust the evidence.**

A security scanner can tell you that a Kubernetes setting should change. It cannot tell you whether your application still works afterwards. KubeVerdict applies the patch in a throwaway cluster, runs the application, and reports what happened.

> **Status: early.** KubeVerdict currently verifies one setting, `readOnlyRootFilesystem`. It runs from the command line or as a Kubernetes operator, on local Kind clusters only.

## Example

The demo application writes a file to `/tmp` when it starts. Two patches turn on `readOnlyRootFilesystem`, and a scanner would accept both:

- **Patch A** only turns the setting on.
- **Patch B** also mounts a small writable volume at `/tmp`.

```text
$ make demo
...
FAIL          patch-a: the application exited with code 1; the baseline did not
              last log line of demo: write startup file: open /tmp/kube-verdict-2-demo.started: read-only file system
PASS          patch-b: the finding is fixed and the application passed every check that ran
```

Each run also writes a [report](docs/example-report.md) with the checks, logs, events, image digests and file hashes behind the verdict.

## Try it

You need Linux on amd64, Docker, Go 1.22 or newer, `make` and `curl`. Go downloads the exact toolchain version by itself.

```bash
git clone https://github.com/fahrimert/kube-verdict-2.git
cd kube-verdict-2
make tools   # installs pinned versions of Kind and the development tools into ./bin
make demo    # creates a cluster, tries both patches, deletes the cluster
```

The first run downloads the Kind node image, which takes about 1.3 GB of disk space. Later runs take less than a minute.

## How it works

```text
check the patch against an allowlist ── not allowed ──▶ stop, nothing runs
        │
create a new Kind cluster
        │
run the application without the patch ── not healthy ──▶ INCONCLUSIVE
        │
run it with each patch, in a namespace of its own
        │
decide, write the report, delete the cluster
```

Every case goes through the same checks:

1. The live Pod really has the intended configuration.
2. The live Pod passes the security check.
3. The Pod becomes ready.
4. The application answers a smoke test that makes it write and read a file.

| Verdict | Meaning | Exit code |
|---|---|---|
| `PASS` | The finding is fixed and every check passed | 0 |
| `FAIL` | There is evidence against the patch: the application crashed or answered wrongly, or the finding is still there | 1 |
| `INCONCLUSIVE` | The run cannot tell, for example because the image is missing or the baseline is broken | 2 |

If any patch fails, the exit code is 1. A timeout without a known cause is never a `FAIL`, and a missing measurement is never a `PASS`.

A `PASS` describes what was observed under the recorded test conditions. It does not prove that a patch is safe in your environment.

## Use your own manifests

```bash
make build
bin/kube-verdict-2 run \
  --baseline deployment.yaml \
  --service service.yaml \
  --patch patch.yaml
```

For now, your application has to meet these conditions:

- It is a Deployment with one replica that satisfies the `restricted` Pod Security Standard.
- Its images exist in your local Docker.
- The first port of the Service answers `GET /smoke?nonce=X` with `{"nonce": "X"}`.
- It does not need network access to anything outside its Pod.

A patch may only turn on `readOnlyRootFilesystem` and mount new `emptyDir` volumes of up to 64 MiB at `/tmp`. Anything else is rejected before a cluster is created.

Add `--keep` to leave the cluster running for inspection. `bin/kube-verdict-2 cleanup` lists clusters that are still there and deletes one with `--run-id`.

## Run it as an operator

The operator does the same for `ValidationRun` resources. It needs two local clusters: one for itself and the resources, and one that only runs the applications under test. You also need `kubectl`.

```bash
make install   # creates both clusters and loads the demo image, takes about a minute
export KUBECONFIG="$PWD/runs/local-control/kubeconfig"
kubectl apply -f demo/validationruns/
kubectl get validationruns --watch
```

```text
NAME           PHASE       VERDICT   REASON
demo-patch-a   Completed   FAIL      the application exited with code 1; the baseline did not
demo-patch-b   Completed   PASS      the finding is fixed and the application passed every check that ran
```

`kubectl describe validationrun demo-patch-a` shows the single checks and the name of the ConfigMap with the full report. To read it:

```bash
kubectl get configmap NAME -o jsonpath='{.data.report\.md}'
```

The [samples](demo/validationruns) show how to write your own. Load your image with `bin/kube-verdict-2 load-image IMAGE` first.

`make uninstall` deletes both clusters.

## Safety

- **Your clusters stay untouched.** KubeVerdict ignores `KUBECONFIG` and `~/.kube/config`. Each run has its own kubeconfig, and nothing is deployed until the cluster has been confirmed to be the one just created.
- **It deletes only what it created.** Ownership is recorded before the cluster exists, so an interrupted run can still be cleaned up. Clusters without a record are never deleted.
- **Workloads are restricted.** Test namespaces enforce the `restricted` Pod Security Standard, block outgoing connections and do not hand out API tokens.
- **The operator has few rights.** It cannot reach Docker or read Secrets through the API. In the test cluster it can only change namespaces that belong to a run, and it refuses a cluster that is not marked as its test cluster.
- **Kind is not a security sandbox.** Its nodes are privileged containers that share your kernel. Do not run code you do not trust.
- **Check reports before you share them.** They contain application logs. Only common patterns such as `password=...` are hidden.

## Development

```bash
make check   # formatting, vet, unit tests, API and Kyverno tests with the race detector
make lint    # static analysis
make e2e     # tests against real Kind clusters, about three minutes
```

| Path | Purpose |
|---|---|
| `cmd/kube-verdict-2` | Command line |
| `cmd/kube-verdict-2-operator` | Operator process |
| `internal/candidate` | Applies patches and enforces the allowlist |
| `internal/sandbox` | Creates, identifies and deletes test clusters |
| `internal/check` | Security and configuration checks on live Pods |
| `internal/verify` | Runs the experiment and decides the verdict |
| `internal/evidence` | Writes the report |
| `api` | `ValidationRun` API for the operator |
| `internal/install`, `config` | Installs the operator into two local clusters |
| `internal/controller` | Carries out `ValidationRun` resources step by step |
| `demo` | Demo application, baseline and patches |

The roadmap is in [PLANS.md](PLANS.md) (in Turkish).

## License

No license has been chosen yet.
