package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	"sigs.k8s.io/yaml"
)

// CatalogServerImage matches the host-side opm version used to validate the FBC.
const CatalogServerImage = "quay.io/operator-framework/opm:v1.23.0@sha256:e8f666250b4ed40ee60883b99631d5b176c96f91dd66c9a7868eb1ea228eeda3"

const catalogRepository = "quay.io/3scale-sre/marin3r-catalog"

var immutableCatalog = regexp.MustCompile(`^.+@sha256:[a-f0-9]{64}$`)

// Baseline records the exact published input, independently of moving Git refs.
type Baseline struct {
	Catalog          string   `json:"catalog"`
	CSV              string   `json:"csv"`
	Bundle           string   `json:"bundle"`
	Version          string   `json:"version"`
	CandidateVersion string   `json:"candidateVersion"`
	CatalogCommit    string   `json:"catalogCommit,omitempty"`
	Images           []string `json:"images"`
}

type catalogObject map[string]any

// ResolveBaseline selects this project's highest published stable SemVer, not a
// generic OLM graph head. An immutable override is resolved entirely from that
// image, never from today's catalog branch.
func (r *Run) ResolveBaseline(ctx context.Context) (*Baseline, error) {
	catalog := os.Getenv("MARIN3R_E2E_BASELINE_CATALOG")

	var expectedCSV, commit string

	if catalog == "" {
		var err error

		expectedCSV, commit, err = r.publishedStable(ctx)
		if err != nil {
			return nil, err
		}

		version := strings.TrimPrefix(expectedCSV, "marin3r.v")
		ref := catalogRepository + ":v" + version
		output, err := r.Command(ctx, r.RepoRoot, "skopeo", "inspect", "docker://"+ref, "--format", "{{.Digest}}")

		if err != nil {
			return nil, fmt.Errorf("freezing published catalog %s: %w", ref, err)
		}

		catalog = catalogRepository + "@" + strings.TrimSpace(string(output))
	}

	if !immutableCatalog.MatchString(catalog) {
		return nil, fmt.Errorf("baseline catalog must be immutable (repository@sha256:digest): %q", catalog)
	}

	objects, err := r.renderCatalog(ctx, catalog, false)
	if err != nil {
		return nil, err
	}

	csv, err := stableCSV(objects, nil)
	if err != nil {
		return nil, err
	}

	if expectedCSV != "" && csv != expectedCSV {
		return nil, fmt.Errorf("published catalog stable version %s differs from pinned branch selection %s", csv, expectedCSV)
	}

	baseline, err := baselineIdentity(objects, csv, r.ID)
	if err != nil {
		return nil, err
	}

	baseline.Catalog = catalog
	baseline.CatalogCommit = commit

	if err := r.WriteJSON("baseline.json", baseline); err != nil {
		return nil, err
	}

	return baseline, nil
}

// publishedStable pins the catalog branch once. The publisher checkpoints a new
// channel entry before publishing its catalog image, so unfinished ledger entries
// must not become upgrade baselines. Legacy entries predate the ledger.
func (r *Run) publishedStable(ctx context.Context) (string, string, error) {
	output, err := r.Command(ctx, r.RepoRoot, "git", "ls-remote", "https://github.com/3scale-sre/marin3r.git", "refs/heads/catalog")
	if err != nil {
		return "", "", fmt.Errorf("resolving catalog branch: %w", err)
	}

	fields := strings.Fields(string(output))
	if len(fields) != 2 {
		return "", "", fmt.Errorf("expected one catalog branch, got %q", output)
	}

	commit := fields[0]
	base := "https://raw.githubusercontent.com/3scale-sre/marin3r/" + commit + "/"

	channelData, err := fetchCatalogFile(ctx, base+"catalog/marin3r/stable-channel.yaml")
	if err != nil {
		return "", "", err
	}

	var channel catalogObject
	if err := yaml.Unmarshal(channelData, &channel); err != nil {
		return "", "", fmt.Errorf("decoding stable channel: %w", err)
	}

	ledgerData, err := fetchCatalogFile(ctx, base+"release-state.json")
	if err != nil {
		return "", "", err
	}

	excluded, err := unpublishedVersions(ledgerData)
	if err != nil {
		return "", "", err
	}

	csv, err := stableCSV([]catalogObject{channel}, excluded)

	return csv, commit, err
}

func fetchCatalogFile(ctx context.Context, url string) (_ []byte, resultErr error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("creating catalog request: %w", err)
	}

	client := &http.Client{Timeout: time.Minute}

	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("fetching %s: %w", url, err)
	}

	defer func() {
		resultErr = errors.Join(resultErr, response.Body.Close())
	}()

	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetching %s: HTTP %d", url, response.StatusCode)
	}

	data, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", url, err)
	}

	return data, nil
}

func unpublishedVersions(data []byte) (map[string]bool, error) {
	var ledger struct {
		Schema   int `json:"schema"`
		Releases []struct {
			Version string `json:"version"`
			Phase   string `json:"phase"`
		} `json:"releases"`
	}

	if err := json.Unmarshal(data, &ledger); err != nil {
		return nil, fmt.Errorf("decoding release ledger: %w", err)
	}

	if ledger.Schema != 2 {
		return nil, fmt.Errorf("unsupported release ledger schema %d", ledger.Schema)
	}

	excluded := make(map[string]bool)

	for _, release := range ledger.Releases {
		if release.Phase != "published" {
			excluded["marin3r.v"+release.Version] = true
		}
	}

	return excluded, nil
}

func stableCSV(objects []catalogObject, excluded map[string]bool) (string, error) {
	var selected string

	var highest *semver.Version

	for _, object := range objects {
		if object["schema"] != "olm.channel" || object["package"] != "marin3r" || object["name"] != "stable" {
			continue
		}

		entries, ok := object["entries"].([]any)
		if !ok {
			return "", errors.New("stable channel has no entries")
		}

		for _, entry := range entries {
			fields, ok := entry.(map[string]any)
			if !ok {
				return "", errors.New("invalid stable channel entry")
			}

			name, _ := fields["name"].(string)
			version, err := semver.StrictNewVersion(strings.TrimPrefix(name, "marin3r.v"))

			if err != nil || !strings.HasPrefix(name, "marin3r.v") {
				return "", fmt.Errorf("invalid stable CSV identity %q", name)
			}

			if version.Prerelease() != "" {
				return "", fmt.Errorf("stable channel contains prerelease %q", name)
			}

			if !excluded[name] && (highest == nil || version.GreaterThan(highest)) {
				selected, highest = name, version
			}
		}
	}

	if highest == nil {
		return "", errors.New("catalog contains no published marin3r stable entries")
	}

	return selected, nil
}

func baselineIdentity(objects []catalogObject, csv, runID string) (*Baseline, error) {
	version, err := semver.StrictNewVersion(strings.TrimPrefix(csv, "marin3r.v"))
	if err != nil {
		return nil, fmt.Errorf("parsing baseline version: %w", err)
	}

	candidate := fmt.Sprintf("%d.%d.%d-alpha.e2e-%s", version.Major(), version.Minor(), version.Patch()+1, runID)
	candidateVersion, err := semver.StrictNewVersion(candidate)

	if err != nil || !candidateVersion.GreaterThan(version) {
		return nil, fmt.Errorf("invalid candidate version %q above %s", candidate, version)
	}

	baseline := &Baseline{CSV: csv, Version: version.String(), CandidateVersion: candidate}

	for _, object := range objects {
		if object["name"] == "marin3r.v"+candidate {
			return nil, fmt.Errorf("candidate %s already exists in frozen catalog", candidate)
		}

		if object["schema"] != "olm.bundle" || object["name"] != csv {
			continue
		}

		baseline.Bundle, _ = object["image"].(string)

		related, _ := object["relatedImages"].([]any)
		for _, value := range related {
			image, ok := value.(map[string]any)
			if !ok {
				continue
			}

			ref, _ := image["image"].(string)
			if ref != "" && ref != baseline.Bundle && !slices.Contains(baseline.Images, ref) {
				baseline.Images = append(baseline.Images, ref)
			}
		}
	}

	if !immutableCatalog.MatchString(baseline.Bundle) {
		return nil, fmt.Errorf("baseline %s has no immutable bundle reference", csv)
	}

	return baseline, nil
}

func (r *Run) renderCatalog(ctx context.Context, image string, local bool) ([]catalogObject, error) {
	args := []string{"render", image, "-o", "json"}
	if local {
		args = append(args, "--use-http")
	}

	data, err := r.Command(ctx, r.RepoRoot, filepath.Join(r.RepoRoot, "bin", "opm-v1.23.0"), args...)
	if err != nil {
		return nil, fmt.Errorf("rendering %s: %w", image, err)
	}

	return decodeCatalog(data)
}

func decodeCatalog(data []byte) ([]catalogObject, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()

	var objects []catalogObject

	for {
		var object catalogObject
		if err := decoder.Decode(&object); err != nil {
			if errors.Is(err, io.EOF) {
				return objects, nil
			}

			return nil, fmt.Errorf("decoding catalog object: %w", err)
		}

		objects = append(objects, object)
	}
}

// BuildCatalog creates either a single-bundle installation catalog or a frozen
// baseline plus one synthetic upgrade edge. SDK v1.42.3 cannot extend this
// package's skip-only historical entries; opm validates and OLM resolves the FBC.
func (r *Run) BuildCatalog(ctx context.Context, image string, baseline *Baseline, candidate *Candidate) error {
	bundles, err := r.renderCatalog(ctx, candidate.Bundle, true)
	if err != nil {
		return err
	}

	objects, err := r.catalogObjects(ctx, baseline, candidate, bundles)
	if err != nil {
		return err
	}

	directory := "catalog"
	if baseline != nil {
		directory = "upgrade-catalog"
	}

	root := filepath.Join(r.Artifacts, directory)

	configs := filepath.Join(root, "configs")
	if err := os.MkdirAll(configs, 0o755); err != nil {
		return fmt.Errorf("creating test catalog: %w", err)
	}

	for i, object := range objects {
		if err := r.WriteJSON(filepath.Join(directory, "configs", fmt.Sprintf("%04d.json", i)), object); err != nil {
			return err
		}
	}

	dockerfile := "FROM " + CatalogServerImage + "\nENTRYPOINT [\"/bin/opm\"]\nCMD [\"serve\", \"/configs\"]\nADD . /configs\nLABEL operators.operatorframework.io.index.configs.v1=/configs\n"
	path := filepath.Join(root, "Dockerfile")

	if err := os.WriteFile(path, []byte(dockerfile), 0o600); err != nil {
		return fmt.Errorf("writing test catalog Dockerfile: %w", err)
	}

	if _, err := r.Command(ctx, r.RepoRoot, filepath.Join(r.RepoRoot, "bin", "opm-v1.23.0"), "validate", configs); err != nil {
		return err
	}

	if _, err := r.Command(ctx, r.RepoRoot, r.Runtime, "build", "-t", image, "-f", path, configs); err != nil {
		return err
	}

	return r.pushImage(ctx, image)
}

func (r *Run) catalogObjects(ctx context.Context, baseline *Baseline, candidate *Candidate, bundles []catalogObject) ([]catalogObject, error) {
	csv := "marin3r.v" + candidate.Version
	if baseline == nil {
		objects := []catalogObject{
			{"schema": "olm.package", "name": "marin3r", "defaultChannel": "stable"},
			{"schema": "olm.channel", "package": "marin3r", "name": "stable", "entries": []any{map[string]any{"name": csv}}},
		}

		return append(objects, bundles...), nil
	}

	objects, err := r.renderCatalog(ctx, baseline.Catalog, false)
	if err != nil {
		return nil, err
	}

	for _, object := range objects {
		if object["schema"] == "olm.bundle" && object["name"] == csv {
			return nil, fmt.Errorf("candidate %s already exists in frozen catalog", csv)
		}

		if object["schema"] == "olm.channel" && object["package"] == "marin3r" && object["name"] == "stable" {
			entries, ok := object["entries"].([]any)
			if !ok {
				return nil, errors.New("baseline stable channel has no entries")
			}

			object["entries"] = append(entries, map[string]any{"name": csv, "replaces": baseline.CSV})
		}
	}

	return append(objects, bundles...), nil
}
