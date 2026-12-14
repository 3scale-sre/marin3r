package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	operatorv1alpha1 "github.com/3scale-sre/marin3r/api/operator.marin3r/v1alpha1"
	"github.com/onsi/ginkgo/v2"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Run is the serializable identity shared by every Ginkgo process in one lane.
type Run struct {
	ID                  string     `json:"id"`
	Mode                string     `json:"mode"`
	RepoRoot            string     `json:"repoRoot"`
	Artifacts           string     `json:"artifacts"`
	Kubeconfig          string     `json:"kubeconfig"`
	ClusterName         string     `json:"clusterName"`
	Runtime             string     `json:"runtime"`
	Registry            string     `json:"registry"`
	InstallNamespace    string     `json:"installNamespace"`
	UnselectedNamespace string     `json:"unselectedNamespace"`
	WorkloadNamespaces  []string   `json:"workloadNamespaces"`
	Candidate           *Candidate `json:"candidate,omitempty"`
	Baseline            *Baseline  `json:"baseline,omitempty"`
	UpgradeCatalog      string     `json:"upgradeCatalog,omitempty"`
}

type Candidate struct {
	Revision string `json:"revision"`
	Version  string `json:"version"`
	Image    string `json:"image"`
	Bundle   string `json:"bundle,omitempty"`
	Catalog  string `json:"catalog,omitempty"`
}

func NewRun(mode string, parallelism int) (*Run, error) {
	switch mode {
	case "kustomize", "olm-selected", "olm-upgrade":
	default:
		return nil, fmt.Errorf("unsupported E2E_MODE %q", mode)
	}

	if parallelism < 1 {
		return nil, fmt.Errorf("ginkgo parallel process count must be positive, got %d", parallelism)
	}

	id := strings.TrimSpace(os.Getenv("E2E_RUN_ID"))
	if problems := validation.IsDNS1123Label("e2e-" + id + "-unselected"); id == "" || len(problems) != 0 {
		return nil, fmt.Errorf("E2E_RUN_ID %q cannot identify run namespaces: %v", id, problems)
	}

	root, err := exec.CommandContext(context.Background(), "git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return nil, fmt.Errorf("locate e2e repository root: %w", err)
	}

	artifacts := os.Getenv("E2E_ARTIFACTS")
	if artifacts == "" {
		return nil, errors.New("E2E_ARTIFACTS must name the infrastructure artifact directory")
	}

	artifacts, err = filepath.Abs(artifacts)
	if err != nil {
		return nil, fmt.Errorf("resolve artifact directory: %w", err)
	}

	kubeconfig := os.Getenv("E2E_KUBECONFIG")
	if kubeconfig == "" {
		kubeconfig = os.Getenv("KUBECONFIG")
	}

	if kubeconfig == "" {
		return nil, errors.New("E2E_KUBECONFIG or KUBECONFIG must explicitly select the run cluster")
	}

	kubeconfig, err = filepath.Abs(kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("resolve kubeconfig: %w", err)
	}

	data, err := os.ReadFile(filepath.Join(artifacts, "infrastructure.json"))
	if err != nil {
		return nil, fmt.Errorf("read infrastructure identity: %w", err)
	}

	var infrastructure struct {
		Registry string `json:"registry"`
	}

	if err := json.Unmarshal(data, &infrastructure); err != nil {
		return nil, fmt.Errorf("decode infrastructure identity: %w", err)
	}

	if infrastructure.Registry == "" {
		return nil, errors.New("infrastructure.json has no registry address")
	}

	r := &Run{ID: id, Mode: mode, RepoRoot: strings.TrimSpace(string(root)), Artifacts: artifacts,
		Kubeconfig: kubeconfig, ClusterName: os.Getenv("E2E_CLUSTER_NAME"), Runtime: os.Getenv("CONTAINER_TOOL"),
		Registry: infrastructure.Registry, InstallNamespace: "marin3r-system", UnselectedNamespace: "e2e-" + id + "-unselected"}
	if r.Runtime == "" {
		r.Runtime = "podman"
	}

	for process := 1; process <= parallelism; process++ {
		namespace := fmt.Sprintf("e2e-%s-%d", id, process)
		if problems := validation.IsDNS1123Label(namespace); len(problems) != 0 {
			return nil, fmt.Errorf("invalid workload namespace %q: %v", namespace, problems)
		}

		r.WorkloadNamespaces = append(r.WorkloadNamespaces, namespace)
	}

	if err := r.WriteJSON("run.json", r); err != nil {
		return nil, err
	}

	return r, nil
}

func NewClient() (*rest.Config, client.Client, error) {
	path := os.Getenv("KUBECONFIG")
	if path == "" {
		return nil, nil, errors.New("KUBECONFIG must explicitly select the e2e cluster")
	}

	cfg, err := clientcmd.BuildConfigFromFlags("", path)
	if err != nil {
		return nil, nil, fmt.Errorf("load e2e kubeconfig: %w", err)
	}

	s := runtime.NewScheme()
	for _, register := range []func(*runtime.Scheme) error{scheme.AddToScheme, apiextensionsv1.AddToScheme, marin3rv1alpha1.AddToScheme, operatorv1alpha1.AddToScheme} {
		if err := register(s); err != nil {
			return nil, nil, fmt.Errorf("register e2e Kubernetes types: %w", err)
		}
	}

	c, err := client.New(cfg, client.Options{Scheme: s})
	if err != nil {
		return nil, nil, fmt.Errorf("create e2e Kubernetes client: %w", err)
	}

	return cfg, c, nil
}

func (r *Run) CreateNamespaces(ctx context.Context, c client.Client) error {
	namespaces := append([]string{r.InstallNamespace, r.UnselectedNamespace}, r.WorkloadNamespaces...)
	for _, name := range namespaces {
		namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{"marin3r-e2e-run": r.ID}}}
		if err := c.Create(ctx, namespace); err != nil && !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("create run namespace %s: %w", name, err)
		}
	}

	return nil
}

func (r *Run) Command(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, name, args...)
	command.Dir = dir
	// Replace inherited values rather than relying on duplicate-variable order.
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "KUBECONFIG=") || strings.HasPrefix(entry, "CONTAINER_TOOL=") || strings.HasPrefix(entry, "KIND_EXPERIMENTAL_PROVIDER=") || strings.HasPrefix(entry, "PWD=") || strings.HasPrefix(entry, "GOWORK=") {
			continue
		}

		command.Env = append(command.Env, entry)
	}

	command.Env = append(command.Env, "KUBECONFIG="+r.Kubeconfig, "CONTAINER_TOOL="+r.Runtime, "KIND_EXPERIMENTAL_PROVIDER="+r.Runtime, "PWD="+dir, "GOWORK=auto")

	var captured, stderr bytes.Buffer

	if _, err := fmt.Fprintf(ginkgo.GinkgoWriter, "Running %s %s\n", name, strings.Join(args, " ")); err != nil {
		return nil, fmt.Errorf("write command diagnostic: %w", err)
	}

	command.Stdout = &captured
	command.Stderr = io.MultiWriter(&stderr, ginkgo.GinkgoWriter)

	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return captured.Bytes(), fmt.Errorf("%s %v: %w\n%s\n%s", name, args, ctx.Err(), captured.String(), stderr.String())
		}

		return captured.Bytes(), fmt.Errorf("%s %v: %w\n%s\n%s", name, args, err, captured.String(), stderr.String())
	}

	return captured.Bytes(), nil
}

func (r *Run) WriteJSON(name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode artifact %s: %w", name, err)
	}

	path := filepath.Join(r.Artifacts, name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return fmt.Errorf("create artifact directory: %w", err)
	}

	if err := os.WriteFile(path, append(data, '\n'), 0600); err != nil {
		return fmt.Errorf("write artifact %s: %w", name, err)
	}

	return nil
}
