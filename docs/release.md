# Release

Releases are cut by CI. Nothing is published from a workstation, and no release needs a
review approval: the generated pull request is merged by Tide once the repository checks
pass.

`VERSION` in the Makefile always names the version being built. While a patch line is in
flight it carries the alpha suffix (`0.13.6-alpha.2`); it only loses it when a stable
release promotes that line. `go-generate` embeds it in `api/pkg/version/zz_generated.go`,
which is committed, so `bump-release` only has to record the version in the Makefile.

Staging follows the `alpha` channel with `Automatic` approval. Production follows
`stable` with `Manual` approval. Before this pipeline existed the alpha channel mirrored
stable, so both resolved to the same CSV; it now diverges, by design.

## Alpha

Every merge to `main` publishes an alpha of the patch line `main` is on.

| Step | What runs |
|---|---|
| 1 | `alpha-release.yaml` fires on the merged pull request; `release.yaml` computes the next version with `hack/next-release-version.sh alpha` once it holds the repository-wide release lock |
| 2 | `release.yaml` bumps `VERSION`, regenerates the bundle, builds and pushes the operator and bundle images |
| 3 | the catalog is updated with the rendered CSV and a new alpha entry |
| 4 | a pull request labelled `automated/release` is opened, or the one already open for that version is updated in place and moved to the current `main`; its title names the `main` commit it was built from. Tide merges it |
| 5 | `catalog.yaml` builds and pushes the catalog image and creates a prerelease |

Runs are serialised on a repository-wide lock and resolve their version inside it, so a
burst of merges cannot produce two runs that both claim the same alpha. A run that lands
on the version an open pull request is already preparing updates that pull request
instead of closing it and opening an identical one.

If the version is tagged while a run is preparing — its pull request merged — the run
stops before publishing anything, so a released version's images are never overwritten
with a rebuild of a different tree.

An alpha is discardable. A later merge that computes a *different* version closes the
pull request and deletes its branch, and that version never appears in the catalog; its
images stay in the registry, unreferenced. A merge that computes the *same* version
rebuilds the same pull request, replacing the images under the same tags.

## Stable

Two workflows, both `workflow_dispatch` only:

| Workflow | Version | Use |
|---|---|---|
| `new-stable-patch-release` | promotes the alpha line in progress (`0.13.6-alpha.2` → `0.13.6`), or the next patch when `main` is already stable | ship what staging has been running |
| `new-stable-minor-release` | next minor (`0.13.5` → `0.14.0`) | ship a new feature line |

Both accept:

- `version_override` — release an exact `X.Y.Z` instead of the computed one.
- `dry_run` — print the computed version and stop, touching nothing. Use it first when
  unsure: a released version number cannot be reused.

The run is unattended after dispatch: same steps as alpha, except the entry goes to both
the alpha and stable channels and `catalog.yaml` publishes a final release plus the
`api/vX.Y.Z` module tag.

A stable dispatch supersedes any alpha pull request in flight. An alpha that merges while
a stable release is open is skipped, and the next merge picks it up.

## Catalog entries

Stable entries carry `skipRange: ">=<previous> <new>"`, including patch releases — that
is the convention this channel has always followed. Alpha entries never carry one.

Skipping a broken bundle is still a manual edit: add the entry comment explaining why, as
the file already does for `v0.12.0`–`v0.12.2`. The automation only appends.

## Recovering a failed run

Every stage is idempotent:

- the release pull request is updated in place on re-run when it is still open, and
  opened again when it is not; images are pushed again under the same tags, so a rebuild
  of the same version replaces them;
- `catalog.yaml` skips tagging when the GitHub release already exists, and can be re-run
  from the Actions tab with `workflow_dispatch`;
- `catalog-add-entry` refuses to add an entry that is already present.

## Local equivalents

`make prepare-alpha-release` and `make prepare-stable-release` still work for inspecting
the generated files, but they always need an explicit `VERSION` and nothing publishes on
their behalf:

```bash
make prepare-alpha-release VERSION=0.13.6-alpha.1
make bundle-publish VERSION=0.13.6-alpha.1
make catalog-add-bundle-to-alpha VERSION=0.13.6-alpha.1
```

`catalog-add-entry` uses the `yq` on `PATH` (the repository has no vendored copy). Do not
push the result by hand: it bypasses the checks and the catalog image stage.
