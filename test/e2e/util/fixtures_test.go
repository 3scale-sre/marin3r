package e2e

import (
	"context"
	"errors"
	"reflect"
	"testing"

	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	operatorv1alpha1 "github.com/3scale-sre/marin3r/api/operator.marin3r/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func fixtureScheme(t *testing.T) *runtime.Scheme {
	t.Helper()

	s := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{scheme.AddToScheme, marin3rv1alpha1.AddToScheme, operatorv1alpha1.AddToScheme} {
		if err := add(s); err != nil {
			t.Fatal(err)
		}
	}

	return s
}

func TestDiscoveryServiceFixtureRegistersBeforeReadinessFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	c := fake.NewClientBuilder().WithScheme(fixtureScheme(t)).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, object client.Object, options ...client.CreateOption) error {
			object.SetUID("created-discovery-service")
			if err := c.Create(ctx, object, options...); err != nil {
				return err
			}
			cancel()

			return nil
		},
	}).Build()

	var cleanup FixtureCleanup

	ds, err := cleanup.CreateDiscoveryService(ctx, c, client.ObjectKey{Name: "instance", Namespace: "test"},
		operatorv1alpha1.DiscoveryServiceSpec{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("readiness error = %v, want cancellation", err)
	}

	if ds == nil || ds.UID == "" || len(cleanup.objects) != 1 || cleanup.objects[0].GetUID() != ds.UID {
		t.Fatalf("created DiscoveryService was not registered before readiness: ds=%v roots=%v", ds, cleanup.objects)
	}
}

func TestFixtureCleanupDeletesWorkloadsBeforeDiscoveryServiceAndLeavesOLM(t *testing.T) {
	ctx := context.Background()
	ds := &operatorv1alpha1.DiscoveryService{ObjectMeta: metav1.ObjectMeta{Name: "instance", Namespace: "test", UID: "ds"}}
	ec := &marin3rv1alpha1.EnvoyConfig{ObjectMeta: metav1.ObjectMeta{Name: "config", Namespace: "test", UID: "config"}}
	olmSecret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "olm", Namespace: "test", UID: "olm"}}

	var deleted []string

	c := fake.NewClientBuilder().WithScheme(fixtureScheme(t)).WithObjects(ds, ec, olmSecret).
		WithInterceptorFuncs(interceptor.Funcs{
			Delete: func(ctx context.Context, c client.WithWatch, object client.Object, options ...client.DeleteOption) error {
				actual := &client.DeleteOptions{}
				actual.ApplyOptions(options)
				if actual.Preconditions == nil || actual.Preconditions.UID == nil || *actual.Preconditions.UID != object.GetUID() {
					t.Fatalf("delete %s omitted its UID precondition", object.GetName())
				}
				deleted = append(deleted, object.GetName())

				return c.Delete(ctx, object, options...)
			},
		}).Build()

	var cleanup FixtureCleanup

	cleanup.Add(ds, ec)

	if err := cleanup.Cleanup(ctx, c, "test"); err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(deleted, []string{"config", "instance"}) {
		t.Fatalf("deletion order = %v, want workloads then DiscoveryService", deleted)
	}

	if len(cleanup.objects) != 0 {
		t.Fatal("cleanup retained completed roots")
	}

	if err := c.Get(ctx, client.ObjectKeyFromObject(olmSecret), &corev1.Secret{}); err != nil {
		t.Fatalf("unrelated OLM secret was removed: %v", err)
	}
}

func TestFixtureCleanupDoesNotRemoveReplacementRoot(t *testing.T) {
	ctx := context.Background()
	old := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "same-name", Namespace: "test", UID: "old"}}
	replacement := old.DeepCopy()
	replacement.UID = "new"
	c := fake.NewClientBuilder().WithScheme(fixtureScheme(t)).WithObjects(replacement).
		WithInterceptorFuncs(interceptor.Funcs{
			Delete: func(_ context.Context, _ client.WithWatch, object client.Object, options ...client.DeleteOption) error {
				actual := &client.DeleteOptions{}
				actual.ApplyOptions(options)
				if actual.Preconditions == nil || actual.Preconditions.UID == nil || *actual.Preconditions.UID != old.UID {
					t.Fatal("cleanup did not protect the old UID")
				}

				return apierrors.NewConflict(corev1.Resource("secrets"), object.GetName(), errors.New("UID precondition failed"))
			},
		}).Build()

	var cleanup FixtureCleanup

	cleanup.Add(old)

	if err := cleanup.Cleanup(ctx, c, "test"); err != nil {
		t.Fatal(err)
	}

	if err := c.Get(ctx, client.ObjectKeyFromObject(replacement), &corev1.Secret{}); err != nil {
		t.Fatalf("replacement root was removed: %v", err)
	}
}

func TestLegacyRevisionCleanupOnlyDeletesTrackedNodeIDs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tracked := &marin3rv1alpha1.EnvoyConfigRevision{
		ObjectMeta: metav1.ObjectMeta{Name: "tracked", Namespace: "test", UID: "tracked"},
		Spec:       marin3rv1alpha1.EnvoyConfigRevisionSpec{NodeID: "our-node"},
	}
	unrelated := tracked.DeepCopy()
	unrelated.Name, unrelated.UID, unrelated.Spec.NodeID = "other", "other", "other-node"
	c := fake.NewClientBuilder().WithScheme(fixtureScheme(t)).WithObjects(tracked, unrelated).
		WithInterceptorFuncs(interceptor.Funcs{
			Delete: func(ctx context.Context, c client.WithWatch, object client.Object, options ...client.DeleteOption) error {
				if object.GetUID() != tracked.UID {
					t.Fatalf("attempted to delete unrelated revision %s", object.GetName())
				}
				actual := &client.DeleteOptions{}
				actual.ApplyOptions(options)
				if actual.Preconditions == nil || actual.Preconditions.UID == nil || *actual.Preconditions.UID != tracked.UID {
					t.Fatal("revision delete omitted its UID precondition")
				}
				err := c.Delete(ctx, object, options...)
				cancel()

				return err
			},
		}).Build()

	var cleanup FixtureCleanup

	cleanup.Add(&marin3rv1alpha1.EnvoyConfig{Spec: marin3rv1alpha1.EnvoyConfigSpec{NodeID: "our-node"}})

	if err := cleanup.deleteGeneratedRevisions(ctx, c, "test"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cleanup error = %v, want cancellation after tracked deletion", err)
	}

	if err := c.Get(context.Background(), client.ObjectKeyFromObject(unrelated), &marin3rv1alpha1.EnvoyConfigRevision{}); err != nil {
		t.Fatalf("unrelated revision was removed: %v", err)
	}
}

func TestFixtureCleanupKeepsDiscoveryServiceAliveWhileWorkloadFinalizersRemain(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ds := &operatorv1alpha1.DiscoveryService{ObjectMeta: metav1.ObjectMeta{Name: "instance", Namespace: "test", UID: "ds"}}
	config := &marin3rv1alpha1.EnvoyConfig{ObjectMeta: metav1.ObjectMeta{
		Name: "config", Namespace: "test", UID: "config", Finalizers: []string{"test.example/hold"},
	}}
	c := fake.NewClientBuilder().WithScheme(fixtureScheme(t)).WithObjects(ds, config).
		WithInterceptorFuncs(interceptor.Funcs{
			Delete: func(ctx context.Context, c client.WithWatch, object client.Object, options ...client.DeleteOption) error {
				if _, ok := object.(*operatorv1alpha1.DiscoveryService); ok {
					t.Fatal("DiscoveryService was deleted before workload finalizers completed")
				}
				err := c.Delete(ctx, object, options...)
				cancel()

				return err
			},
		}).Build()

	var cleanup FixtureCleanup

	cleanup.Add(ds, config)

	if err := cleanup.Cleanup(ctx, c, "test"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cleanup error = %v, want cancellation while finalizers remain", err)
	}

	if err := c.Get(context.Background(), client.ObjectKeyFromObject(ds), &operatorv1alpha1.DiscoveryService{}); err != nil {
		t.Fatalf("DiscoveryService was not kept alive: %v", err)
	}
}
