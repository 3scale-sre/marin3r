package e2e

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// Diagnostics never abandons remaining snapshots because one API or log stream
// failed. Each invocation has its own directory so pre-cleanup evidence survives
// later suite diagnostics and parallel Ginkgo processes cannot overwrite it.
func (r *Run) Diagnostics(ctx context.Context, cfg *rest.Config) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()

	if cfg == nil {
		return errors.New("collect diagnostics: Kubernetes configuration is unavailable")
	}

	configuration := rest.CopyConfig(cfg)
	configuration.Timeout = 10 * time.Second

	resources, err := dynamic.NewForConfig(configuration)
	if err != nil {
		return fmt.Errorf("create diagnostic resource client: %w", err)
	}

	pods, err := kubernetes.NewForConfig(configuration)
	if err != nil {
		return fmt.Errorf("create diagnostic log client: %w", err)
	}

	directory := filepath.Join("diagnostics", time.Now().UTC().Format("20060102T150405.000000000Z")+"-"+strconv.Itoa(os.Getpid()))

	var failures []error

	record := func(description string, err error) {
		if err != nil && !apierrors.IsNotFound(err) {
			failures = append(failures, fmt.Errorf("%s: %w", description, err))
		}
	}

	snapshot := func(resource schema.GroupVersionResource, namespace string) {
		var endpoint dynamic.ResourceInterface = resources.Resource(resource)
		if namespace != "" {
			endpoint = resources.Resource(resource).Namespace(namespace)
		}

		objects, err := endpoint.List(ctx, metav1.ListOptions{})

		name := resource.Resource + ".json"
		if resource.Group != "" {
			name = resource.Group + "-" + name
		}

		if namespace != "" {
			name = filepath.Join(namespace, name)
		}

		if err != nil {
			record(name, err)

			return
		}

		record(name, r.WriteJSON(filepath.Join(directory, name), objects))
	}
	for _, resource := range []schema.GroupVersionResource{
		{Version: "v1", Resource: "nodes"},
		{Version: "v1", Resource: "namespaces"},
		{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"},
		{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "clusterroles"},
		{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "clusterrolebindings"},
		{Group: "admissionregistration.k8s.io", Version: "v1", Resource: "mutatingwebhookconfigurations"},
		{Group: "admissionregistration.k8s.io", Version: "v1", Resource: "validatingwebhookconfigurations"},
		{Group: "apiregistration.k8s.io", Version: "v1", Resource: "apiservices"},
	} {
		snapshot(resource, "")
	}
	// Prioritize operator and workload evidence before optional platform logs.
	namespaces := append([]string{r.InstallNamespace}, r.WorkloadNamespaces...)
	namespaces = append(namespaces, r.UnselectedNamespace, "olm", "operators", "cert-manager", "kube-system")
	seen := sets.New[string]()

	for _, namespace := range namespaces {
		if namespace == "" || seen.Has(namespace) {
			continue
		}

		seen.Insert(namespace)

		for _, resource := range []schema.GroupVersionResource{
			{Version: "v1", Resource: "pods"},
			{Version: "v1", Resource: "events"},
			{Version: "v1", Resource: "services"},
			{Version: "v1", Resource: "endpoints"},
			{Version: "v1", Resource: "configmaps"},
			{Version: "v1", Resource: "secrets"},
			{Version: "v1", Resource: "serviceaccounts"},
			{Group: "apps", Version: "v1", Resource: "deployments"},
			{Group: "apps", Version: "v1", Resource: "replicasets"},
			{Group: "apps", Version: "v1", Resource: "statefulsets"},
			{Group: "apps", Version: "v1", Resource: "daemonsets"},
			{Group: "discovery.k8s.io", Version: "v1", Resource: "endpointslices"},
			{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "roles"},
			{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "rolebindings"},
			{Group: "cert-manager.io", Version: "v1", Resource: "certificates"},
			{Group: "cert-manager.io", Version: "v1", Resource: "certificaterequests"},
			{Group: "cert-manager.io", Version: "v1", Resource: "issuers"},
			{Group: "marin3r.3scale.net", Version: "v1alpha1", Resource: "envoyconfigs"},
			{Group: "marin3r.3scale.net", Version: "v1alpha1", Resource: "envoyconfigrevisions"},
			{Group: "operator.marin3r.3scale.net", Version: "v1alpha1", Resource: "discoveryservices"},
			{Group: "operator.marin3r.3scale.net", Version: "v1alpha1", Resource: "discoveryservicecertificates"},
			{Group: "operator.marin3r.3scale.net", Version: "v1alpha1", Resource: "envoydeployments"},
			{Group: "operators.coreos.com", Version: "v1alpha1", Resource: "clusterserviceversions"},
			{Group: "operators.coreos.com", Version: "v1alpha1", Resource: "subscriptions"},
			{Group: "operators.coreos.com", Version: "v1alpha1", Resource: "installplans"},
			{Group: "operators.coreos.com", Version: "v1alpha1", Resource: "catalogsources"},
			{Group: "operators.coreos.com", Version: "v1alpha2", Resource: "operatorgroups"},
		} {
			snapshot(resource, namespace)
		}

		list, err := pods.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			record("list diagnostic Pods in "+namespace, err)

			continue
		}

		for _, pod := range list.Items {
			containers := append([]corev1.Container{}, pod.Spec.InitContainers...)
			containers = append(containers, pod.Spec.Containers...)
			restarted := sets.New[string]()

			for _, status := range append(pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses...) {
				if status.RestartCount > 0 {
					restarted.Insert(status.Name)
				}
			}

			for _, container := range containers {
				for _, previous := range []bool{false, true} {
					if previous && !restarted.Has(container.Name) {
						continue
					}

					tail := int64(1000)
					logCtx, logCancel := context.WithTimeout(ctx, 10*time.Second)
					data, err := pods.CoreV1().Pods(namespace).GetLogs(pod.Name, &corev1.PodLogOptions{Container: container.Name, Previous: previous, TailLines: &tail, Timestamps: true}).DoRaw(logCtx)

					logCancel()

					name := pod.Name + "-" + container.Name
					if previous {
						name += "-previous"
					}

					path := filepath.Join(r.Artifacts, directory, namespace, name+".log")

					if err != nil {
						record("read Pod log "+name, err)
						data = append(data, []byte("\nLog collection error: "+err.Error()+"\n")...)
					}

					if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
						record("create Pod log directory", err)

						continue
					}

					record("write Pod log "+name, os.WriteFile(path, data, 0600))
				}
			}
		}
	}

	messages := make([]string, 0, len(failures))
	for _, failure := range failures {
		messages = append(messages, failure.Error())
	}

	if err := r.WriteJSON(filepath.Join(directory, "collection-errors.json"), messages); err != nil {
		failures = append(failures, err)
	}

	return errors.Join(failures...)
}
