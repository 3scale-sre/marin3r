<!-- omit in toc -->
# Development

The development process for MARIN3R is based on running locally the operator against a local [Kind (Kubernetes In Docker)](https://kind.sigs.k8s.io/docs/) cluster. The following sections describe the steps to take to accomplish different local testing scenarios.

- [Go workspace and dependency management](#go-workspace-and-dependency-management)
- [Image generation](#image-generation)
- [Starting a Kind kubernetes cluster](#starting-a-kind-kubernetes-cluster)
- [Deleting a Kind kubernetes cluster](#deleting-a-kind-kubernetes-cluster)
- [Running the operator out-of-cluster](#running-the-operator-out-of-cluster)
- [Running the operator in-cluster](#running-the-operator-in-cluster)
- [Running a standalone discovery service locally](#running-a-standalone-discovery-service-locally)
- [Testing envoy configurations locally](#testing-envoy-configurations-locally)
- [Testing](#testing)
  - [Unit testing](#unit-testing)
  - [Integration testing](#integration-testing)
  - [e2e testing](#e2e-testing)

## Go workspace and dependency management

MARIN3R uses a multi-module Go workspace defined in `go.work` spanning the root module (`.`), the API module (`./api`), and code generators in `./generators/*`.

To keep workspace modules and vendored dependencies consistent across sub-modules:

```bash
make vendor
```

The `make vendor` target runs `go work sync`, tidies each module (`api`, `generators/*`, and root) with `GOWORK=off`, and vendors the dependencies for both root and `api`. Always run `make vendor` after adding, removing, or upgrading dependencies before committing.

## Generated source

After changing dependencies, API types or controller markers, run:

```bash
make update-generated
```

Commit the inputs and generated outputs together. This ordered target synchronizes
the workspace, regenerates the Envoy import registry and development version/image
packages, DeepCopy code, CRD/RBAC/webhook manifests, vendored code and API reference
documentation, and formats the source. It explicitly covers the nested API module.
It always uses the development identity, even if a caller supplies a release
`VERSION` or `IMG`; it does not generate bundles or catalogs.

The required generated-source PR check runs `make verify-generated` without write
credentials, including on Dependabot PRs. It fails on tracked differences from
`HEAD`, staged changes or nonignored new files. Run it from a clean checkout after
committing inputs and generated outputs; it does not reset or stage your files.

On failure, run `make update-generated` locally or download the
**generated-source-repair** artifact from the Actions run. Apply its `repair.patch`
to the checked revision, review and commit the results, then rerun the check:

```bash
git apply /path/to/repair.patch
make update-generated
# Review and commit the generated changes.
make verify-generated
```

A failed generator may leave a partial patch. Fix its underlying error before
relying on that patch. Dependabot does not run these project generators itself;
dependency PRs that change their outputs need a generated-source follow-up commit.
Use `[dependabot skip]` in that commit's message if Dependabot should be allowed
to overwrite it on a later update, then regenerate again after that update.


## Image generation

Generate a new image locally by issuing `make container-build`. Even if the operator can be run locally without building the image, MARIN3R is a single binary that contains the code for the operator, the discovery service server and the mutating webhook, so you need to generate the image at least for the former two.

The Makefile and checked-in version/image defaults use the development-only identity
`v0.0.0-dev`; they are not the release counter. `make go-generate` refreshes embedded
version and image values from `VERSION` and `IMG`. Override those variables for explicit
local identities without changing the defaults on `main`.

`make bundle` regenerates the ignored `bundle/` output and root `bundle.Dockerfile` from
the source templates under `config/`, including scorecard tests, with alpha channel
metadata by default. Run it before `make bundle-build`. The generated catalog is also
ignored and must be restored from the protected `catalog` branch before catalog
operations; never initialize a new empty catalog. See [Release](../release.md) for
artifact ownership, generated source snapshots and the publication/recovery interface.

## Starting a Kind kubernetes cluster

Run a Kind cluster locally by using the following command. The Makefile will take care of downloading the proper `kind` binary:

```bash
make kind-create
```

The make target will also load the latest locally generated image into the cluster, which will be always tagged as `quay.io/3scale-sre/marin3r:test`. This tag is updated each time you issue a `make container-build` command.

The developer cluster has a stable name, `marin3r`, and writes `${PWD}/kubeconfig`.
Use `KIND_CLUSTER_NAME` and `KIND_KUBECONFIG` consistently on creation and deletion
to override these defaults. E2E targets use separate, ephemeral identities.

Once the Kind cluster is up and running export the kubeconfig file into your shell:

```bash
export KUBECONFIG=${PWD}/kubeconfig
```

**NOTE**: remember to export the `KUBECONFIG` variable each time you open a new shell and want to interact with the Kind cluster.

## Deleting a Kind kubernetes cluster

Use `make kind-delete` to destroy the current Kind cluster.

## Running the operator out-of-cluster

With the [local Kind cluster](#starting-a-kind-kubernetes-cluster) running, install the CRDs in the cluster.

```bash
make install
```

Start the operator out-of-cluster. The operator will run with the admin privileges given by the kubeconfig file.

```bash
make run
```

Deploy a DiscoveryService instance. There are several samples in the `examples` directory of the repo.

```bash
kubectl apply -f examples/e2e/deployment/discoveryservice.yaml
```

## Running the operator in-cluster

With the [local Kind cluster](#starting-a-kind-kubernetes-cluster) running, use kustomize to deploy everything into the cluster:

```bash
make kind-deploy
```

The operator will be deployed in the `marin3r-system` namespace and will run with the rbac permissions assigned to it.

## Running a standalone discovery service locally

In the case that you are developing functionality specific to the discovery service you can locally run the discovery service server and an envoy container running inside your local docker that connects to it.

Start by running the discovery service server. The discovery service server run the EnvoyConfig and EnvoyConfigRevision controllers itself, so you need to have the [local Kind cluster](#starting-a-kind-kubernetes-cluster) up and running beforehand. This discovery service will read resources from the `default` namespace.

```bash
make run-ds
```

In a different shell run an envoy pod that is already configured to talk to this discovery service server.

```bash
make run-envoy
```

You will see in the logs of the discovery service server that the envoy process connects to it as soon as it starts to request configurations:

```bash
[...]
urce": "kind source: /, Kind="}
2020-10-29T17:48:29.767+0100    INFO    controller      Starting workers        {"reconcilerGroup": "marin3r.3scale.net", "reconcilerKind": "EnvoyConfigRevision", "controller": "envoyconfigrevision", "worker count": 1}
2020-10-29T17:48:29.767+0100    INFO    controller      Starting Controller     {"reconcilerGroup": "marin3r.3scale.net", "reconcilerKind": "EnvoyConfig", "controller": "envoyconfig"}
2020-10-29T17:48:29.767+0100    INFO    controller      Starting workers        {"reconcilerGroup": "marin3r.3scale.net", "reconcilerKind": "EnvoyConfig", "controller": "envoyconfig", "worker count": 1}




2020-10-29T17:48:37.532+0100    DEBUG   envoy_control_plane     Stream opened   {"StreamId": 1}
2020-10-29T17:48:37.533+0100    DEBUG   envoy_control_plane     Received request        {"ResourceNames": [], "Version": "", "TypeURL": "type.googleapis.com/envoy.service.cluster.v3.Cluster", "NodeID": "envoy1", "StreamID": 1}
2020-10-29T17:48:52.282+0100    DEBUG   envoy_control_plane     Received request        {"ResourceNames": [], "Version": "", "TypeURL": "type.googleapis.com/envoy.service.listener.v3.Listener", "NodeID": "envoy1", "StreamID": 1}
[...]
```

You can now deploy EnvoyConfig resources in the `default` namespace using the `nodeID=envoy1` as it is the one configured for the envoy process running in the docker container.

## Testing envoy configurations locally

The process of developing envoy configurations can be cumbersome. It is faster to first test the configurations locally to check for syntax errors or deprecation warnings.

> **Note on Envoy API versions**: MARIN3R v0.12+ exclusively targets the Envoy v3 API. Historical examples referencing Envoy v2 (`type.googleapis.com/envoy.api.v2.*`) or legacy Envoy releases (such as `envoyproxy/envoy:v1.14.1`) are obsolete; always use Envoy v3 resources and current Envoy images (e.g. `docker.io/envoyproxy/envoy:v1.23.2` or higher).

First, create a static envoy config file. You can take `examples/local/static-config.yaml` as an example and add your resources under `static_resources`. Then run an Envoy container with your configuration using docker:

```bash
docker run -ti --rm \
    --network=host \
    -v $(pwd)/examples/local/static-config.yaml:/config.yaml \
    docker.io/envoyproxy/envoy:v1.23.2 \
    envoy -c /config.yaml
```

You can change the Envoy version or supply additional arguments to increase log levels:

```bash
docker run -ti --rm \
    --network=host \
    -v $(pwd)/examples/local/static-config.yaml:/config.yaml \
    docker.io/envoyproxy/envoy:v1.23.2 \
    envoy -c /config.yaml --component-log-level http:debug
```

## Testing

You can run the whole test suite using `make test`. There are also targets to run each of the test suites.

### Unit testing

Unit tests can be run with:

```bash
make unit-test
```

### Integration testing

Integration tests can be run with:

```bash
make integration-test
```

### e2e testing

The two functional lanes run the same seven scenarios and assertions. The OLM
lane adds a namespace-boundary spec without installing a second operator.
All three lanes share `Run.Setup`, resource helpers and the `run-e2e` Make
runner. The upgrade suite retains its separate ordered, serial assertions.

| Entry point | Installation | Suite |
|---|---|---|
| `make e2e-test` | Kustomize `config/test`, all namespaces | `test/e2e/marin3r` |
| `make e2e-olm-selected` | Real OLM, static MultiNamespace OperatorGroup | `test/e2e/marin3r`, including boundary checks |
| `make e2e-olm-upgrade` | Published stable bundle to disposable candidate | `test/e2e/upgrade` |

#### Responsibility boundary

| Owner | Responsibility |
|---|---|
| `hack/e2e/{cluster,inotify}.sh` | Cluster and registry lifecycle, host preflight, opt-in temporary inotify changes, OLM platform installation or cert-manager bootstrap |
| Existing Make build targets | Pinned tools, generation, image builds and pushes |
| `test/e2e/util` | Run identity, namespaces, candidate-build sequencing, catalog parsing, MARIN3R installation, readiness, diagnostics and ownership-aware cleanup |
| Ginkgo suites | Setup ordering, worker synchronization and assertions |

Go invokes existing build tools with contextual commands; it does not
reimplement image builders or OLM resolution. There is no embedded Python,
shell namespace allocator, sourced environment file, or separate shell test
coordinator.

`SynchronizedBeforeSuite` allocates and pre-creates one workload namespace per
actual Ginkgo process, then installs MARIN3R once. It distributes the run state
to workers, which assign namespaces by process index. The OperatorGroup's
target list never changes. Functional assertions do not depend on install mode.

DiscoveryService fixtures, Deployment/Pod readiness and ownership-aware cleanup
live in the shared utilities. Readiness helpers use caller-owned context deadlines;
the suites retain their scenario-specific assertions and timeout budgets.

Root cleanup keeps the DiscoveryService alive through revision finalization,
then waits for the old ownership tree, including generated certificates,
Secrets, workloads and runtime RBAC, to disappear before names are reused.
It does not delete namespaces, copied CSVs or OLM-managed RBAC between specs.
Functional fixtures are cleaned after each spec. Upgrade fixtures persist through
the entire ordered scenario and are cleaned after final diagnostics.

#### Inputs and prerequisites

| Input | Meaning |
|---|---|
| `CONTAINER_TOOL` | Docker or Podman; default `podman` |
| `E2E_PARALLELISM` | Ginkgo processes for functional lanes; defaults to `nproc`; upgrade always uses `1` |
| `E2E_RUN_ID` | Generated timestamp plus random suffix; identifies run-owned resources |
| `E2E_ARTIFACTS` | Absolute artifact directory; defaults to `tmp/e2e/<run-id>` and must not be reused |
| `E2E_CLUSTER_NAME` | Optional isolated cluster name; an existing cluster is refused, never replaced |
| `MARIN3R_E2E_BASELINE_CATALOG` | Optional immutable catalog image for upgrade replay |
| `RAISE_INOTIFY` | Default `false`; only `yes` opts into temporarily raising and restoring the host inotify limit |

`E2E_KUBECONFIG` and `KUBECONFIG` are set to `<artifacts>/kubeconfig`; E2E never
uses the caller's current context or overwrites the developer kubeconfig.
Namespaces and registry ports are not separately configured.

#### Assessment image overrides

The runtime suite accepts exact image references without changing the default
Envoy release, operator candidate, or DiscoveryService defaults. Each override
is optional and independent:

| Variable | Applies to |
|---|---|
| `MARIN3R_E2E_ENVOY_IMAGE` | Standalone Pods, injected sidecars and EnvoyDeployments; starts the `envoy` executable explicitly |
| `MARIN3R_E2E_HELPER_IMAGE` | init-manager and shutdown-manager containers |
| `MARIN3R_E2E_DISCOVERY_IMAGE` | DiscoveryService `spec.image` |

Set these in the environment of `go test ./test/e2e/marin3r` for a prepared
local Kind cluster. Preload the selected image and every helper image into the
cluster first; the suite does not pull them. Without overrides, existing
defaults are retained.

The NACK scenario publishes an invalid route regular expression, waits for the
controller's `Rollback` state, and verifies the last-good HTTP response. Merely
changing a listener's bind port is not a reliable NACK trigger.

The Linux host needs a usable runtime, `kubectl`, Git, Go, Make, curl, GNU `df`
and `flock`. The upgrade lane additionally needs `skopeo`. Preflight requires
at least 15 GiB free in container storage and
`fs.inotify.max_user_instances >= 512`; insufficient limits fail before
infrastructure creation. Concurrent lanes need enough additional host capacity.

By default, no host settings change. To raise an insufficient inotify limit
temporarily, opt in explicitly:

```bash
make e2e-test RAISE_INOTIFY=yes
```

The common runner invokes `e2e-raise-inotify` before cluster creation and
`e2e-restore-inotify` during teardown, including setup/test failures and handled
interrupts. These targets require root or noninteractive sudo only when a change
is needed. Concurrent opted-in runs by the same user share a locked record of the
original value; the last participant restores it. A limit changed externally is
not overwritten.
GitHub Actions uses this same path by passing `RAISE_INOTIFY=yes`.

For manual management, run `make e2e-raise-inotify` and later
`make e2e-restore-inotify` from the same checkout. Their default state file is
`tmp/e2e-inotify-state`; supply the same `E2E_INOTIFY_STATE` to both targets to
override it. Automated lanes use their own `<artifacts>/inotify-state`. After an
unhandled termination such as SIGKILL, restore explicitly using that saved path.

Functional worker counts retain explicit `-procs=$(nproc)` CPU scaling rather
than native `-p` detection, which also depends on `GOMAXPROCS`. Override
`E2E_PARALLELISM` when selecting a different count; namespace allocation uses the
actual Ginkgo process count, not a separately discovered CPU count.

Network access is required for public GitHub sources and container registries.
No release credentials are required. Make downloads kind `v0.27.0`,
operator-sdk `v1.42.3`, `opm v1.23.0` and upgrade-only `grpcurl v1.9.3`;
Kubernetes is `v1.32.2`, OLM is `v0.46.0`, and cert-manager is `v1.17.2`.
The registry (`2.8.3`) and test catalog server (`opm v1.23.0`) are pinned by digest.

#### Candidate artifacts and local registry

Go builds the candidate once from `HEAD` in a detached worktree outside the
development checkout, stamping embedded worker/helper defaults and deployment
image references together. Commit source changes before running the lanes.
Generation does not modify tracked files in the development checkout.
The external worktree also prevents Go from discovering the development
checkout's `go.work` while generating candidate artifacts.
Kustomize builds only the operator; OLM lanes also build a disposable bundle.

Every lane owns a uniquely named registry with a dynamically allocated
`127.0.0.1` host port. Kind nodes reach it through a run-local containerd mirror
on the kind network. `infrastructure.json` transfers only that infrastructure
identity to Go. Candidate image repositories include the run ID; nothing is
pushed to the public release registry.

Go installs the operator through either the complete broad `config/test`
assembly or real OLM CatalogSource, Subscription and InstallPlan resources.
Readiness includes completed rollouts, ready candidate-image Pods, effective
permissions in every selected namespace, and webhook serving/admission checks.
The boundary spec uses the installed runtime identities for actual get, list,
status-patch and denied RoleBinding requests.

#### Stable baseline and upgrade

The default resolver freezes the published
`quay.io/3scale-sre/marin3r-catalog:latest` image to its registry digest before
reading it. It runs that immutable catalog on a dynamically allocated localhost
port and uses reflected `api.Registry/GetPackage` through `grpcurl` to select
the `stable` channel's actual graph head. Selection does not depend on catalog
entry ordering, maximum SemVer, a Git branch or the publisher's release ledger.
The temporary server is ownership-labelled and removed with a separate bounded
cleanup context, including when discovery fails or is cancelled.

`baseline.json` records the catalog digest, CSV, bundle digest, available related
images and candidate version. An explicit immutable override uses that same
discovery path entirely from its own image, without consulting `latest` or Git.
The full frozen FBC is still rendered with `opm` to build the candidate edge.

The upgrade preserves the Subscription and application CR UIDs, changes the
existing CatalogSource to a disposable catalog containing the frozen graph plus
one candidate edge, and lets OLM resolve the transition. It waits for the
candidate CSV, a completed InstallPlan, and real candidate operator, webhook
and DiscoveryService rollouts before checking the existing response and a new
EnvoyConfig update.

The narrow catalog extension remains necessary because SDK `v1.42.3` computes
its replacement head without accounting for this package's historical
skip-only entries. Its `bundle-upgrade` path produces multiple heads.
`test/e2e/util/catalog.go` adds the synthetic edge; pinned `opm` validates it
and OLM performs resolution. This proves code compatibility, not the eventual
published production upgrade graph, zero downtime, rollback or downgrade.

Replay using the catalog digest recorded in `baseline.json`:

```bash
MARIN3R_E2E_BASELINE_CATALOG=quay.io/3scale-sre/marin3r-catalog@sha256:<digest> \
  make e2e-olm-upgrade
```

#### Artifacts and failure handling

Each run writes Ginkgo JSON/JUnit reports, build logs, `run.json`, candidate
identity and, for upgrades, baseline identity. Go collects Kubernetes/OLM state,
RBAC, CRs, revisions and operator/webhook/worker logs before destructive
per-spec cleanup on failure and again before infrastructure teardown.

The infrastructure trap runs even when setup fails. Ownership markers and
verified container IDs prevent failed or colliding invocations from deleting
another run's cluster or registry. Cleanup errors remain visible without
hiding the original test failure, and fail an otherwise successful run.

The per-cluster lifecycle lock belongs only to the controlling shell. Its
worker closes the lock descriptor before invoking kind or the container
runtime, so detached Podman helpers cannot retain the lock and deadlock
subsequent teardown after successful tests.
