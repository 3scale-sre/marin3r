package e2e

import (
	"context"
	"fmt"
	"sort"
	"time"

	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	operatorv1alpha1 "github.com/3scale-sre/marin3r/api/operator.marin3r/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	policyv1 "k8s.io/api/policy/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// ExactCSVSucceeded observes one named CSV; callers retain their installation
// or scenario timeout and any Subscription/InstallPlan identity assertions.
func ExactCSVSucceeded(ctx context.Context, c client.Client, namespace, name string) (*unstructured.Unstructured, error) {
	csv, err := GetOLMObject(ctx, c, ClusterServiceVersionGVK, name, namespace)
	if err != nil {
		return nil, err
	}

	if phase := CSVPhase(csv); phase != "Succeeded" {
		return nil, fmt.Errorf("CSV %s phase is %q", name, phase)
	}

	return csv, nil
}

// WaitForDeployment requires a completed rollout and ready Pods belonging to
// the Deployment, not just a changed desired image or an old ready replica.
// A nonempty image identifies the container that must be running that image.
// The caller supplies the rollout deadline.
func WaitForDeployment(ctx context.Context, c client.Client, namespace, name, image string) error {
	var lastErr error

	err := wait.PollUntilContextCancel(ctx, time.Second, true, func(ctx context.Context) (bool, error) {
		lastErr = DeploymentReady(ctx, c, namespace, name, image)

		return lastErr == nil, nil
	})
	if err != nil {
		return fmt.Errorf("waiting for deployment %s/%s: %w (last observation: %v)", namespace, name, err, lastErr)
	}

	return nil
}

// DeploymentReady reports one observation of the rollout, including the actual
// ready containers. It is separate from polling to exercise false-green cases.
func DeploymentReady(ctx context.Context, c client.Client, namespace, name, image string) error {
	deployment := &appsv1.Deployment{}
	if err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, deployment); err != nil {
		return fmt.Errorf("getting deployment: %w", err)
	}

	desired := int32(1)
	if deployment.Spec.Replicas != nil {
		desired = *deployment.Spec.Replicas
	}

	if desired < 1 || !deployment.DeletionTimestamp.IsZero() ||
		deployment.Status.ObservedGeneration < deployment.Generation ||
		deployment.Status.Replicas != desired || deployment.Status.UpdatedReplicas != desired ||
		deployment.Status.ReadyReplicas != desired || deployment.Status.AvailableReplicas != desired ||
		deployment.Status.UnavailableReplicas != 0 {
		return fmt.Errorf("rollout incomplete: generation=%d observed=%d desired=%d status=%+v", deployment.Generation,
			deployment.Status.ObservedGeneration, desired, deployment.Status)
	}

	var imageContainer string

	if image != "" {
		for _, container := range deployment.Spec.Template.Spec.Containers {
			if container.Image == image {
				imageContainer = container.Name

				break
			}
		}

		if imageContainer == "" {
			return fmt.Errorf("deployment template does not contain image %s", image)
		}
	}

	selector, err := metav1.LabelSelectorAsSelector(deployment.Spec.Selector)
	if err != nil {
		return fmt.Errorf("reading deployment selector: %w", err)
	}

	replicaSets := &appsv1.ReplicaSetList{}
	if err := c.List(ctx, replicaSets, client.InNamespace(namespace), client.MatchingLabelsSelector{Selector: selector}); err != nil {
		return fmt.Errorf("listing replica sets: %w", err)
	}

	owners := sets.New[types.UID]()

	for i := range replicaSets.Items {
		replicaSet := &replicaSets.Items[i]
		if metav1.IsControlledBy(replicaSet, deployment) {
			owners.Insert(replicaSet.UID)
		}
	}

	pods := &corev1.PodList{}
	if err := c.List(ctx, pods, client.InNamespace(namespace), client.MatchingLabelsSelector{Selector: selector}); err != nil {
		return fmt.Errorf("listing deployment pods: %w", err)
	}

	var ready int32

	for i := range pods.Items {
		pod := &pods.Items[i]

		owner := metav1.GetControllerOf(pod)
		if owner == nil || !owners.Has(owner.UID) {
			continue
		}

		if !pod.DeletionTimestamp.IsZero() {
			return fmt.Errorf("pod %s is still terminating", pod.Name)
		}

		if err := runningPod(pod); err != nil {
			return err
		}

		if image != "" && !containerRunningImage(pod, imageContainer, image) {
			return fmt.Errorf("pod %s is not running ready container %s with image %s", pod.Name, imageContainer, image)
		}

		ready++
	}

	if ready != desired {
		return fmt.Errorf("found %d ready deployment pods, want %d", ready, desired)
	}

	return nil
}

func runningPod(pod *corev1.Pod) error {
	if !pod.DeletionTimestamp.IsZero() || pod.Status.Phase != corev1.PodRunning || !podReady(pod) {
		return fmt.Errorf("pod %s is not running and ready", pod.Name)
	}

	for _, container := range pod.Spec.Containers {
		running := false

		for _, status := range pod.Status.ContainerStatuses {
			if status.Name == container.Name {
				running = status.Ready && status.State.Running != nil && status.ImageID != ""

				break
			}
		}

		if !running {
			return fmt.Errorf("pod %s container %s is not running and ready", pod.Name, container.Name)
		}
	}

	return nil
}

func podReady(pod *corev1.Pod) bool {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady {
			return condition.Status == corev1.ConditionTrue
		}
	}

	return false
}

func containerRunningImage(pod *corev1.Pod, name, image string) bool {
	for _, container := range pod.Spec.Containers {
		if container.Name != name || container.Image != image {
			continue
		}

		for _, status := range pod.Status.ContainerStatuses {
			if status.Name == name {
				return status.Ready && status.State.Running != nil && status.Image == image && status.ImageID != ""
			}
		}
	}

	return false
}

// ResourceOwnership remembers every observed descendant UID. Keeping that
// history matters when a certificate/ReplicaSet disappears before its Secret/
// Pod: a later observation must still recognize that grandchild as test-owned.
// Only descendants of the supplied roots are tracked, never unrelated OLM data.
// Call Remaining before deleting roots, then until it returns an empty list.
type ResourceOwnership struct {
	uids sets.Set[types.UID]
}

func NewResourceOwnership(roots ...client.Object) *ResourceOwnership {
	ownership := &ResourceOwnership{uids: sets.New[types.UID]()}

	for _, root := range roots {
		if root != nil && root.GetUID() != "" {
			ownership.uids.Insert(root.GetUID())
		}
	}

	return ownership
}

func (o *ResourceOwnership) Remaining(ctx context.Context, c client.Client, namespace string) ([]string, error) {
	lists := []client.ObjectList{
		&operatorv1alpha1.DiscoveryServiceList{}, &operatorv1alpha1.EnvoyDeploymentList{},
		&marin3rv1alpha1.EnvoyConfigList{}, &marin3rv1alpha1.EnvoyConfigRevisionList{},
		&operatorv1alpha1.DiscoveryServiceCertificateList{}, &appsv1.DeploymentList{},
		&appsv1.ReplicaSetList{}, &corev1.PodList{}, &corev1.ServiceList{},
		&corev1.EndpointsList{}, &discoveryv1.EndpointSliceList{}, &corev1.SecretList{},
		&corev1.ConfigMapList{}, &corev1.ServiceAccountList{}, &rbacv1.RoleList{},
		&rbacv1.RoleBindingList{}, &autoscalingv2.HorizontalPodAutoscalerList{},
		&policyv1.PodDisruptionBudgetList{},
	}

	var objects []client.Object

	for _, list := range lists {
		if err := c.List(ctx, list, client.InNamespace(namespace)); err != nil {
			return nil, fmt.Errorf("listing %T in %s for owned-resource cleanup: %w", list, namespace, err)
		}

		if err := meta.EachListItem(list, func(object runtime.Object) error {
			objects = append(objects, object.(client.Object))

			return nil
		}); err != nil {
			return nil, fmt.Errorf("extracting %T for owned-resource cleanup: %w", list, err)
		}
	}

	// Resolve all levels even when a child was listed ahead of its owner.
	for changed := true; changed; {
		changed = false

		for _, object := range objects {
			if o.uids.Has(object.GetUID()) {
				continue
			}

			for _, owner := range object.GetOwnerReferences() {
				if o.uids.Has(owner.UID) {
					o.uids.Insert(object.GetUID())

					changed = true

					break
				}
			}
		}
	}

	var remaining []string

	for _, object := range objects {
		if o.uids.Has(object.GetUID()) {
			remaining = append(remaining, fmt.Sprintf("%T/%s(uid=%s,finalizers=%v)", object,
				object.GetName(), object.GetUID(), object.GetFinalizers()))
		}
	}

	sort.Strings(remaining)

	return remaining, nil
}
