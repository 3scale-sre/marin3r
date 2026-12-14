package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/apimachinery/pkg/util/wait"
)

// CatalogServerImage matches the host-side opm version used to validate the FBC.
const CatalogServerImage = "quay.io/operator-framework/opm:v1.23.0@sha256:e8f666250b4ed40ee60883b99631d5b176c96f91dd66c9a7868eb1ea228eeda3"

const catalogRepository = "quay.io/3scale-sre/marin3r-catalog"

var immutableCatalog = regexp.MustCompile(`^[^\s@]+@sha256:[a-f0-9]{64}$`)

// Baseline records the exact published input, independently of moving Git refs.
type Baseline struct {
	Catalog          string   `json:"catalog"`
	CSV              string   `json:"csv"`
	Bundle           string   `json:"bundle"`
	Version          string   `json:"version"`
	CandidateVersion string   `json:"candidateVersion"`
	Images           []string `json:"images"`
}

type catalogObject map[string]any

// ResolveBaseline freezes the published catalog before asking its registry API
// for the stable graph head. An immutable override bypasses all moving inputs.
func (r *Run) ResolveBaseline(ctx context.Context) (*Baseline, error) {
	catalog := os.Getenv("MARIN3R_E2E_BASELINE_CATALOG")
	if catalog == "" {
		ref := catalogRepository + ":latest"
		output, err := r.Command(ctx, r.RepoRoot, "skopeo", "inspect", "docker://"+ref, "--format", "{{.Digest}}")

		if err != nil {
			return nil, fmt.Errorf("freezing published catalog %s: %w", ref, err)
		}

		catalog = catalogRepository + "@" + strings.TrimSpace(string(output))
	}

	if !immutableCatalog.MatchString(catalog) {
		return nil, fmt.Errorf("baseline catalog must be immutable (repository@sha256:digest): %q", catalog)
	}

	csv, err := r.catalogStableHead(ctx, catalog)
	if err != nil {
		return nil, err
	}

	objects, err := r.renderCatalog(ctx, catalog, false)
	if err != nil {
		return nil, err
	}

	baseline, err := baselineIdentity(objects, csv, r.ID)
	if err != nil {
		return nil, err
	}

	baseline.Catalog = catalog

	if err := r.WriteJSON("baseline.json", baseline); err != nil {
		return nil, err
	}

	return baseline, nil
}

func (r *Run) catalogStableHead(ctx context.Context, catalog string) (_ string, resultErr error) {
	token := string(uuid.NewUUID())
	name := "marin3r-e2e-catalog-" + r.ID + "-" + token
	label := "marin3r.e2e.catalog=" + token

	// Find the container by its unique ownership label even when cancellation
	// interrupts run after creation but before the runtime returns its ID.
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()

		output, err := r.Command(cleanupCtx, r.RepoRoot, r.Runtime, "ps", "--all", "--quiet", "--filter", "label="+label)
		if err != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("finding owned baseline catalog container: %w", err))

			return
		}

		ids := strings.Fields(string(output))
		if len(ids) == 0 {
			return
		}

		_, err = r.Command(cleanupCtx, r.RepoRoot, r.Runtime, append([]string{"rm", "--force"}, ids...)...)
		if err != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("removing owned baseline catalog container: %w", err))
		}
	}()

	if _, err := r.Command(ctx, r.RepoRoot, r.Runtime, "run", "--detach", "--name", name, "--label", label, "--publish", "127.0.0.1::50051", catalog); err != nil {
		return "", fmt.Errorf("starting baseline catalog %s: %w", catalog, err)
	}

	output, err := r.Command(ctx, r.RepoRoot, r.Runtime, "port", name, "50051/tcp")
	if err != nil {
		return "", fmt.Errorf("finding baseline catalog port: %w", err)
	}

	address := strings.TrimSpace(string(output))
	host, port, err := net.SplitHostPort(address)

	if err != nil || host != "127.0.0.1" || port == "" {
		return "", fmt.Errorf("baseline catalog returned an invalid localhost endpoint %q", address)
	}

	var response []byte

	var lastErr error

	err = wait.PollUntilContextTimeout(ctx, time.Second, 2*time.Minute, true, func(ctx context.Context) (bool, error) {
		response, lastErr = r.Command(ctx, r.RepoRoot, filepath.Join(r.RepoRoot, "bin", "grpcurl"),
			"-plaintext", "-connect-timeout", "2", "-max-time", "5",
			"-d", `{"name":"marin3r"}`, address, "api.Registry/GetPackage")

		return lastErr == nil, nil
	})
	if err != nil {
		return "", fmt.Errorf("waiting for baseline catalog registry API: %w", errors.Join(err, lastErr))
	}

	return packageStableHead(response)
}

func packageStableHead(data []byte) (string, error) {
	var pkg struct {
		Name     string `json:"name"`
		Channels []struct {
			Name    string `json:"name"`
			CSVName string `json:"csvName"`
		} `json:"channels"`
	}

	if err := json.Unmarshal(data, &pkg); err != nil {
		return "", fmt.Errorf("decoding baseline catalog package: %w", err)
	}

	if pkg.Name != "marin3r" {
		return "", fmt.Errorf("baseline catalog returned package %q instead of marin3r", pkg.Name)
	}

	var selected string

	for _, channel := range pkg.Channels {
		if channel.Name != "stable" {
			continue
		}

		if selected != "" {
			return "", errors.New("baseline catalog returned duplicate stable channels")
		}

		if channel.CSVName == "" {
			return "", errors.New("baseline catalog stable channel has no head")
		}

		selected = channel.CSVName
	}

	if selected == "" {
		return "", errors.New("baseline catalog package has no stable channel")
	}

	return selected, nil
}

func baselineIdentity(objects []catalogObject, csv, runID string) (*Baseline, error) {
	version, err := semver.StrictNewVersion(strings.TrimPrefix(csv, "marin3r.v"))
	if err != nil {
		return nil, fmt.Errorf("parsing baseline version: %w", err)
	}

	if !strings.HasPrefix(csv, "marin3r.v") || version.Prerelease() != "" {
		return nil, fmt.Errorf("invalid stable baseline CSV %q", csv)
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
