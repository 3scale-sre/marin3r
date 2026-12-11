package controllers

import (
	"context"
	"testing"
	"time"

	"github.com/3scale-sre/basereconciler/reconciler"
	"github.com/3scale-sre/marin3r/api/envoy"
	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	"github.com/3scale-sre/marin3r/internal/pkg/discoveryservice/xdss/stats"
	xdss_v3 "github.com/3scale-sre/marin3r/internal/pkg/discoveryservice/xdss/v3"
	cluster_v3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	cache_v3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resource_v3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	stream_v3 "github.com/envoyproxy/go-control-plane/pkg/server/stream/v3"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/util/workqueue"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func TestEnvoyConfigRevisionReconciler_taintSelf(t *testing.T) {
	err := marin3rv1alpha1.AddToScheme(scheme.Scheme)
	if err != nil {
		t.Error(err)

		return
	}

	t.Run("Taints the ecr object", func(t *testing.T) {
		ecr := &marin3rv1alpha1.EnvoyConfigRevision{
			ObjectMeta: metav1.ObjectMeta{Name: "ecr", Namespace: "default"},
			Spec: marin3rv1alpha1.EnvoyConfigRevisionSpec{
				NodeID:    "node1",
				Version:   "bbbb",
				Resources: []marin3rv1alpha1.Resource{},
			},
		}
		r := &EnvoyConfigRevisionReconciler{
			Reconciler: &reconciler.Reconciler{
				Client: fake.NewClientBuilder().WithObjects(ecr).WithStatusSubresource(&marin3rv1alpha1.EnvoyConfigRevision{}).Build(),
				Scheme: scheme.Scheme,
				Log:    ctrl.Log.WithName("test"),
			},
			XdsCache: xdss_v3.NewCache(),
		}

		if err := r.taintSelf(context.TODO(), ecr, "test", "test", r.Log); err != nil {
			t.Errorf("EnvoyConfigRevisionReconciler.taintSelf() error = %v", err)
		}

		if err := r.Get(context.TODO(), types.NamespacedName{Name: "ecr", Namespace: "default"}, ecr); err != nil {
			t.Error(err)
		}

		if !meta.IsStatusConditionTrue(ecr.Status.Conditions, marin3rv1alpha1.RevisionTaintedCondition) {
			t.Errorf("EnvoyConfigRevisionReconciler.taintSelf() ecr is not tainted")
		}
	})
}

func TestSelectedRevisionIdentity(t *testing.T) {
	if err := marin3rv1alpha1.AddToScheme(scheme.Scheme); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		mutate func(*marin3rv1alpha1.EnvoyConfig, *marin3rv1alpha1.EnvoyConfigRevision)
		want   bool
	}{
		{name: "exact selected identity", want: true},
		{name: "forged publication condition", mutate: func(ec *marin3rv1alpha1.EnvoyConfig, ecr *marin3rv1alpha1.EnvoyConfigRevision) {
			ec.Status.SelectedRevision = nil
			ecr.Status.Conditions = []metav1.Condition{{Type: marin3rv1alpha1.RevisionPublishedCondition, Status: metav1.ConditionTrue}}
		}},
		{name: "same name replaced UID", mutate: func(ec *marin3rv1alpha1.EnvoyConfig, ecr *marin3rv1alpha1.EnvoyConfigRevision) {
			ecr.UID = "replacement"
		}},
		{name: "replaced owner UID", mutate: func(ec *marin3rv1alpha1.EnvoyConfig, ecr *marin3rv1alpha1.EnvoyConfigRevision) {
			ec.UID = "replacement"
		}},
		{name: "wrong owner kind", mutate: func(ec *marin3rv1alpha1.EnvoyConfig, ecr *marin3rv1alpha1.EnvoyConfigRevision) {
			ecr.OwnerReferences[0].Kind = "Secret"
		}},
		{name: "wrong node", mutate: func(ec *marin3rv1alpha1.EnvoyConfig, ecr *marin3rv1alpha1.EnvoyConfigRevision) {
			ecr.Spec.NodeID = "other"
		}},
		{name: "missing UID", mutate: func(ec *marin3rv1alpha1.EnvoyConfig, ecr *marin3rv1alpha1.EnvoyConfigRevision) {
			ec.Status.SelectedRevision.Ref.UID = ""
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ec := &marin3rv1alpha1.EnvoyConfig{
				ObjectMeta: metav1.ObjectMeta{Name: "ec", Namespace: "test", UID: "ec-uid"},
				Spec:       marin3rv1alpha1.EnvoyConfigSpec{NodeID: "node"},
				Status: marin3rv1alpha1.EnvoyConfigStatus{SelectedRevision: &marin3rv1alpha1.ConfigRevisionRef{
					Version: "version", Ref: corev1.ObjectReference{Name: "ecr", Namespace: "test", UID: "ecr-uid"},
				}},
			}
			ecr := &marin3rv1alpha1.EnvoyConfigRevision{
				ObjectMeta: metav1.ObjectMeta{Name: "ecr", Namespace: "test", UID: "ecr-uid", OwnerReferences: []metav1.OwnerReference{{
					APIVersion: marin3rv1alpha1.GroupVersion.String(), Kind: "EnvoyConfig", Name: "ec", UID: "ec-uid", Controller: ptr.To(true),
				}}},
				Spec: marin3rv1alpha1.EnvoyConfigRevisionSpec{NodeID: "node", Version: "version"},
			}

			if tt.mutate != nil {
				tt.mutate(ec, ecr)
			}

			r := &EnvoyConfigRevisionReconciler{Reconciler: &reconciler.Reconciler{Client: fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(ec).Build()}}

			owner, err := r.owningEnvoyConfig(context.Background(), ecr)
			if err != nil {
				t.Fatal(err)
			}

			if selected := isSelectedRevision(ecr, owner); selected != tt.want {
				t.Fatalf("selected=%v want=%v", selected, tt.want)
			}
		})
	}
}

func TestSelectionUpdateRoutesBothRevisions(t *testing.T) {
	r := &EnvoyConfigRevisionReconciler{}
	old := &marin3rv1alpha1.EnvoyConfig{ObjectMeta: metav1.ObjectMeta{Namespace: "test"}, Status: marin3rv1alpha1.EnvoyConfigStatus{
		SelectedRevision: &marin3rv1alpha1.ConfigRevisionRef{Ref: corev1.ObjectReference{Name: "old"}},
	}}
	next := old.DeepCopy()
	next.Status.SelectedRevision = &marin3rv1alpha1.ConfigRevisionRef{Ref: corev1.ObjectReference{Name: "new"}}

	queue := workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[reconcile.Request]())
	defer queue.ShutDown()
	r.EnvoyConfigEventHandler().Update(context.Background(), event.UpdateEvent{ObjectOld: old, ObjectNew: next}, queue)

	if queue.Len() != 2 {
		t.Fatalf("queued %d revisions, want old and new", queue.Len())
	}
}

func TestCleanupUsesSnapshotOwnerIdentity(t *testing.T) {
	cache := xdss_v3.NewCache()
	if err := cache.SetSnapshot(context.Background(), "node", cache.NewSnapshot()); err != nil {
		t.Fatal(err)
	}

	r := &EnvoyConfigRevisionReconciler{XdsCache: cache, DiscoveryStats: stats.New(), snapshotOwners: map[string]types.UID{"node": "current"}}
	ecr := &marin3rv1alpha1.EnvoyConfigRevision{
		ObjectMeta: metav1.ObjectMeta{UID: "old"},
		Spec:       marin3rv1alpha1.EnvoyConfigRevisionSpec{NodeID: "node"},
		Status:     marin3rv1alpha1.EnvoyConfigRevisionStatus{Conditions: []metav1.Condition{{Type: marin3rv1alpha1.RevisionPublishedCondition, Status: metav1.ConditionTrue}}},
	}

	if err := r.cleanupRevision(context.Background(), ecr, nil, logr.Discard()); err != nil {
		t.Fatal(err)
	}

	if _, err := cache.GetSnapshot("node"); err != nil {
		t.Fatal("stale revision cleared current snapshot")
	}

	ecr.UID = "current"
	ecr.Status.Conditions = nil

	if err := r.cleanupRevision(context.Background(), ecr, nil, logr.Discard()); err != nil {
		t.Fatal(err)
	}

	if _, err := cache.GetSnapshot("node"); err == nil {
		t.Fatal("installed snapshot was not cleared")
	}
}

type revisionPublicationFixture struct {
	reconciler *EnvoyConfigRevisionReconciler
	cache      cache_v3.SnapshotCache
	owner      *marin3rv1alpha1.EnvoyConfig
	previous   *marin3rv1alpha1.EnvoyConfigRevision
	next       *marin3rv1alpha1.EnvoyConfigRevision
}

func newRevisionPublicationFixture(t *testing.T) *revisionPublicationFixture {
	t.Helper()

	s := runtime.NewScheme()
	if err := marin3rv1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}

	previous := &marin3rv1alpha1.EnvoyConfigRevision{
		ObjectMeta: metav1.ObjectMeta{
			Name: "previous", Namespace: "test", UID: "previous-uid",
			Finalizers: []string{marin3rv1alpha1.EnvoyConfigRevisionFinalizer},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: marin3rv1alpha1.GroupVersion.String(), Kind: "EnvoyConfig",
				Name: "ec", UID: "ec-uid", Controller: ptr.To(true),
			}},
		},
		Spec: marin3rv1alpha1.EnvoyConfigRevisionSpec{
			NodeID: "node", Version: "previous-version",
			Resources: []marin3rv1alpha1.Resource{{
				Type:  envoy.Cluster,
				Value: &runtime.RawExtension{Raw: []byte(`{"name":"upstream","connectTimeout":"1s","type":"STATIC"}`)},
			}},
		},
	}
	next := previous.DeepCopy()
	next.Name, next.UID, next.Spec.Version = "next", "next-uid", "next-version"
	next.Spec.Resources[0].Value.Raw = []byte(`{"name":"upstream","connectTimeout":"2s","type":"STATIC"}`)
	owner := &marin3rv1alpha1.EnvoyConfig{
		ObjectMeta: metav1.ObjectMeta{Name: "ec", Namespace: "test", UID: "ec-uid", Finalizers: []string{"test-owner"}},
		Spec:       marin3rv1alpha1.EnvoyConfigSpec{NodeID: "node"},
	}
	cache := cache_v3.NewSnapshotCache(true, cache_v3.IDHash{}, nil)
	f := &revisionPublicationFixture{
		cache: cache, owner: owner, previous: previous, next: next,
		reconciler: &EnvoyConfigRevisionReconciler{
			Reconciler: &reconciler.Reconciler{
				Client: fake.NewClientBuilder().WithScheme(s).WithObjects(owner, previous, next).
					WithStatusSubresource(&marin3rv1alpha1.EnvoyConfig{}, &marin3rv1alpha1.EnvoyConfigRevision{}).Build(),
				Scheme: s, Log: logr.Discard(),
			},
			XdsCache: xdss_v3.NewCacheFromSnapshotCache(cache), APIVersion: envoy.APIv3, DiscoveryStats: stats.New(),
		},
	}
	f.selectRevision(t, previous)
	f.reconcileRevision(t, previous)
	f.reconciler.DiscoveryStats.ReportRequest("node", resource_v3.ClusterType, "envoy")

	return f
}

func (f *revisionPublicationFixture) selectRevision(t *testing.T, revision *marin3rv1alpha1.EnvoyConfigRevision) {
	t.Helper()

	ctx := context.Background()
	if err := f.reconciler.Get(ctx, types.NamespacedName{Namespace: f.owner.Namespace, Name: f.owner.Name}, f.owner); err != nil {
		t.Fatal(err)
	}

	f.owner.Status.SelectedRevision = nil
	if revision != nil {
		f.owner.Status.SelectedRevision = &marin3rv1alpha1.ConfigRevisionRef{
			Version: revision.Spec.Version,
			Ref:     corev1.ObjectReference{Name: revision.Name, Namespace: revision.Namespace, UID: revision.UID},
		}
	}

	if err := f.reconciler.Status().Update(ctx, f.owner); err != nil {
		t.Fatal(err)
	}
}

func (f *revisionPublicationFixture) reconcileRevision(t *testing.T, revision *marin3rv1alpha1.EnvoyConfigRevision) {
	t.Helper()

	if _, err := f.reconciler.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Namespace: revision.Namespace, Name: revision.Name},
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRevisionPublicationHandoffPreservesWatch(t *testing.T) {
	tests := []struct {
		name        string
		finalizeOld bool
	}{
		{name: "old revision unselected before publication"},
		{name: "old revision finalized before publication", finalizeOld: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRevisionPublicationFixture(t)

			initial, err := f.cache.GetSnapshot("node")
			if err != nil {
				t.Fatal(err)
			}

			initialVersion := initial.GetVersion(resource_v3.ClusterType)
			responses := make(chan cache_v3.Response, 1)
			subscription := stream_v3.NewSotwSubscription(nil, true)
			subscription.ReturnedResources()["upstream"] = initialVersion

			cancel, err := f.cache.CreateWatch(&cache_v3.Request{
				Node: &core_v3.Node{Id: "node"}, TypeUrl: resource_v3.ClusterType, VersionInfo: initialVersion,
			}, &subscription, responses)
			if err != nil {
				t.Fatal(err)
			}

			if cancel != nil {
				defer cancel()
			}
			select {
			case <-responses:
				t.Fatal("watch responded before the initial snapshot changed")
			default:
			}

			f.selectRevision(t, f.next)

			if tt.finalizeOld {
				if err := f.reconciler.Delete(context.Background(), f.previous); err != nil {
					t.Fatal(err)
				}
			}

			f.reconcileRevision(t, f.previous)

			if tt.finalizeOld {
				deleted := &marin3rv1alpha1.EnvoyConfigRevision{}
				if err := f.reconciler.Get(context.Background(), types.NamespacedName{
					Namespace: f.previous.Namespace, Name: f.previous.Name,
				}, deleted); !apierrors.IsNotFound(err) {
					t.Fatalf("previous revision was not finalized: %v", err)
				}
			}

			retained, err := f.cache.GetSnapshot("node")
			if err != nil || retained.GetVersion(resource_v3.ClusterType) != initialVersion {
				t.Fatalf("handoff did not retain the initial snapshot: %v", err)
			}

			if len(f.reconciler.DiscoveryStats.FilterKeys("node")) == 0 {
				t.Fatal("handoff deleted discovery statistics")
			}

			if f.reconciler.snapshotOwners["node"] != f.next.UID {
				t.Fatal("selected successor did not inherit cleanup responsibility")
			}

			f.reconcileRevision(t, f.next)
			select {
			case response := <-responses:
				delivered, err := response.GetDiscoveryResponse()
				if err != nil {
					t.Fatal(err)
				}

				if delivered.GetVersionInfo() == initialVersion || len(delivered.GetResources()) != 1 {
					t.Fatalf("original watch received stale or missing resources: %v", delivered)
				}

				cluster := &cluster_v3.Cluster{}
				if err := delivered.GetResources()[0].UnmarshalTo(cluster); err != nil {
					t.Fatal(err)
				}

				if cluster.GetName() != "upstream" || cluster.GetConnectTimeout().AsDuration() != 2*time.Second {
					t.Fatalf("original watch did not receive successor contents: %v", cluster)
				}
			default:
				t.Fatal("new snapshot was not delivered through the original xDS watch")
			}
		})
	}
}

func TestRevisionFinalizationTransfersCleanupResponsibility(t *testing.T) {
	tests := []struct {
		name   string
		revoke func(*testing.T, *revisionPublicationFixture)
	}{
		{name: "all revisions deselected", revoke: func(t *testing.T, f *revisionPublicationFixture) {
			f.selectRevision(t, nil)
		}},
		{name: "owner deleting", revoke: func(t *testing.T, f *revisionPublicationFixture) {
			if err := f.reconciler.Delete(context.Background(), f.owner); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "owner node changed", revoke: func(t *testing.T, f *revisionPublicationFixture) {
			f.owner.Spec.NodeID = "other-node"
			if err := f.reconciler.Update(context.Background(), f.owner); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "owner API changed", revoke: func(t *testing.T, f *revisionPublicationFixture) {
			f.owner.Spec.EnvoyAPI = ptr.To(envoy.APIVersion("other-api"))
			if err := f.reconciler.Update(context.Background(), f.owner); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRevisionPublicationFixture(t)
			f.selectRevision(t, f.next)

			if err := f.reconciler.Delete(context.Background(), f.previous); err != nil {
				t.Fatal(err)
			}

			f.reconcileRevision(t, f.previous)

			if _, err := f.cache.GetSnapshot("node"); err != nil {
				t.Fatal("old finalization removed snapshot before successor publication")
			}
			// Old or forged deletion events must not clear a successor's cache,
			// even while its inherited snapshot still contains the old payload.
			f.reconcileRevision(t, f.previous)
			forged := f.previous.DeepCopy()
			forged.Name, forged.UID, forged.ResourceVersion = "forged", "forged-uid", ""
			forged.DeletionTimestamp = nil
			forged.Status.Published = ptr.To(true)
			forged.Status.Conditions = []metav1.Condition{{
				Type: marin3rv1alpha1.RevisionPublishedCondition, Status: metav1.ConditionTrue,
			}}

			if err := f.reconciler.Create(context.Background(), forged); err != nil {
				t.Fatal(err)
			}

			if err := f.reconciler.Delete(context.Background(), forged); err != nil {
				t.Fatal(err)
			}

			f.reconcileRevision(t, forged)

			if _, err := f.cache.GetSnapshot("node"); err != nil {
				t.Fatal("stale or forged deletion cleared another UID's snapshot")
			}

			tt.revoke(t, f)
			// The successor has never published; it must still clear inherited
			// state when the authoritative owner revokes the selection.
			f.reconcileRevision(t, f.next)

			if _, err := f.cache.GetSnapshot("node"); err == nil {
				t.Fatal("revocation retained the previous revision's snapshot")
			}

			if len(f.reconciler.DiscoveryStats.FilterKeys("node")) != 0 {
				t.Fatal("revocation retained discovery statistics")
			}

			if _, exists := f.reconciler.snapshotOwners["node"]; exists {
				t.Fatal("revocation retained cleanup ownership")
			}
		})
	}
}

func TestRevisionHandoffRejectsStaleSuccessor(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*testing.T, *revisionPublicationFixture)
	}{
		{name: "successor already finalized", mutate: func(t *testing.T, f *revisionPublicationFixture) {
			if err := f.reconciler.Delete(context.Background(), f.next); err != nil {
				t.Fatal(err)
			}
			f.reconcileRevision(t, f.next)
		}},
		{name: "successor deleting", mutate: func(t *testing.T, f *revisionPublicationFixture) {
			if err := f.reconciler.Delete(context.Background(), f.next); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "successor UID replaced", mutate: func(t *testing.T, f *revisionPublicationFixture) {
			if err := f.reconciler.Delete(context.Background(), f.next); err != nil {
				t.Fatal(err)
			}
			f.reconcileRevision(t, f.next)
			replacement := f.next.DeepCopy()
			replacement.UID, replacement.ResourceVersion, replacement.DeletionTimestamp = "replacement-uid", "", nil
			if err := f.reconciler.Create(context.Background(), replacement); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "successor owner replaced", mutate: func(t *testing.T, f *revisionPublicationFixture) {
			if err := f.reconciler.Get(context.Background(), types.NamespacedName{
				Namespace: f.next.Namespace, Name: f.next.Name,
			}, f.next); err != nil {
				t.Fatal(err)
			}
			f.next.OwnerReferences[0].UID = "other-owner-uid"
			if err := f.reconciler.Update(context.Background(), f.next); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRevisionPublicationFixture(t)
			f.selectRevision(t, f.next)
			tt.mutate(t, f)

			if err := f.reconciler.Delete(context.Background(), f.previous); err != nil {
				t.Fatal(err)
			}

			f.reconcileRevision(t, f.previous)

			if _, err := f.cache.GetSnapshot("node"); err == nil {
				t.Fatal("stale successor retained an orphaned snapshot")
			}

			if _, exists := f.reconciler.snapshotOwners["node"]; exists {
				t.Fatal("stale successor inherited cleanup responsibility")
			}

			if len(f.reconciler.DiscoveryStats.FilterKeys("node")) != 0 {
				t.Fatal("stale successor retained discovery statistics")
			}
		})
	}
}

func TestRevisionPublicationRestartUsesOwnerSelection(t *testing.T) {
	f := newRevisionPublicationFixture(t)
	f.selectRevision(t, f.next)
	f.reconciler.snapshotOwners = nil
	// The previously published revision still reports publication in status.
	// Without local cleanup ownership it cannot remove another snapshot.
	f.reconcileRevision(t, f.previous)

	if _, err := f.cache.GetSnapshot("node"); err != nil {
		t.Fatal("revision status authorized cleanup without process ownership")
	}

	f.cache.ClearSnapshot("node")
	f.reconcileRevision(t, f.previous)

	if _, err := f.cache.GetSnapshot("node"); err == nil {
		t.Fatal("unselected revision reconstructed a snapshot from its status")
	}

	f.reconcileRevision(t, f.next)

	if f.reconciler.snapshotOwners["node"] != f.next.UID {
		t.Fatal("selected revision did not establish cleanup ownership after restart")
	}

	snapshot, err := f.cache.GetSnapshot("node")
	if err != nil {
		t.Fatal(err)
	}

	cluster := snapshot.GetResources(resource_v3.ClusterType)["upstream"].(*cluster_v3.Cluster)
	if cluster.GetConnectTimeout().AsDuration() != 2*time.Second {
		t.Fatal("restart reconstructed the unselected revision")
	}
}

func Test_filterByAPIVersion(t *testing.T) {
	type args struct {
		obj     runtime.Object
		version envoy.APIVersion
	}

	tests := []struct {
		name string
		args args
		want bool
	}{
		{
			name: "V3 EnvoyConfigRevision with V3 controller returns true",
			args: args{
				obj: &marin3rv1alpha1.EnvoyConfigRevision{
					ObjectMeta: metav1.ObjectMeta{Name: "xx", Namespace: "xx"},
					Spec: marin3rv1alpha1.EnvoyConfigRevisionSpec{
						EnvoyAPI: ptr.To(envoy.APIv3),
					},
				},
				version: envoy.APIv3,
			},
			want: true,
		},
		{
			name: "XX EnvoyConfigRevision with V3 controller returns false",
			args: args{
				obj: &marin3rv1alpha1.EnvoyConfigRevision{
					ObjectMeta: metav1.ObjectMeta{Name: "xx", Namespace: "xx"},
					Spec: marin3rv1alpha1.EnvoyConfigRevisionSpec{
						EnvoyAPI: ptr.To(envoy.APIVersion("XX")),
					},
				},
				version: envoy.APIv3,
			},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := filterByAPIVersion(tt.args.obj, tt.args.version); got != tt.want {
				t.Errorf("filterByAPIVersion() = %v, want %v", got, tt.want)
			}
		})
	}
}
