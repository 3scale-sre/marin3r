# Release

Releases are published by the pinned reusable
[`operator-release.yaml`](https://github.com/3scale-sre/release-workflows/blob/main/.github/workflows/operator-release.yaml)
in `3scale-sre/release-workflows`. Consumer workflows only select the package and mode;
they do not compute versions or publish artifacts themselves. There are no generated
release pull requests and no release commits to `main`.

## Triggers and versions

Every merged pull request to `main` triggers `alpha-release`. Pull requests carrying
`automated/release` are excluded during migration so an old generated release PR cannot
start another release.

For stable releases, dispatch **one** of these workflows once from the Actions tab:

| Workflow | Mode | Intended version |
|---|---|---|
| `new-stable-patch-release` | `stable-patch` | Promote the current alpha patch line, or advance the stable patch |
| `new-stable-minor-release` | `stable-minor` | Start the next stable minor line |

Both accept an optional exact stable `X.Y.Z` `version_override` and a boolean `dry_run`.
A dry run computes and reports the selection without changing release state or publishing.
The real dispatch completes publication unattended; there is no second catalog dispatch
or release-PR approval. Stable entries join both alpha and stable catalog channels.
Staging follows alpha with automatic approval; production follows stable with manual
approval. Publication does not bypass production subscription approval.

The shared workflow serializes every publisher for this consumer with the single
`release-pipeline` concurrency group, `cancel-in-progress: false` and `queue: max`.
It checks out current `main` only after acquiring that lock. The selected source SHA is
recorded with the release reservation; it is not necessarily the triggering PR's SHA.
Versions are selected from durable release metadata, the catalog graph and existing tags.
The Makefile's `0.0.0-dev` identity is for development only, never a release counter.

## Catalog branch and provenance

The protected `catalog` branch has a compact checkout containing only `catalog/`,
`bundle/` and `release-state.json`. It owns the complete file-based catalog graph under
`catalog/marin3r/`, the latest generated bundle, durable pending reservations and the
release ledger. Terraform initially bootstraps it from the pre-migration `main`, preserving
all existing channels, entries, replacement edges, historical CSV objects and the bundle.
Never initialize it with an empty graph.

Before its first compact checkpoint, the publisher records the legacy catalog branch's
Makefile `VERSION` as the ledger's bootstrap baseline. Subsequent allocation uses that
baseline and release history, never `main`'s development version. The first checkpoint
removes source files from the branch checkout while preserving its history and artifacts.

`main` owns handwritten source, native Make targets, manifest/CRD/RBAC/scorecard templates
under `config/`, and root `catalog.Dockerfile`. It tracks no generated catalog, bundle or
`bundle.Dockerfile`; these outputs are ignored for normal local generation. Run `make
bundle` before `make bundle-build` to regenerate the bundle and its Dockerfile.
The publisher restores the catalog from the protected branch before catalog operations.
The source-owned `catalog.Dockerfile` builds with context `catalog/`; its
`ADD marin3r /configs` consumes the restored package tree. Do not recreate an independent
catalog on `main`.

Generated full source snapshots are separate commits, not the catalog branch checkout.
Each checkpoint retains its source snapshot as a parent of the catalog state commit,
keeping pending and completed snapshots reachable after a fresh clone or garbage
collection without extra refs. Snapshots contain the selected source plus generated
release identities, bundle, bundle Dockerfile and restored catalog needed for recovery.

The publisher records a pending version and source identity durably before exposing
artifacts. Before substituting release identities, `release-prepare` runs the same
generated-source consistency gate as PR CI; release preparation must not silently
repair stale source generation. It then verifies that its embedded version matches
the reservation and runs unit and end-to-end checks before publication. E2e images
use the local `:test` tag, leaving `vVERSION` available for the multiarch manifest
list. It publishes the operator, regenerates the bundle with the operator digest,
validates and publishes the bundle, then appends the bundle digest to the catalog
and validates and publishes it.
All versioned operator, bundle and catalog images are immutable. Existing tags must not
be overwritten, even during recovery. The mutable catalog `latest` tag advances only
after the versioned release is complete; it is not the source of version truth.

Default images are `quay.io/3scale-sre/marin3r:vVERSION`,
`quay.io/3scale-sre/marin3r-bundle:vVERSION`, and
`quay.io/3scale-sre/marin3r-catalog:vVERSION`. Bundle CSVs refer to the operator by
`@sha256` digest and catalog objects refer to the bundle by digest.

`vVERSION` tags identify the final full generated source snapshot, not a compact catalog
state commit or unmodified `main`. Stable releases also tag `api/vVERSION` at that same
source snapshot. Release metadata records the original `main` source SHA, resumable
generated worktree SHA and final release snapshot SHA separately. The publisher creates
a prerelease for alpha and a final GitHub release for stable.

## Failure recovery

Re-run the failed Actions run after fixing its external cause (credentials, registry,
runner or service availability). The next non-dry-run publisher handles any durable
pending reservation **before** servicing its current request, restoring the recorded full
generated source worktree and reserved version rather than using the compact catalog
checkout as build source or rebuilding current `main` under a used tag. Successfully
published immutable artifacts are reused and checked, not replaced.

A failed alpha may be automatically abandoned only when `main` has advanced and **all
three** versioned images are absent. Stable releases are never automatically abandoned.
Abandonment is terminal: the consumed version cannot be reused.

For source failures after image publication, use the reviewed shared abandonment helper
under robot credentials with no publisher running. It requires the exact version and an
explicit reason, restores the prior catalog graph and bundle, and preserves consumed
versions, retained source snapshots and existing images. It refuses abandonment if release
or API tags exist, or if `latest`
already exposes that release's catalog. Follow the
[shared recovery procedure](https://github.com/3scale-sre/release-workflows/blob/main/README.md#recovery)
instead of deleting reservations or improvising state edits.

Do not move release tags, overwrite versioned image tags or manually advance `latest`
to force progress. A conflicting existing tag or digest needs investigation.

The catalog branch is operational release state: preserve it and its protection, history,
metadata and full graph during incident recovery. Repair a broken catalog entry through
a reviewed operational change on that branch, retaining the established channel graph
and an explanation for intentional skips. Stable entries retain the native skip-range
convention; alpha entries do not add stable skip ranges.

## Native Make interface

The shared publisher supplies explicit `VERSION` and `CHANNEL=alpha|stable` to every stage.
These targets reuse the native implementation:

| Target | Native operation |
|---|---|
| `release-prepare` | `verify-generated`, then `prepare-alpha-release` or `prepare-stable-release` and generated-version verification |
| `release-check` | `test` then `e2e-test`, both with `TEST_GH_ACTIONS_OUTPUT=true`; the e2e image uses `IMG=$(IMAGE_TAG_BASE):test` |
| `release-operator-build` / `release-operator-push` | `container-buildx` / `container-pushx` |
| `release-bundle` | `bundle` with alpha metadata for alpha, `alpha,stable` metadata for stable, and `DEFAULT_CHANNEL=$(CHANNEL)`; `IMG` is the operator digest |
| `release-bundle-build` / `release-bundle-push` / `release-bundle-validate` | `bundle-build` / `bundle-push` / `bundle-validate` |
| `release-catalog` | channel-specific catalog append, then `catalog-validate`; `BUNDLE_IMGS` is the bundle digest |
| `release-catalog-build` / `release-catalog-push` | `catalog-build` / `catalog-push` |

Native generation and validation targets remain available for local inspection.
`make bundle` uses `VERSION=0.0.0-dev`, alpha metadata and the development operator image;
its generated `bundle/` and `bundle.Dockerfile` remain untracked. Scorecard test configuration
is regenerated from `config/scorecard/`, not maintained inside `bundle/`.
For an explicit release identity, `make release-prepare VERSION=1.2.3-alpha.1 CHANNEL=alpha`
generates local files without publishing. `make release-bundle VERSION=1.2.3 CHANNEL=stable
IMG=quay.io/3scale-sre/marin3r@sha256:DIGEST` regenerates a stable bundle with `alpha,stable`
channel metadata and stable as default. `bundle-build` requires prior bundle generation.
Catalog operations require first restoring the existing `catalog/` tree from the protected
branch. Do local investigation in a disposable checkout, not a publisher's working
directory. `catalog-add-entry` needs `yq` on `PATH`.
The obsolete publication aggregates and separate catalog workflow are removed: ordering,
resume decisions and latest promotion belong exclusively to the shared publisher.

## Migration and activation prerequisites

1. Keep `3scale-sre/release-workflows` public: a public consumer cannot call a
   private reusable workflow. Do not activate a consumer until access is verified.
2. Publish and review the shared implementation. Pin every caller to its full
   immutable commit SHA. `uses` and `implementation_ref` must pin
   **the same SHA**: the latter explicitly checks out the shared scripts because reusable
   workflow execution otherwise has the caller's repository context.
3. Apply the reviewed platform Terraform change to bootstrap and protect each `catalog`
   branch from its existing `main` **before** merging removal of generated artifacts.
   Confirm that the complete existing catalog graph, generated bundle and legacy Makefile
   version survive bootstrap. Let the publisher record that baseline and perform the first
   compact checkpoint; do not prune or reinitialize the live branch manually.
4. Provision the consumer's explicit `BUMP_TOKEN`, `REGISTRY_USER`, and
   `REGISTRY_PASSWORD` Actions secrets. The token must have permission to publish release
   state to the protected catalog branch and create tags/releases; registry credentials
   need access to all three image repositories. Secrets are explicitly mapped, never
   inherited wholesale. Keep Git credentials scoped; use HTTPS for Git publication.
5. Quiesce legacy publisher runs and resolve old generated release PRs before activation.
   Do not run old and shared publishers concurrently. Retain the transition label guard.
   Merge the coordinated consumer cutover only after the shared workflow and protected
   branch prerequisites are ready; do not create a real release merely to test migration.

If alpha workflows were disabled during bootstrap, re-enable the canary's alpha workflow
immediately before merging its migration PR, with unrelated source merges paused. A merge
missed while disabled is not replayed on re-enable. Verify the staging upgrade before
activating the second consumer.

## Community operator catalogs

Publishing a release to the public community catalogs (OperatorHub.io and the
OpenShift embedded OperatorHub) is a separate, manual step that follows a
stable release. It is not part of the shared publisher. Intermediate versions
can be skipped. The full procedure, the required `containerImage` digest edit,
local validation gates and the known failure modes are documented in
[Publishing to the community operator catalogs](community-catalogs.md).
