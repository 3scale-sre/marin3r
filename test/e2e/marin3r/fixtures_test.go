package e2e

import (
	"context"
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	operatorv1alpha1 "github.com/3scale-sre/marin3r/api/operator.marin3r/v1alpha1"
	testutil "github.com/3scale-sre/marin3r/test/e2e/util"
)

// Each Ginkgo process reuses its own namespace allocated and created by the Go
// suite setup, for either Kustomize or selected-namespace OLM installation.
const cleanupTimeout = 180 * time.Second

func validateRunContract() {
	ExpectWithOffset(1, run).NotTo(BeNil())

	suiteConfig, _ := GinkgoConfiguration()
	ExpectWithOffset(1, run.WorkloadNamespaces).To(HaveLen(suiteConfig.ParallelTotal),
		"Run must allocate one namespace per Ginkgo process")
}

// workloadNamespace returns the namespace exclusively assigned to this Ginkgo
// process. Specs in the same process run serially and reuse it.
func workloadNamespace() string {
	ExpectWithOffset(1, run).NotTo(BeNil())
	namespaces := run.WorkloadNamespaces

	index := GinkgoParallelProcess() - 1
	ExpectWithOffset(1, index).To(BeNumerically("<", len(namespaces)),
		"no workload namespace assigned to Ginkgo process %d", GinkgoParallelProcess())

	namespace := namespaces[index]
	ExpectWithOffset(1, namespace).NotTo(BeEmpty())

	return namespace
}

// cleanupTracker records every root object a spec creates so teardown deletes
// only test-owned resources. Controller-generated children, copied CSVs and
// OLM-managed RBAC are removed by their owners or left in place.
type cleanupTracker struct {
	objects []client.Object
}

func (t *cleanupTracker) add(objects ...client.Object) {
	for _, object := range objects {
		if object == nil {
			continue
		}

		t.objects = append(t.objects, object)
	}
}

func (t *cleanupTracker) reset() {
	t.objects = nil
}

// Cleanup synchronizes roots and their complete old-UID ownership trees before
// fixed names are reused. The DiscoveryService stays alive through all revision
// finalizers, and no OLM-owned or unrelated namespace resources are deleted.
func (t *cleanupTracker) cleanup(ctx context.Context, namespace string) {
	defer t.reset()

	if len(t.objects) == 0 {
		return
	}

	allOwned := testutil.NewResourceOwnership(t.objects...)
	_, err := allOwned.Remaining(ctx, k8sClient, namespace)
	Expect(err).NotTo(HaveOccurred())

	// The DiscoveryService worker runs the EnvoyConfig/EnvoyConfigRevision
	// controllers, including their finalizers. It must outlive the removal of
	// the revisions it owns, so it is always the last root to go.
	workloadRoots := make([]client.Object, 0, len(t.objects))
	discoveryServices := make([]client.Object, 0, 1)

	for _, object := range t.objects {
		if _, ok := object.(*operatorv1alpha1.DiscoveryService); ok {
			discoveryServices = append(discoveryServices, object)

			continue
		}

		workloadRoots = append(workloadRoots, object)
	}

	workloadOwned := testutil.NewResourceOwnership(workloadRoots...)
	_, err = workloadOwned.Remaining(ctx, k8sClient, namespace)
	Expect(err).NotTo(HaveOccurred())

	t.deleteRoots(ctx, workloadRoots)

	// Revisions from older controllers may not have owner references. Delete
	// only the tracked node IDs, while their worker can still run finalizers.
	t.deleteGeneratedRevisions(ctx, namespace)
	t.waitForRoots(ctx, workloadRoots)
	waitForOwnedResources(ctx, namespace, workloadOwned)

	// Capture children created while revisions were being finalized before
	// the worker's ownership tree starts disappearing.
	_, err = allOwned.Remaining(ctx, k8sClient, namespace)
	Expect(err).NotTo(HaveOccurred())
	t.deleteRoots(ctx, discoveryServices)
	t.waitForRoots(ctx, discoveryServices)
	waitForOwnedResources(ctx, namespace, allOwned)
}

func (t *cleanupTracker) deleteRoots(ctx context.Context, objects []client.Object) {
	for i := len(objects) - 1; i >= 0; i-- {
		uid := objects[i].GetUID()
		policy := metav1.DeletePropagationForeground

		err := k8sClient.Delete(ctx, objects[i], &client.DeleteOptions{
			PropagationPolicy: &policy,
			Preconditions:     &metav1.Preconditions{UID: &uid},
		})
		if err != nil && !apierrors.IsNotFound(err) {
			AddReportEntry("cleanup-error", err.Error())
			GinkgoWriter.Printf("cleanup: deleting %T %s/%s: %v\n",
				objects[i], objects[i].GetNamespace(), objects[i].GetName(), err)
		}
	}
}

func (t *cleanupTracker) waitForRoots(ctx context.Context, objects []client.Object) {
	for i := len(objects) - 1; i >= 0; i-- {
		object := objects[i]
		Eventually(func() bool {
			current := object.DeepCopyObject().(client.Object)
			err := k8sClient.Get(ctx, types.NamespacedName{
				Name:      object.GetName(),
				Namespace: object.GetNamespace(),
			}, current)

			return apierrors.IsNotFound(err) || (err == nil && current.GetUID() != object.GetUID())
		}, cleanupTimeout, poll).Should(BeTrue(), "root object %T %s/%s was not removed",
			object, object.GetNamespace(), object.GetName())
	}
}

func (t *cleanupTracker) deleteGeneratedRevisions(ctx context.Context, namespace string) {
	nodeIDs := make(map[string]struct{})

	for _, object := range t.objects {
		config, ok := object.(*marin3rv1alpha1.EnvoyConfig)
		if !ok || config.Spec.NodeID == "" {
			continue
		}

		nodeIDs[config.Spec.NodeID] = struct{}{}
	}

	if len(nodeIDs) == 0 {
		return
	}

	GinkgoWriter.Printf("cleanup: reconciling revisions for node IDs %v\n", nodeIDs)

	Eventually(func() []string {
		revisions := &marin3rv1alpha1.EnvoyConfigRevisionList{}
		if err := k8sClient.List(ctx, revisions, client.InNamespace(namespace)); err != nil {
			AddReportEntry("cleanup-error", err.Error())

			return []string{err.Error()}
		}

		remaining := make([]string, 0, len(revisions.Items))

		for i := range revisions.Items {
			revision := &revisions.Items[i]
			if _, tracked := nodeIDs[revision.Spec.NodeID]; !tracked {
				continue
			}

			if revision.DeletionTimestamp.IsZero() {
				if err := k8sClient.Delete(ctx, revision); err != nil && !apierrors.IsNotFound(err) {
					AddReportEntry("cleanup-error", err.Error())
					GinkgoWriter.Printf("cleanup: deleting revision %s/%s: %v\n",
						revision.Namespace, revision.Name, err)
				}
			}

			remaining = append(remaining, fmt.Sprintf("%s(finalizers=%v,deleting=%t)",
				revision.Name, revision.Finalizers, !revision.DeletionTimestamp.IsZero()))
		}

		return remaining
	}, cleanupTimeout, poll).Should(BeEmpty(),
		"revisions for the tracked EnvoyConfigs were not removed from namespace %s", namespace)
}

func waitForOwnedResources(ctx context.Context, namespace string, ownership *testutil.ResourceOwnership) {
	Eventually(func() ([]string, error) {
		return ownership.Remaining(ctx, k8sClient, namespace)
	}, cleanupTimeout, poll).Should(BeEmpty(),
		"namespace %s still holds descendants of old test root UIDs", namespace)
}
