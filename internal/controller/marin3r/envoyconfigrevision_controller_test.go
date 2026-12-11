package controllers

import (
	"context"
	"testing"

	"github.com/3scale-sre/basereconciler/reconciler"
	"github.com/3scale-sre/marin3r/api/envoy"
	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	"github.com/3scale-sre/marin3r/internal/pkg/discoveryservice/xdss/stats"
	xdss_v3 "github.com/3scale-sre/marin3r/internal/pkg/discoveryservice/xdss/v3"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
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

			selected, err := r.isSelectedRevision(context.Background(), ecr)
			if err != nil || selected != tt.want {
				t.Fatalf("selected=%v err=%v want=%v", selected, err, tt.want)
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

func TestCleanupUsesInstalledSnapshotIdentity(t *testing.T) {
	cache := xdss_v3.NewCache()
	if err := cache.SetSnapshot(context.Background(), "node", cache.NewSnapshot()); err != nil {
		t.Fatal(err)
	}

	r := &EnvoyConfigRevisionReconciler{XdsCache: cache, DiscoveryStats: stats.New(), publishedRevisions: map[string]types.UID{"node": "current"}}
	ecr := &marin3rv1alpha1.EnvoyConfigRevision{
		ObjectMeta: metav1.ObjectMeta{UID: "old"},
		Spec:       marin3rv1alpha1.EnvoyConfigRevisionSpec{NodeID: "node"},
		Status:     marin3rv1alpha1.EnvoyConfigRevisionStatus{Conditions: []metav1.Condition{{Type: marin3rv1alpha1.RevisionPublishedCondition, Status: metav1.ConditionTrue}}},
	}
	r.cleanupRevision(ecr, logr.Discard())

	if _, err := cache.GetSnapshot("node"); err != nil {
		t.Fatal("stale revision cleared current snapshot")
	}

	ecr.UID = "current"
	ecr.Status.Conditions = nil
	r.cleanupRevision(ecr, logr.Discard())

	if _, err := cache.GetSnapshot("node"); err == nil {
		t.Fatal("installed snapshot was not cleared")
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
