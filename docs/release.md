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
Versions are selected from durable release metadata, the catalog graph and existing tags,
not the potentially stale `VERSION` development default in the Makefile.

## Catalog branch and provenance

The protected `catalog` branch owns the complete file-based catalog graph under
`catalog/marin3r/`, durable pending reservations and release metadata in
`release-state.json`, and generated full source snapshots. Terraform bootstraps the branch
from the pre-migration `main`, preserving all existing channels, entries, replacement
edges and historical CSV objects. Never initialize it with an empty graph.

`main` owns handwritten source, native Make targets and root `catalog.Dockerfile`, but
no generated catalog tree. The publisher restores the catalog from the protected branch
before any catalog target runs. The Dockerfile remains in the source root and builds
with context `catalog/`; its `ADD marin3r /configs` consumes the restored package tree.
Do not recreate an independent catalog on `main`.

The publisher records a pending version and source identity durably before exposing
artifacts. It prepares generated source, verifies that its embedded version matches the
reservation, and runs unit and end-to-end checks before publication. It publishes the
operator, regenerates the bundle with the operator digest, validates and publishes the
bundle, then appends the bundle digest to the catalog and validates and publishes it.
All versioned operator, bundle and catalog images are immutable. Existing tags must not
be overwritten, even during recovery. The mutable catalog `latest` tag advances only
after the versioned release is complete; it is not the source of version truth.

Default images are `quay.io/3scale-sre/marin3r:vVERSION`,
`quay.io/3scale-sre/marin3r-bundle:vVERSION`, and
`quay.io/3scale-sre/marin3r-catalog:vVERSION`. Bundle CSVs refer to the operator by
`@sha256` digest and catalog objects refer to the bundle by digest.

`vVERSION` tags identify generated release snapshots on `catalog`, not unmodified `main`.
Stable releases also tag `api/vVERSION` at the same generated snapshot. Release metadata
preserves the original `main` source SHA separately from that snapshot's commit SHA.
The publisher creates a prerelease for alpha and a final GitHub release for stable.

## Failure recovery

Re-run the failed Actions run after fixing its external cause (credentials, registry,
runner or service availability). The next non-dry-run publisher handles any durable
pending reservation **before** servicing its current request, using the reserved source
snapshot and version rather than rebuilding current `main` under a used tag. Successfully
published immutable artifacts are reused and checked, not replaced.

A failed alpha may be automatically abandoned only when `main` has advanced and **all
three** versioned images are absent. Stable releases are never automatically abandoned.
Abandonment is terminal: the consumed version cannot be reused.

For source failures after image publication, use the reviewed shared abandonment helper
under robot credentials with no publisher running. It requires the exact version and an
explicit reason, restores the prior catalog graph, and preserves consumed versions and
existing images. It refuses abandonment if release or API tags exist, or if `latest`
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
| `release-prepare` | `prepare-alpha-release` or `prepare-stable-release`, then generated-version verification |
| `release-check` | `test` then `e2e-test`, both with `TEST_GH_ACTIONS_OUTPUT=true` |
| `release-operator-build` / `release-operator-push` | `container-buildx` / `container-pushx` |
| `release-bundle` | `bundle` with alpha metadata for alpha, `alpha,stable` metadata for stable, and `DEFAULT_CHANNEL=$(CHANNEL)`; `IMG` is the operator digest |
| `release-bundle-build` / `release-bundle-push` / `release-bundle-validate` | `bundle-build` / `bundle-push` / `bundle-validate` |
| `release-catalog` | channel-specific catalog append, then `catalog-validate`; `BUNDLE_IMGS` is the bundle digest |
| `release-catalog-build` / `release-catalog-push` | `catalog-build` / `catalog-push` |

Native generation and validation targets remain available for local inspection. For
example, `make release-prepare VERSION=1.2.3-alpha.1 CHANNEL=alpha` generates local files;
it does not publish. Catalog operations require first restoring the existing `catalog/`
tree from the protected branch. Do local investigation in a disposable checkout, not a
publisher's working directory. `catalog-add-entry` needs `yq` on `PATH`.
The obsolete publication aggregates and separate catalog workflow are removed: ordering,
resume decisions and latest promotion belong exclusively to the shared publisher.

## Migration and activation prerequisites

1. Make `3scale-sre/release-workflows` public before activating these public consumers;
   a public consumer cannot call the currently private shared repository. Keep consumer
   PRs draft until this prerequisite is satisfied.
2. Publish and review the shared implementation. Pin every caller to its full
   immutable commit SHA. `uses` and `implementation_ref` must pin
   **the same SHA**: the latter explicitly checks out the shared scripts because reusable
   workflow execution otherwise has the caller's repository context.
3. Apply the reviewed platform Terraform change to bootstrap and protect each `catalog`
   branch from its existing `main` **before** merging removal of the generated catalog
   tree. Confirm that the complete existing catalog graph was preserved.
4. Provision the consumer's explicit `BUMP_TOKEN`, `REGISTRY_USER`, and
   `REGISTRY_PASSWORD` Actions secrets. The token must have permission to publish release
   state to the protected catalog branch and create tags/releases; registry credentials
   need access to all three image repositories. Secrets are explicitly mapped, never
   inherited wholesale. Keep Git credentials scoped; use HTTPS for Git publication.
5. Quiesce legacy publisher runs and resolve old generated release PRs before activation.
   Do not run old and shared publishers concurrently. Retain the transition label guard.
   Merge the coordinated consumer cutover only after the shared workflow and protected
   branch prerequisites are ready; do not create a real release merely to test migration.
