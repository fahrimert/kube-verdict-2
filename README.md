# KubeVerdict

**Don't trust the patch. Trust the evidence.**

A security scanner can tell you that a Kubernetes setting should change. It cannot tell you whether your application still works afterwards. KubeVerdict applies the patch in a throwaway cluster, runs the application, and reports what happened.

> **Status: early.** KubeVerdict currently verifies patches for two [Kyverno](https://kyverno.io) policies: a read-only root filesystem, and not running as root. It runs from the command line or as a Kubernetes operator, on local Kind clusters only.

## Example

The demo application writes a file to `/tmp` when it starts. Two patches turn on `readOnlyRootFilesystem`, and Kyverno accepts both:

- **Patch A** only turns the setting on.
- **Patch B** also mounts a small writable volume at `/tmp`.

```text
$ make demo
...
FAIL          patch-a: the application exited with code 1; the baseline did not
              last log line of demo: write startup file: open /tmp/kube-verdict-2-demo.started: read-only file system
PASS          patch-b: the finding is fixed and the application passed every check that ran

policy require-ro-rootfs:
  violated    baseline
  passed      patch-a
  passed      patch-b
```

A second demo, `make demo-nonroot`, starts from a container that runs as root. Again Kyverno's policy `require-run-as-nonroot` accepts every patch, but only one of them is good:

| Patch | What it does | Verdict |
|---|---|---|
| C | Forbids root, although the image needs it | `FAIL`: Kubernetes does not start the container |
| D | Forbids root and names another user | `PASS` |
| E | Like D, but makes root the default user of the Pod | `FAIL`: the application works, but the patch violates another policy that the baseline passed |

Each run also writes a report with the checks, policy results, logs, events, image digests and file hashes behind the verdict. See the reports of the [first](docs/example-report.md) and the [second](docs/example-report-nonroot.md) demo.

## Try it

You need Linux on amd64, Docker, Go 1.22 or newer, `make` and `curl`. Go downloads the exact toolchain version by itself.

```bash
git clone https://github.com/fahrimert/kube-verdict-2.git
cd kube-verdict-2
make tools   # installs pinned versions of Kind, the Kyverno CLI and the development tools into ./bin
make demo    # creates a cluster, tries both patches, deletes the cluster
```

The first run downloads the Kind node image, which takes about 1.3 GB of disk space. Later runs take about a minute.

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
2. The live Pod passes the target policy.
3. The live Pod violates no other policy that it passed without the patch.
4. The Pod becomes ready.
5. The application answers a smoke test that makes it write and read a file.

| Verdict | Meaning | Exit code |
|---|---|---|
| `PASS` | The finding is fixed and every check passed | 0 |
| `FAIL` | There is evidence against the patch: the application crashed, answered wrongly or was not allowed to start as root, the finding is still there, or there is a new one | 1 |
| `INCONCLUSIVE` | The run cannot tell, for example because the image is missing, the baseline is broken or a policy gave no answer | 2 |

If any patch fails, the exit code is 1. A timeout without a known cause is never a `FAIL`, and a missing measurement is never a `PASS`.

A `PASS` describes what was observed under the recorded test conditions. It does not prove that a patch is safe in your environment.

## Policies

`--policy` names the policy that your patch is meant to satisfy:

| Policy | A patch may |
|---|---|
| `require-ro-rootfs` | turn on `readOnlyRootFilesystem`, and mount up to four new `emptyDir` volumes of up to 64 MiB each at `/tmp`, `/var/tmp`, or a directory below them, `/var/cache`, `/var/lib`, `/var/log` or `/run` |
| `require-run-as-nonroot` | do the same, turn on `runAsNonRoot`, and set `runAsUser` |

Anything else is rejected before a cluster is created.

The Kyverno CLI then judges the live Pods, with and without the patch, by the target policy and 19 others. [All of them](internal/policy/policies) come from the Kyverno project: its policies for the Pod Security Standards, and `require-ro-rootfs`. Findings that the baseline already had are listed in the report and do not count against the patch.

Without `--policy`, KubeVerdict does not use Kyverno. It only checks `readOnlyRootFilesystem` itself, and the first row of the table applies.

## Use your own manifests

```bash
make build
bin/kube-verdict-2 run \
  --policy require-ro-rootfs \
  --baseline deployment.yaml \
  --service service.yaml \
  --patch patch.yaml
```

For now, your application has to meet these conditions:

- It is a Deployment with one replica that satisfies the `restricted` Pod Security Standard. With `--policy require-run-as-nonroot`, `baseline` is enough.
- Its images exist in your local Docker.
- The first port of the Service answers `GET /smoke?nonce=X` with `{"nonce": "X"}`.
- It does not need network access to anything outside its Pod.

Add `--keep` to leave the cluster running for inspection. `bin/kube-verdict-2 cleanup` lists clusters that are still there and deletes one with `--run-id`.

## Search for a patch

> **In progress.** The search works, but no live model is connected yet. For now it replays answers from a file.

`propose` does not need a patch. It asks a model for one, tries it, and asks again with the logs of the failed attempt, three times by default:

```bash
make demo-propose
```

In this demo the application writes to a directory that its manifest does not mention. The first recorded answer guesses `/tmp` and gets `FAIL`. The log names the real directory, the second answer uses it and gets `PASS`. The answers in [demo/answers/v2.json](demo/answers/v2.json) were written by hand, so the demo shows how the search works, not how good a model is.

- The model fills in a small form. KubeVerdict writes the patch from it and checks it against the same allowlist as any other patch.
- The model has no part in the verdict. Its explanation is only shown in the report, marked as not verified.
- A patch that passed is written to `proposed-patch.yaml` in the run's directory, for you to review. It is not applied anywhere.
- Everything that would be sent to a model is stored next to it as `request-1.txt` and so on. Environment variables, commands and annotations are left out.

The exit code is 0 if a proposal passed, 1 if none did, and 2 if the search had no conclusion.

## Run it as an operator

The operator does the same for `ValidationRun` resources. It needs two local clusters: one for itself and the resources, and one that only runs the applications under test. You also need `kubectl`.

```bash
make install   # creates both clusters and loads the demo images, takes about a minute
export KUBECONFIG="$PWD/runs/local-control/kubeconfig"
kubectl apply -f demo/validationruns/
kubectl get validationruns --watch
```

```text
NAME           PHASE       VERDICT   REASON
demo-patch-a   Completed   FAIL      the application exited with code 1; the baseline did not
demo-patch-b   Completed   PASS      the finding is fixed and the application passed every check that ran
demo-patch-c   Completed   FAIL      the patched container is not allowed to start: container has runAsNonRoot and image will run as root; the baseline did start
demo-patch-d   Completed   PASS      the finding is fixed and the application passed every check that ran
demo-patch-e   Completed   FAIL      the patch causes a new finding: require-run-as-non-root-user
```

`kubectl describe validationrun demo-patch-a` shows the single checks and the name of the ConfigMap with the full report. To read it:

```bash
kubectl get configmap NAME -o jsonpath='{.data.report\.md}'
```

The [samples](demo/validationruns) show how to write your own. `spec.targetPolicy` does the same as `--policy`. Load your image with `bin/kube-verdict-2 load-image IMAGE` first.

`make uninstall` deletes both clusters.

## Safety

- **Your clusters stay untouched.** KubeVerdict ignores `KUBECONFIG` and `~/.kube/config`. Each run has its own kubeconfig, and nothing is deployed until the cluster has been confirmed to be the one just created.
- **It deletes only what it created.** Ownership is recorded before the cluster exists, so an interrupted run can still be cleaned up. Clusters without a record are never deleted.
- **Workloads are restricted.** Test namespaces enforce the `restricted` Pod Security Standard, block outgoing connections and do not hand out API tokens. Only runs about `require-run-as-nonroot` use `baseline` instead, because their workload runs as root. Privileged containers and access to the host stay forbidden.
- **Kyverno only sees the Pod.** Its CLI gets no kubeconfig, and the built-in policies make no requests. You cannot add policies of your own yet.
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
| `internal/policy` | Asks the Kyverno CLI, and holds the policies |
| `internal/verify` | Runs the experiment and decides the verdict |
| `internal/evidence` | Writes the report |
| `api` | `ValidationRun` API for the operator |
| `internal/install`, `config` | Installs the operator into two local clusters |
| `internal/controller` | Carries out `ValidationRun` resources step by step |
| `demo` | Demo application, baselines and patches |

The roadmap is in [PLANS.md](PLANS.md) (in Turkish).

## License

No license has been chosen yet. The files in `internal/policy/policies` come from the Kyverno project and are licensed under [Apache-2.0](internal/policy/policies/LICENSE).
