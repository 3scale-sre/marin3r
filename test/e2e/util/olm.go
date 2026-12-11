package e2e

import (
	"context"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// OLM has no first-class Go types in this module's dependency graph, so the e2e
// lanes talk to it through unstructured objects.
const olmAPIGroup = "operators.coreos.com"

// OLMGVK returns the GVK for an OLM kind at the given version.
func OLMGVK(version, kind string) schema.GroupVersionKind {
	return schema.GroupVersionKind{Group: olmAPIGroup, Version: version, Kind: kind}
}

var (
	CatalogSourceGVK         = OLMGVK("v1alpha1", "CatalogSource")
	SubscriptionGVK          = OLMGVK("v1alpha1", "Subscription")
	ClusterServiceVersionGVK = OLMGVK("v1alpha1", "ClusterServiceVersion")
	InstallPlanGVK           = OLMGVK("v1alpha1", "InstallPlan")
	OperatorGroupGVK         = OLMGVK("v1alpha2", "OperatorGroup")
)

// CreateCatalogSource installs a grpc CatalogSource backed by an image.
func CreateCatalogSource(ctx context.Context, c client.Client, name, namespace, image string) error {
	return c.Create(ctx, &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": CatalogSourceGVK.GroupVersion().String(),
		"kind":       CatalogSourceGVK.Kind,
		"metadata": map[string]any{
			"name":      name,
			"namespace": namespace,
		},
		"spec": map[string]any{
			"sourceType":  "grpc",
			"image":       image,
			"displayName": "MARIN3R e2e",
			"publisher":   "marin3r-e2e",
		},
	}})
}

// CreateOperatorGroup creates an OperatorGroup with an explicit target list.
func CreateOperatorGroup(ctx context.Context, c client.Client, name, namespace string, targets []string) error {
	targetNamespaces := make([]any, 0, len(targets))
	for _, target := range targets {
		targetNamespaces = append(targetNamespaces, target)
	}

	return c.Create(ctx, &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": OperatorGroupGVK.GroupVersion().String(),
		"kind":       OperatorGroupGVK.Kind,
		"metadata": map[string]any{
			"name":      name,
			"namespace": namespace,
		},
		"spec": map[string]any{
			"targetNamespaces": targetNamespaces,
		},
	}})
}

// CreateSubscription subscribes to a package from a CatalogSource.
func CreateSubscription(ctx context.Context, c client.Client, name, namespace, pkg, channel, source, sourceNamespace, approval string) error {
	return c.Create(ctx, &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": SubscriptionGVK.GroupVersion().String(),
		"kind":       SubscriptionGVK.Kind,
		"metadata": map[string]any{
			"name":      name,
			"namespace": namespace,
		},
		"spec": map[string]any{
			"name":                pkg,
			"channel":             channel,
			"source":              source,
			"sourceNamespace":     sourceNamespace,
			"installPlanApproval": approval,
		},
	}})
}

// GetOLMObject fetches a single OLM object by kind and name.
func GetOLMObject(ctx context.Context, c client.Client, gvk schema.GroupVersionKind, name, namespace string) (*unstructured.Unstructured, error) {
	object := &unstructured.Unstructured{}
	object.SetGroupVersionKind(gvk)

	err := c.Get(ctx, client.ObjectKey{Name: name, Namespace: namespace}, object)

	return object, err
}

// ListOLMObjects lists OLM objects of one kind in a namespace.
func ListOLMObjects(ctx context.Context, c client.Client, gvk schema.GroupVersionKind, namespace string) ([]unstructured.Unstructured, error) {
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))

	err := c.List(ctx, list, client.InNamespace(namespace))

	return list.Items, err
}

// CSVPhase returns the CSV status phase, or an empty string when unset.
func CSVPhase(csv *unstructured.Unstructured) string {
	phase, _, _ := unstructured.NestedString(csv.Object, "status", "phase")

	return phase
}

// CSVDeploymentServiceAccounts maps each CSV-owned Deployment name to its
// service account, as shipped in the bundle.
func CSVDeploymentServiceAccounts(csv *unstructured.Unstructured) (map[string]string, error) {
	deployments, _, err := unstructured.NestedSlice(csv.Object, "spec", "install", "spec", "deployments")
	if err != nil {
		return nil, err
	}

	result := make(map[string]string, len(deployments))

	for _, item := range deployments {
		deployment, ok := item.(map[string]any)
		if !ok {
			continue
		}

		name, _, _ := unstructured.NestedString(deployment, "name")
		template, _, _ := unstructured.NestedMap(deployment, "spec", "template", "spec")
		serviceAccount, _, _ := unstructured.NestedString(template, "serviceAccountName")

		if name != "" && serviceAccount != "" {
			result[name] = serviceAccount
		}
	}

	return result, nil
}
