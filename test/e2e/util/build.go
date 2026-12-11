package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
)

// BuildCandidate generates release-like artifacts only in a detached, external
// worktree. The development checkout and its generated release files are untouched.
func (r *Run) BuildCandidate(ctx context.Context, candidateVersion string, withBundle bool) (_ *Candidate, resultErr error) {
	if r.Candidate != nil {
		if r.Candidate.Version != candidateVersion || (withBundle && r.Candidate.Bundle == "") {
			return nil, fmt.Errorf("candidate already built as %s; refusing a second candidate build", r.Candidate.Version)
		}

		return r.Candidate, nil
	}

	if _, err := semver.StrictNewVersion(candidateVersion); err != nil {
		return nil, fmt.Errorf("invalid candidate version %q: %w", candidateVersion, err)
	}

	if err := os.MkdirAll(r.Artifacts, 0755); err != nil {
		return nil, fmt.Errorf("create build artifact directory: %w", err)
	}

	buildLog, err := os.OpenFile(filepath.Join(r.Artifacts, "build.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return nil, fmt.Errorf("open candidate build log: %w", err)
	}

	defer func() {
		resultErr = errors.Join(resultErr, buildLog.Close())
	}()

	command := func(dir, name string, args ...string) ([]byte, error) {
		if _, err := fmt.Fprintf(buildLog, "\nRunning %s %s\n", name, strings.Join(args, " ")); err != nil {
			return nil, fmt.Errorf("write build command: %w", err)
		}

		output, err := r.Command(ctx, dir, name, args...)
		if _, writeErr := buildLog.Write(output); writeErr != nil {
			return output, errors.Join(err, fmt.Errorf("write candidate build log: %w", writeErr))
		}

		if err != nil {
			_, writeErr := fmt.Fprintln(buildLog, err)
			err = errors.Join(err, writeErr)
		}

		return output, err
	}

	revision, err := command(r.RepoRoot, "git", "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}

	worktree, err := os.MkdirTemp("", "marin3r-e2e-source-")
	if err != nil {
		return nil, fmt.Errorf("create disposable source directory: %w", err)
	}

	if _, err := command(r.RepoRoot, "git", "worktree", "add", "--detach", worktree, strings.TrimSpace(string(revision))); err != nil {
		return nil, errors.Join(err, os.RemoveAll(worktree))
	}

	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()

		_, err := r.Command(cleanupCtx, r.RepoRoot, "git", "worktree", "remove", "--force", worktree)
		if err != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("remove disposable candidate worktree: %w", err))
		}
	}()

	if err := os.Symlink(filepath.Join(r.RepoRoot, "bin"), filepath.Join(worktree, "bin")); err != nil {
		return nil, fmt.Errorf("reuse pinned candidate build tools: %w", err)
	}

	imageBase := r.Registry + "/marin3r-" + r.ID
	candidate := &Candidate{Revision: strings.TrimSpace(string(revision)), Version: candidateVersion, Image: imageBase + ":v" + candidateVersion}
	variables := []string{"VERSION=" + candidateVersion, "IMG=" + candidate.Image, "IMAGE_TAG_BASE=" + imageBase, "CONTAINER_TOOL=" + r.Runtime}

	makeTargets := func(targets ...string) error {
		args := append([]string{"--no-print-directory"}, targets...)
		_, err := command(worktree, "make", append(args, variables...)...)

		return err
	}
	if err := makeTargets("go-generate", "generate", "manifests"); err != nil {
		return nil, err
	}

	if !withBundle {
		rendered, err := command(worktree, filepath.Join(r.RepoRoot, "bin", "kustomize"), "build", "config/test")
		if err != nil {
			return nil, err
		}

		if err := r.persistKustomize(rendered, candidate.Image); err != nil {
			return nil, err
		}
	}

	if withBundle {
		if err := makeTargets("bundle", "CHANNELS=alpha,stable", "DEFAULT_CHANNEL=stable"); err != nil {
			return nil, err
		}
	}

	if err := makeTargets("container-build"); err != nil {
		return nil, err
	}

	if err := r.pushImage(ctx, candidate.Image); err != nil {
		return nil, err
	}

	if withBundle {
		candidate.Bundle = imageBase + "-bundle:v" + candidateVersion

		if err := makeTargets("bundle-validate"); err != nil {
			return nil, err
		}

		if err := makeTargets("bundle-build", "BUNDLE_IMG="+candidate.Bundle); err != nil {
			return nil, err
		}

		if err := r.pushImage(ctx, candidate.Bundle); err != nil {
			return nil, err
		}

		if err := copyBuildArtifacts(filepath.Join(worktree, "bundle"), filepath.Join(r.Artifacts, "bundle")); err != nil {
			return nil, err
		}
	}

	if err := r.WriteJSON("candidate.json", candidate); err != nil {
		return nil, err
	}

	r.Candidate = candidate

	return candidate, nil
}

// The run registry deliberately serves HTTP and is isolated to the kind run.
func (r *Run) pushImage(ctx context.Context, image string) error {
	args := []string{"push"}
	if r.Runtime == "podman" {
		args = append(args, "--tls-verify=false")
	}

	_, err := r.Command(ctx, r.RepoRoot, r.Runtime, append(args, image)...)

	return err
}

// Preserve the complete broad config/test overlay, replacing only the operator
// images and MARIN3R_IMAGE values hardcoded to :test by that overlay.
func (r *Run) persistKustomize(rendered []byte, image string) error {
	decoder := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(rendered), 4096)

	var output bytes.Buffer

	for {
		object := &unstructured.Unstructured{}
		if err := decoder.Decode(&object.Object); err != nil {
			if err == io.EOF {
				break
			}

			return fmt.Errorf("decode rendered config/test: %w", err)
		}

		if len(object.Object) == 0 {
			continue
		}

		if object.GetKind() == "Deployment" && (object.GetName() == "marin3r-controller-manager" || object.GetName() == "marin3r-controller-webhook") {
			containers, _, err := unstructured.NestedSlice(object.Object, "spec", "template", "spec", "containers")
			if err != nil {
				return fmt.Errorf("read rendered operator containers: %w", err)
			}

			for _, entry := range containers {
				container := entry.(map[string]any)
				oldImage, _ := container["image"].(string)

				if strings.HasPrefix(oldImage, "quay.io/3scale-sre/marin3r:") || strings.HasPrefix(oldImage, "controller:") {
					container["image"] = image
				}

				environment, _ := container["env"].([]any)
				for _, value := range environment {
					variable := value.(map[string]any)
					if variable["name"] == "MARIN3R_IMAGE" {
						variable["value"] = image
						delete(variable, "valueFrom")
					}
				}
			}

			if err := unstructured.SetNestedSlice(object.Object, containers, "spec", "template", "spec", "containers"); err != nil {
				return fmt.Errorf("set rendered candidate images: %w", err)
			}
		}

		data, err := json.Marshal(object.Object)
		if err != nil {
			return fmt.Errorf("encode rendered config/test: %w", err)
		}

		output.WriteString("---\n")
		output.Write(data)
		output.WriteByte('\n')
	}

	if err := os.WriteFile(filepath.Join(r.Artifacts, "kustomize.yaml"), output.Bytes(), 0600); err != nil {
		return fmt.Errorf("persist rendered config/test: %w", err)
	}

	return nil
}

func copyBuildArtifacts(source, destination string) error {
	return filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("read build artifact %s: %w", path, walkErr)
		}

		relative, err := filepath.Rel(source, path)
		if err != nil {
			return fmt.Errorf("resolve build artifact path: %w", err)
		}

		target := filepath.Join(destination, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, 0755)
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read build artifact %s: %w", path, err)
		}

		if err := os.WriteFile(target, data, 0600); err != nil {
			return fmt.Errorf("persist build artifact %s: %w", target, err)
		}

		return nil
	})
}
