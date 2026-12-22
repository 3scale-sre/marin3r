<!-- omit in toc -->
# Publishing to the community operator catalogs

MARIN3R is published to the two public community operator catalogs in addition to
the project's own catalog:

| Catalog | Repository | Consumed by |
|---|---|---|
| OperatorHub.io | [k8s-operatorhub/community-operators](https://github.com/k8s-operatorhub/community-operators) | vanilla Kubernetes users of [OperatorHub.io](https://operatorhub.io) |
| OpenShift community | [redhat-openshift-ecosystem/community-operators-prod](https://github.com/redhat-openshift-ecosystem/community-operators-prod) | the embedded OperatorHub of OCP/OKD |

These catalogs do not track every release. Publish a version when there is a
reason for community users to move — typically a stable release that contains
security fixes or significant changes. Intermediate releases can be skipped:
both repos use the **legacy bundle layout** for marin3r
(`operators/marin3r/<version>/`, FBC not enabled) and `ci.yaml` sets
`updateGraph: semver-mode`, so the update graph chains versions by SemVer and
missing versions are legal. Publishing `0.13.6` and then `0.14.1` produced the
chain `0.13.1 → 0.13.6 → 0.14.1`.

- [How a version gets into a catalog](#how-a-version-gets-into-a-catalog)
- [Prerequisites](#prerequisites)
- [1. Assemble the version tree](#1-assemble-the-version-tree)
- [2. Apply the containerImage digest edit](#2-apply-the-containerimage-digest-edit)
- [3. Validate locally](#3-validate-locally)
- [4. Open the pull requests](#4-open-the-pull-requests)
- [5. Verify publication](#5-verify-publication)
- [Failure modes](#failure-modes)

## How a version gets into a catalog

A catalog entry is the **published release bundle** unpacked into a
`operators/marin3r/<version>/` directory, submitted as a pull request to each
community repo:

- One new version directory per PR, one commit, touching only that directory.
- The directory name must equal the CSV `spec.version`.
- The commit must be DCO-signed (`git commit -s`).
- `ci.yaml` is per-operator and is **not** modified when adding a version.
- Channels are declared in `metadata/annotations.yaml`:
  `operators.operatorframework.io.bundle.channels.v1: alpha,stable` and
  `operators.operatorframework.io.bundle.channel.default.v1: stable`. Every
  published version therefore becomes the head of **both** channels in the
  community catalogs (no alpha is published there). This is expected.
- There is no `com.redhat.openshift.versions` annotation, so the OCP bundle is
  added to every supported OCP index (v4.12 through the newest).

Once merged, the pipelines do the rest: `community-operators-prod` builds the
bundle image, runs preflight, and rebuilds all OCP indices; the koh pipeline
builds the bundle image and the OperatorHub.io index is rebuilt on its nightly
run. Authors listed as reviewers in `ci.yaml` are auto-merged by the bots.

## Prerequisites

- A published stable release with its bundle image, e.g.
  `quay.io/3scale-sre/marin3r-bundle:v0.14.1`. The release body records the
  bundle digest; use it.
- Tools: [`skopeo`](https://github.com/containers/skopeo),
  [`podman`](https://podman.io/), `jq`,
  [`operator-sdk`](https://sdk.operatorframework.io/) (any recent version),
  and [`opm`](https://github.com/operator-framework/operator-registry) for
  verification.
- Forks of both community repos, and checkouts using the sparse
  `operators/marin3r` pattern:

  ```bash
  git clone --depth=1 --filter=blob:none --sparse git@github.com:<you>/community-operators-prod
  cd community-operators-prod
  git sparse-checkout set operators/marin3r
  gh repo set-default redhat-openshift-ecosystem/community-operators-prod
  ```

  Repeat for `k8s-operatorhub/community-operators`.

## 1. Assemble the version tree

Unpack the **published** bundle image by digest. Do not regenerate the bundle
from the git tag: the published image is exactly what was released, keeps the
operator image pinned by digest, and avoids regeneration drift.

```bash
VERSION=0.14.1
BUNDLE_DIGEST=sha256:879cab53065f1a294b516f5527e8d4bd2cb20698ad2d5ae98682cc9b4e7061c4
mkdir -p work && cd work

skopeo copy -q "docker://quay.io/3scale-sre/marin3r-bundle@${BUNDLE_DIGEST}" dir:img
mkdir unpacked && cd unpacked
for layer in $(jq -r '.layers[].digest | sub("sha256:";"")' ../img/manifest.json); do
    tar xzf "../img/${layer}"
done
cd ..

mkdir "${VERSION}"
cp -r unpacked/manifests unpacked/metadata unpacked/tests "${VERSION}/"
```

`BUNDLE_DIGEST` is recorded in the
[GitHub release](https://github.com/3scale-sre/marin3r/releases) body next to
the `bundle:` line.

## 2. Apply the containerImage digest edit

This is the only content change made to the released bundle, and it is required
until the release workflow stamps the annotation itself.

The bundle's CSV declares the operator image by digest in its Deployments, but
`metadata.annotations.containerImage` is a literal in
`config/manifests/bases/marin3r.clusterserviceversion.yaml` and ships tagless:

```yaml
containerImage: quay.io/3scale-sre/marin3r
```

Set it to the **same digest reference the Deployments use**:

```yaml
containerImage: quay.io/3scale-sre/marin3r@sha256:<operator-digest>
```

```bash
OPERATOR_DIGEST=sha256:df4a567d660d3d853b849e7e6ea3bb1ba4747c3787a7a4129799a255b06f346a
sed -i "s#containerImage: quay.io/3scale-sre/marin3r\$#containerImage: quay.io/3scale-sre/marin3r@${OPERATOR_DIGEST}#" \
    "${VERSION}/manifests/marin3r.clusterserviceversion.yaml"
```

Find the operator digest on the `image:` lines of the same CSV. Do not use the
release tag (`:v0.14.1`) or leave it tagless — see
[Failure modes](#failure-modes) for why both break CI.

## 3. Validate locally

Run these gates before pushing; a failed hosted pipeline is slow to recover
from (see [Failure modes](#failure-modes)).

```bash
# Exactly one line differs from the published bundle:
# the containerImage annotation.
diff -ru unpacked/manifests "${VERSION}/manifests"
diff -ru unpacked/metadata "${VERSION}/metadata"
diff -ru unpacked/tests    "${VERSION}/tests"

# The annotation value must appear at least twice in the CSV
# (the two Deployment image lines plus the annotation itself).
grep -c "quay.io/3scale-sre/marin3r@${OPERATOR_DIGEST}" \
    "${VERSION}/manifests/marin3r.clusterserviceversion.yaml"   # expect 3

# ...and it must be pullable.
podman pull "quay.io/3scale-sre/marin3r@${OPERATOR_DIGEST}"

# Both validation suites must pass.
operator-sdk bundle validate "${VERSION}" --select-optional suite=operatorframework
operator-sdk bundle validate "${VERSION}" --select-optional name=operatorhub
```

`bundle validate` emits warnings only. The expected pre-existing ones are:

| Warning | Assessment |
|---|---|
| `DiscoveryServiceCertificate` / `EnvoyConfigRevision` lack an example annotation | Both CRs are `internal-objects`; present in every prior version. |
| `spec.minKubeVersion` not informed | Same as prior versions. |
| "APIs deprecated/removed in v1.25" for `endpointslices`, `horizontalpodautoscalers`, `poddisruptionbudgets` | False positive: those are RBAC `apiGroups` and the validator matches on group+resource. The rules are required by the operator — do not delete them. |

A failure in `check_required_fields` mentioning `containerImage` means step 2
was missed or used a tag instead of the digest.

## 4. Open the pull requests

One PR per repo, from a branch based on the upstream default branch. Each PR
contains a single DCO-signed commit that adds only
`operators/marin3r/<version>/`.

```bash
# community-operators-prod (OCP)
git switch -c marin3r-${VERSION} origin/main
mkdir -p operators/marin3r/${VERSION}
cp -r /path/to/work/${VERSION}/{manifests,metadata,tests} operators/marin3r/${VERSION}/
git add operators/marin3r/${VERSION}
git commit -s -m "operator marin3r (${VERSION})"
git push -u <your-fork> marin3r-${VERSION}
gh pr create --repo redhat-openshift-ecosystem/community-operators-prod \
    --title "operator marin3r (${VERSION})" --body "<PR template, all boxes checked>"

# k8s-operatorhub/community-operators (OperatorHub.io)
git switch -c marin3r-${VERSION} origin/main
mkdir -p operators/marin3r/${VERSION}
cp -r /path/to/work/${VERSION}/{manifests,metadata,tests} operators/marin3r/${VERSION}/
cp operators/marin3r/<previous-version>/bundle.Dockerfile operators/marin3r/${VERSION}/
git add operators/marin3r/${VERSION}
git commit -s -m "Add marin3r release ${VERSION}"
git push -u <your-fork> marin3r-${VERSION}
gh pr create --repo k8s-operatorhub/community-operators \
    --title "operator [R] marin3r (${VERSION})" --body "<PR template, all boxes checked>"
```

Differences between the two repos:

- koh version directories include a `bundle.Dockerfile`; prod ones do not.
  Copy the previous version's file (its `COPY` paths are stale but inert — the
  pipeline builds the bundle itself). Its labels must match the bundle
  metadata: `operator-sdk-v1.42.3`, `go.kubebuilder.io/v4`.
- koh runs `kiwi` / `lemon` / `orange` (bundle test on kind, install from
  scratch, deploy on k8s) and auto-merges through `framework-automation` once
  `package-validated` and `installation-validated` are set.
- prod runs static checks plus a hosted pipeline (preflight / DeployableByOLM)
  and auto-merges through `rh-operator-bundle-bot` once approved.

The order between the two PRs does not matter.

## 5. Verify publication

Merging is not the end: confirm the artifacts and the published indices.

1. **Bundle images exist**
   - prod: `quay.io/community-operator-pipeline-prod/marin3r:<version>`
   - koh: `quay.io/operatorhubio/marin3r:v<version>`
2. **Pipelines passed** — the prod PR must carry
   `operator-hosted-pipeline/passed` and `operator-release-pipeline/passed`;
   the release pipeline comment lists every updated index.
3. **Published indices serve the new head.** Render the live indices with
   `opm` and inspect the marin3r channels — never verify from the repo or from
   local state:

   ```bash
opm render quay.io/operatorhubio/catalog:latest > koh.jsonl
opm render registry.redhat.io/redhat/community-operator-index:v4.21 > ocp.jsonl

   jq -r 'select(.schema == "olm.channel" and .package == "marin3r")
          | "\(.name): \(.entries[-1].name)"' koh.jsonl ocp.jsonl
   # alpha: marin3r.v<version>
   # stable: marin3r.v<version>
   ```

   Check the oldest and newest OCP indices as well (`v4.12`, `v5.1` at the
   time of writing). `registry.redhat.io` allows anonymous reads. The OCP
   release pipeline updates all supported indices; the koh index is rebuilt
   nightly, so it can lag the merge by a few hours.
4. **Published CSV identity** — extract the published bundle image and confirm
   `name: marin3r.v<version>`, `version: <version>`, and the digest-form
   `containerImage` annotation. The operatorhub.io website is a JS application
   and exposes no version strings in static HTML; verify the index it serves,
   not the rendered page.

## Failure modes

1. **`containerImage` must appear at least twice in the CSV and be pullable.**
   koh's `check_image_availability` greps the CSV for the annotation value
   (must be ≥2 occurrences) and then `podman pull`s it.
   - Tagless (`quay.io/3scale-sre/marin3r`) resolves to `:latest`, which this
     registry does not publish, so the pull fails.
   - A tag (`:v0.14.1`) pulls fine but appears only once (the annotation), so
     the grep fails. The Deployment lines use the digest form.
   - Only the digest reference satisfies both. The prod static check reports
     the tagless value as `check_required_fields: CSV contains an invalid value
     for metadata.annotations.containerImage` — treat that as a real failure.
2. **One force-push per PR.** The prod pipeline holds one Kubernetes Lease per
   PR (`operator-hosted-pipeline-pr-<n>`, 90 minutes). Repeated force-pushes
   create overlapping runs and the last one can die in `acquire-lease` with
   `context deadline exceeded` — infrastructure, not content. Reproduce the
   checks locally first. Recovery is the documented
   `/pipeline restart operator-hosted-pipeline` comment on the PR.
3. **Don't trust a warning's category.** The "APIs deprecated/removed in v1.25"
   warning is an upstream false positive on RBAC rules
   (`operator-framework/api` matches group+resource). It cannot be silenced
   from the bundle and the rules must stay.
4. **Entry order in `olm.channel` blobs is oldest-first.** The channel head is
   `.entries[-1]`, not `.entries[0]`.
