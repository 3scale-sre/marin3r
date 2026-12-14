package e2e

import (
	"context"
	"fmt"
	"time"

	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	operatorv1alpha1 "github.com/3scale-sre/marin3r/api/operator.marin3r/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// FixtureCleanup tracks roots, not all resources in a workload namespace.
// A fixture can span one functional spec or the entire ordered upgrade scenario.
type FixtureCleanup struct {
	objects []client.Object
}

func (t *FixtureCleanup) Add(objects ...client.Object) {
	for _, object := range objects {
		if object != nil {
			t.objects = append(t.objects, object)
		}
	}
}

func (t *FixtureCleanup) Reset() {
	t.objects = nil
}

// CreateDiscoveryService records the created root before waiting, so a failed
// rollout still leaves enough identity for teardown. The caller bounds readiness.
func (t *FixtureCleanup) CreateDiscoveryService(ctx context.Context, c client.Client, key client.ObjectKey,
	spec operatorv1alpha1.DiscoveryServiceSpec,
) (*operatorv1alpha1.DiscoveryService, error) {
	ds := &operatorv1alpha1.DiscoveryService{
		ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace},
		Spec:       spec,
	}
	if err := c.Create(ctx, ds); err != nil {
		return nil, fmt.Errorf("create DiscoveryService %s: %w", key, err)
	}

	t.Add(ds)

	if err := WaitForDeployment(ctx, c, key.Namespace, ds.OwnedObjectName(), ""); err != nil {
		return ds, err
	}

	return ds, nil
}

// Cleanup waits for the old-UID ownership trees to disappear before names can be
// reused. DiscoveryService workers outlive revision finalizers. No unrelated OLM
// resources are selected, and ownerless legacy revisions require tracked node IDs.
// The caller supplies the teardown deadline, independently of spec cancellation.
func (t *FixtureCleanup) Cleanup(ctx context.Context, c client.Client, namespace string) error {
	defer t.Reset()

	if len(t.objects) == 0 {
		return nil
	}

	allOwned := NewResourceOwnership(t.objects...)
	if _, err := allOwned.Remaining(ctx, c, namespace); err != nil {
		return err
	}

	var workloadRoots, discoveryServices []client.Object

	for _, object := range t.objects {
		if _, ok := object.(*operatorv1alpha1.DiscoveryService); ok {
			discoveryServices = append(discoveryServices, object)

			continue
		}

		workloadRoots = append(workloadRoots, object)
	}

	workloadOwned := NewResourceOwnership(workloadRoots...)
	if _, err := workloadOwned.Remaining(ctx, c, namespace); err != nil {
		return err
	}

	if err := deleteFixtureRoots(ctx, c, workloadRoots); err != nil {
		return err
	}

	if err := t.deleteGeneratedRevisions(ctx, c, namespace); err != nil {
		return err
	}

	if err := waitForFixtureRoots(ctx, c, workloadRoots); err != nil {
		return err
	}

	if err := waitForFixtureOwnership(ctx, c, namespace, workloadOwned); err != nil {
		return err
	}

	// Remember descendants created while revisions were finalizing before
	// their intermediate owners start disappearing.
	if _, err := allOwned.Remaining(ctx, c, namespace); err != nil {
		return err
	}

	if err := deleteFixtureRoots(ctx, c, discoveryServices); err != nil {
		return err
	}

	if err := waitForFixtureRoots(ctx, c, discoveryServices); err != nil {
		return err
	}

	return waitForFixtureOwnership(ctx, c, namespace, allOwned)
}

func deleteFixtureRoots(ctx context.Context, c client.Client, objects []client.Object) error {
	for i := len(objects) - 1; i >= 0; i-- {
		object := objects[i]
		if object.GetUID() == "" {
			return fmt.Errorf("refuse cleanup of %T %s without a UID", object, client.ObjectKeyFromObject(object))
		}

		uid := object.GetUID()
		policy := metav1.DeletePropagationForeground

		err := c.Delete(ctx, object, &client.DeleteOptions{
			PropagationPolicy: &policy,
			Preconditions:     &metav1.Preconditions{UID: &uid},
		})
		if err == nil || apierrors.IsNotFound(err) {
			continue
		}
		// A replacement with the same name is not ours to remove.
		current := object.DeepCopyObject().(client.Object)
		if getErr := c.Get(ctx, client.ObjectKeyFromObject(object), current); getErr == nil && current.GetUID() != uid {
			continue
		}

		return fmt.Errorf("delete fixture root %T %s: %w", object, client.ObjectKeyFromObject(object), err)
	}

	return nil
}

func waitForFixtureRoots(ctx context.Context, c client.Client, objects []client.Object) error {
	for _, object := range objects {
		if err := pollFixtureCleanup(ctx, fmt.Sprintf("root %T %s", object, client.ObjectKeyFromObject(object)), func(ctx context.Context) error {
			current := object.DeepCopyObject().(client.Object)
			err := c.Get(ctx, client.ObjectKeyFromObject(object), current)
			if apierrors.IsNotFound(err) || (err == nil && current.GetUID() != object.GetUID()) {
				return nil
			}
			if err != nil {
				return err
			}

			return fmt.Errorf("old UID %s remains with finalizers %v", object.GetUID(), current.GetFinalizers())
		}); err != nil {
			return err
		}
	}

	return nil
}

func (t *FixtureCleanup) deleteGeneratedRevisions(ctx context.Context, c client.Client, namespace string) error {
	nodeIDs := sets.New[string]()

	for _, object := range t.objects {
		if config, ok := object.(*marin3rv1alpha1.EnvoyConfig); ok && config.Spec.NodeID != "" {
			nodeIDs.Insert(config.Spec.NodeID)
		}
	}

	if nodeIDs.Len() == 0 {
		return nil
	}

	return pollFixtureCleanup(ctx, "revisions for tracked EnvoyConfig node IDs", func(ctx context.Context) error {
		revisions := &marin3rv1alpha1.EnvoyConfigRevisionList{}
		if err := c.List(ctx, revisions, client.InNamespace(namespace)); err != nil {
			return err
		}

		var remaining []string

		for i := range revisions.Items {
			revision := &revisions.Items[i]
			if !nodeIDs.Has(revision.Spec.NodeID) {
				continue
			}

			if revision.DeletionTimestamp.IsZero() {
				uid := revision.UID
				if err := c.Delete(ctx, revision, &client.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}}); err != nil && !apierrors.IsNotFound(err) {
					return fmt.Errorf("delete tracked revision %s: %w", revision.Name, err)
				}
			}

			remaining = append(remaining, fmt.Sprintf("%s(finalizers=%v)", revision.Name, revision.Finalizers))
		}

		if len(remaining) != 0 {
			return fmt.Errorf("revisions remain: %v", remaining)
		}

		return nil
	})
}

func waitForFixtureOwnership(ctx context.Context, c client.Client, namespace string, ownership *ResourceOwnership) error {
	return pollFixtureCleanup(ctx, "descendants of old fixture root UIDs in "+namespace, func(ctx context.Context) error {
		remaining, err := ownership.Remaining(ctx, c, namespace)
		if err != nil {
			return err
		}

		if len(remaining) != 0 {
			return fmt.Errorf("owned resources remain: %v", remaining)
		}

		return nil
	})
}

func pollFixtureCleanup(ctx context.Context, description string, observe func(context.Context) error) error {
	var lastErr error

	err := wait.PollUntilContextCancel(ctx, 5*time.Second, true, func(ctx context.Context) (bool, error) {
		lastErr = observe(ctx)

		return lastErr == nil, nil
	})
	if err != nil {
		return fmt.Errorf("cleanup %s: %w (last observation: %v)", description, err, lastErr)
	}

	return nil
}
