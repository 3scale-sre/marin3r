package reconcilers

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	envoy "github.com/3scale-sre/marin3r/api/envoy"
	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	"github.com/3scale-sre/marin3r/api/pkg/util"
	"github.com/3scale-sre/marin3r/internal/pkg/reconcilers/marin3r/envoyconfig/filters"
	k8sutil "github.com/3scale-sre/marin3r/internal/pkg/util/k8s"
	"github.com/go-logr/logr"
	"github.com/go-test/deep"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

var s *runtime.Scheme = scheme.Scheme

func init() {
	s.AddKnownTypes(marin3rv1alpha1.GroupVersion,
		&marin3rv1alpha1.EnvoyConfigRevision{},
		&marin3rv1alpha1.EnvoyConfigRevisionList{},
		&marin3rv1alpha1.EnvoyConfig{},
	)
}

func testRevisionReconcilerBuilder(s *runtime.Scheme, instance *marin3rv1alpha1.EnvoyConfig) RevisionReconciler {
	return RevisionReconciler{
		logger: ctrl.Log.WithName("test"),
		client: fake.NewClientBuilder().WithScheme(s).
			WithStatusSubresource(&marin3rv1alpha1.EnvoyConfig{}).
			WithStatusSubresource(&marin3rv1alpha1.EnvoyConfigRevision{}).
			Build(),
		scheme: s,
		ec:     instance,
	}
}

func TestNewRevisionReconciler(t *testing.T) {
	type args struct {
		ctx    context.Context
		logger logr.Logger
		client client.Client
		s      *runtime.Scheme
		ec     *marin3rv1alpha1.EnvoyConfig
	}

	tests := []struct {
		name string
		args args
		want RevisionReconciler
	}{
		{
			name: "Returns a RevisionReconciler",
			args: args{context.TODO(), logr.Logger{}, fake.NewFakeClient(), s, nil},
			want: RevisionReconciler{logr.Logger{}, fake.NewFakeClient(), s, nil, nil, nil, nil, nil},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NewRevisionReconciler(tt.args.ctx, tt.args.logger, tt.args.client, tt.args.s, tt.args.ec); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("NewRevisionReconciler() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRevisionReconciler_Instance(t *testing.T) {
	tests := []struct {
		name string
		r    RevisionReconciler
		want *marin3rv1alpha1.EnvoyConfig
	}{
		{
			"Returns the EnvoyConfig instance to reconcile",
			testRevisionReconcilerBuilder(s, &marin3rv1alpha1.EnvoyConfig{}),
			&marin3rv1alpha1.EnvoyConfig{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.r.Instance(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("RevisionReconciler.Instance() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRevisionReconciler_Namespace(t *testing.T) {
	tests := []struct {
		name string
		r    RevisionReconciler
		want string
	}{
		{
			"Returns the namespace of the EnvoyConfig instance to reconcile",
			testRevisionReconcilerBuilder(s, &marin3rv1alpha1.EnvoyConfig{ObjectMeta: metav1.ObjectMeta{Namespace: "test"}}),
			"test",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.r.Namespace(); got != tt.want {
				t.Errorf("RevisionReconciler.Namespace() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRevisionReconciler_NodeID(t *testing.T) {
	tests := []struct {
		name string
		r    RevisionReconciler
		want string
	}{
		{
			"Returns the nodeID of the EnvoyConfig instance to reconcile",
			testRevisionReconcilerBuilder(s, &marin3rv1alpha1.EnvoyConfig{Spec: marin3rv1alpha1.EnvoyConfigSpec{NodeID: "test"}}),
			"test",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.r.NodeID(); got != tt.want {
				t.Errorf("RevisionReconciler.NodeID() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRevisionReconciler_Version(t *testing.T) {
	tests := []struct {
		name string
		r    RevisionReconciler
		want string
	}{
		{
			"Returns the calculated version of the EnvoyConfig instance to reconcile",
			testRevisionReconcilerBuilder(s,
				&marin3rv1alpha1.EnvoyConfig{
					Spec: marin3rv1alpha1.EnvoyConfigSpec{
						Resources: []marin3rv1alpha1.Resource{},
					},
				}),
			(&marin3rv1alpha1.EnvoyConfig{
				Spec: marin3rv1alpha1.EnvoyConfigSpec{
					Resources: []marin3rv1alpha1.Resource{},
				},
			}).GetEnvoyResourcesVersion(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.r.DesiredVersion(); got != tt.want {
				t.Errorf("RevisionReconciler.Version() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRevisionReconciler_EnvoyAPI(t *testing.T) {
	tests := []struct {
		name string
		r    RevisionReconciler
		want envoy.APIVersion
	}{
		{
			"Returns the envoy API version of the EnvoyConfig instance to reconcile",
			testRevisionReconcilerBuilder(s, &marin3rv1alpha1.EnvoyConfig{Spec: marin3rv1alpha1.EnvoyConfigSpec{EnvoyAPI: ptr.To(envoy.APIv3)}}),
			envoy.APIv3,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.r.EnvoyAPI(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("RevisionReconciler.EnvoyAPI() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRevisionReconciler_DesiredVersion(t *testing.T) {
	type fields struct {
		ctx              context.Context
		logger           logr.Logger
		client           client.Client
		scheme           *runtime.Scheme
		ec               *marin3rv1alpha1.EnvoyConfig
		desiredVersion   *string
		publishedVersion *string
		cacheState       *string
		revisionList     *marin3rv1alpha1.EnvoyConfigRevisionList
	}

	tests := []struct {
		name   string
		fields fields
		want   string
	}{
		{
			"Returns the DesiredVersion",
			fields{context.TODO(), logr.Logger{}, nil, nil, nil, ptr.To("xxxx"), nil, nil, nil},
			"xxxx",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &RevisionReconciler{
				logger:           tt.fields.logger,
				client:           tt.fields.client,
				scheme:           tt.fields.scheme,
				ec:               tt.fields.ec,
				desiredVersion:   tt.fields.desiredVersion,
				publishedVersion: tt.fields.publishedVersion,
				cacheState:       tt.fields.cacheState,
				revisionList:     tt.fields.revisionList,
			}
			if got := r.DesiredVersion(); got != tt.want {
				t.Errorf("RevisionReconciler.DesiredVersion() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRevisionReconciler_GetRevisionList(t *testing.T) {
	type fields struct {
		ctx              context.Context
		logger           logr.Logger
		client           client.Client
		scheme           *runtime.Scheme
		ec               *marin3rv1alpha1.EnvoyConfig
		desiredVersion   *string
		publishedVersion *string
		cacheState       *string
		revisionList     *marin3rv1alpha1.EnvoyConfigRevisionList
	}

	tests := []struct {
		name   string
		fields fields
		want   *marin3rv1alpha1.EnvoyConfigRevisionList
	}{
		{
			"Returns the revision list",
			fields{context.TODO(), logr.Logger{}, nil, nil, nil, nil, nil, nil, &marin3rv1alpha1.EnvoyConfigRevisionList{}},
			&marin3rv1alpha1.EnvoyConfigRevisionList{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &RevisionReconciler{
				logger:           tt.fields.logger,
				client:           tt.fields.client,
				scheme:           tt.fields.scheme,
				ec:               tt.fields.ec,
				desiredVersion:   tt.fields.desiredVersion,
				publishedVersion: tt.fields.publishedVersion,
				cacheState:       tt.fields.cacheState,
				revisionList:     tt.fields.revisionList,
			}
			if got := r.GetRevisionList(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("RevisionReconciler.GetRevisionList() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRevisionReconciler_PublishedVersion(t *testing.T) {
	type fields struct {
		ctx              context.Context
		logger           logr.Logger
		client           client.Client
		scheme           *runtime.Scheme
		ec               *marin3rv1alpha1.EnvoyConfig
		desiredVersion   *string
		publishedVersion *string
		cacheState       *string
		revisionList     *marin3rv1alpha1.EnvoyConfigRevisionList
	}

	tests := []struct {
		name   string
		fields fields
		want   string
	}{
		{
			"Returns the PublishedVersion",
			fields{context.TODO(), logr.Logger{}, nil, nil, nil, nil, ptr.To("xxxx"), nil, nil},
			"xxxx",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &RevisionReconciler{
				logger:           tt.fields.logger,
				client:           tt.fields.client,
				scheme:           tt.fields.scheme,
				ec:               tt.fields.ec,
				desiredVersion:   tt.fields.desiredVersion,
				publishedVersion: tt.fields.publishedVersion,
				cacheState:       tt.fields.cacheState,
				revisionList:     tt.fields.revisionList,
			}
			if got := r.PublishedVersion(); got != tt.want {
				t.Errorf("RevisionReconciler.PublishedVersion() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRevisionReconciler_GetCacheState(t *testing.T) {
	type fields struct {
		ctx              context.Context
		logger           logr.Logger
		client           client.Client
		scheme           *runtime.Scheme
		ec               *marin3rv1alpha1.EnvoyConfig
		desiredVersion   *string
		publishedVersion *string
		cacheState       *string
		revisionList     *marin3rv1alpha1.EnvoyConfigRevisionList
	}

	tests := []struct {
		name   string
		fields fields
		want   string
	}{
		{
			"Returns the CacheState",
			fields{context.TODO(), logr.Logger{}, nil, nil, nil, nil, nil, ptr.To(marin3rv1alpha1.InSyncState), nil},
			marin3rv1alpha1.InSyncState,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &RevisionReconciler{
				logger:           tt.fields.logger,
				client:           tt.fields.client,
				scheme:           tt.fields.scheme,
				ec:               tt.fields.ec,
				desiredVersion:   tt.fields.desiredVersion,
				publishedVersion: tt.fields.publishedVersion,
				cacheState:       tt.fields.cacheState,
				revisionList:     tt.fields.revisionList,
			}
			if got := r.GetCacheState(); got != tt.want {
				t.Errorf("RevisionReconciler.GetCacheState() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRevisionReconciler_Reconcile(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*marin3rv1alpha1.EnvoyConfigRevision)
		wantErr bool
	}{
		{name: "matching desired contents"},
		{name: "legacy unset API read without mutation", mutate: func(ecr *marin3rv1alpha1.EnvoyConfigRevision) { ecr.Spec.EnvoyAPI = nil }},
		{name: "forged desired version with different contents", mutate: func(ecr *marin3rv1alpha1.EnvoyConfigRevision) {
			ecr.Spec.Resources = []marin3rv1alpha1.Resource{{Type: envoy.Endpoint, Value: k8sutil.StringtoRawExtension(`{"cluster_name":"forged"}`)}}
		}, wantErr: true},
		{name: "forged owner", mutate: func(ecr *marin3rv1alpha1.EnvoyConfigRevision) { ecr.OwnerReferences[0].UID = "other" }, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ec := &marin3rv1alpha1.EnvoyConfig{
				ObjectMeta: metav1.ObjectMeta{Name: "ec", Namespace: "test", UID: "ec-uid"},
				Spec:       marin3rv1alpha1.EnvoyConfigSpec{NodeID: "node"},
			}

			r := testRevisionReconcilerBuilder(s, ec)
			if result, err := r.Reconcile(context.Background()); err != nil || result.RequeueAfter != time.Millisecond {
				t.Fatalf("creating desired revision: result=%v err=%v", result, err)
			}

			desired := r.newRevisionForCurrentResources()
			current := &marin3rv1alpha1.EnvoyConfigRevision{}

			if err := r.client.Get(context.Background(), client.ObjectKeyFromObject(desired), current); err != nil {
				t.Fatal(err)
			}

			current.UID = "desired-uid"
			if tt.mutate != nil {
				tt.mutate(current)
			}

			if err := r.client.Update(context.Background(), current); err != nil {
				t.Fatal(err)
			}

			before := current.DeepCopy()

			_, err := r.Reconcile(context.Background())
			if (err != nil) != tt.wantErr {
				t.Fatalf("Reconcile error=%v wantErr=%v", err, tt.wantErr)
			}

			if tt.wantErr {
				return
			}

			if len(r.GetRevisionList().Items) != 1 {
				t.Fatalf("unexpected trusted revisions: %v", r.GetRevisionList().Items)
			}

			IsStatusReconciled(ec, r.GetCacheState(), r.PublishedVersion(), r.GetRevisionList())

			if ec.Status.SelectedRevision == nil || ec.Status.SelectedRevision.Ref.UID != current.UID || ec.Status.SelectedRevision.Ref.Name != current.Name {
				t.Fatalf("wrong selection: %#v", ec.Status.SelectedRevision)
			}

			if err := r.client.Get(context.Background(), client.ObjectKeyFromObject(current), current); err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(before.Spec, current.Spec) || !reflect.DeepEqual(before.Status, current.Status) {
				t.Fatal("EnvoyConfig reconciler changed revision spec or status")
			}
		})
	}
}

func TestRevisionReconciler_getVersionToPublish(t *testing.T) {
	tests := []struct {
		name           string
		revisionList   *marin3rv1alpha1.EnvoyConfigRevisionList
		wantVersion    string
		wantCacheState string
	}{
		{
			name: "Returns expected version and InSync state",
			revisionList: &marin3rv1alpha1.EnvoyConfigRevisionList{
				Items: []marin3rv1alpha1.EnvoyConfigRevision{
					{Spec: marin3rv1alpha1.EnvoyConfigRevisionSpec{Version: "aaaa"}},
					{Spec: marin3rv1alpha1.EnvoyConfigRevisionSpec{Version: "xxxx"}},
				},
			},
			wantVersion:    "xxxx",
			wantCacheState: marin3rv1alpha1.InSyncState,
		},
		{
			name: "Returns expected version and Rollback state",
			revisionList: &marin3rv1alpha1.EnvoyConfigRevisionList{
				Items: []marin3rv1alpha1.EnvoyConfigRevision{
					{Spec: marin3rv1alpha1.EnvoyConfigRevisionSpec{Version: "aaaa"}},
					{Spec: marin3rv1alpha1.EnvoyConfigRevisionSpec{Version: "xxxx"},
						Status: marin3rv1alpha1.EnvoyConfigRevisionStatus{
							Conditions: []metav1.Condition{{
								Type:   marin3rv1alpha1.RevisionTaintedCondition,
								Status: metav1.ConditionTrue,
							}}}},
				},
			},
			wantVersion:    "aaaa",
			wantCacheState: marin3rv1alpha1.RollbackState,
		},
		{
			name: "Returns no version and RollbackFailed state",
			revisionList: &marin3rv1alpha1.EnvoyConfigRevisionList{
				Items: []marin3rv1alpha1.EnvoyConfigRevision{
					{Spec: marin3rv1alpha1.EnvoyConfigRevisionSpec{Version: "aaaa"},
						Status: marin3rv1alpha1.EnvoyConfigRevisionStatus{
							Conditions: []metav1.Condition{{
								Type:   marin3rv1alpha1.RevisionTaintedCondition,
								Status: metav1.ConditionTrue,
							}}}},
					{Spec: marin3rv1alpha1.EnvoyConfigRevisionSpec{Version: "xxxx"},
						Status: marin3rv1alpha1.EnvoyConfigRevisionStatus{
							Conditions: []metav1.Condition{{
								Type:   marin3rv1alpha1.RevisionTaintedCondition,
								Status: metav1.ConditionTrue,
							}}}},
				},
			},
			wantVersion:    "",
			wantCacheState: marin3rv1alpha1.RollbackFailedState,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := testRevisionReconcilerBuilder(s, &marin3rv1alpha1.EnvoyConfig{})
			r.revisionList = tt.revisionList

			gotVersion, gotCacheState := r.getVersionToPublish()
			if gotVersion != tt.wantVersion {
				t.Errorf("RevisionReconciler.getVersionToPublish() got = %v, want %v", gotVersion, tt.wantVersion)
			}

			if gotCacheState != tt.wantCacheState {
				t.Errorf("RevisionReconciler.getVersionToPublish() got1 = %v, want %v", gotCacheState, tt.wantCacheState)
			}
		})
	}
}

func TestRevisionReconciler_TrustsOnlyTrackedHistory(t *testing.T) {
	ec := &marin3rv1alpha1.EnvoyConfig{
		ObjectMeta: metav1.ObjectMeta{Name: "ec", Namespace: "test", UID: "ec-uid"},
		Spec:       marin3rv1alpha1.EnvoyConfigSpec{NodeID: "node"},
	}

	r := testRevisionReconcilerBuilder(s, ec)
	if _, err := r.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}

	current := r.newRevisionForCurrentResources()
	if err := r.client.Get(context.Background(), client.ObjectKeyFromObject(current), current); err != nil {
		t.Fatal(err)
	}

	current.UID = "desired-uid"
	if err := r.client.Update(context.Background(), current); err != nil {
		t.Fatal(err)
	}

	current.Status.Conditions = []metav1.Condition{{Type: marin3rv1alpha1.RevisionTaintedCondition, Status: metav1.ConditionTrue}}
	if err := r.client.Status().Update(context.Background(), current); err != nil {
		t.Fatal(err)
	}

	resources := []marin3rv1alpha1.Resource{{
		Type:  envoy.Cluster,
		Value: &runtime.RawExtension{Raw: []byte(`{"name":"history"}`)},
	}}
	trustedVersion := util.Hash(resources)

	tracked := []marin3rv1alpha1.EnvoyConfigRevision{}

	// "trusted" is tracked and its version is the hash of its contents;
	// "tampered" is tracked but its contents do not match its version;
	// "forged" matches its contents but is not tracked.
	for _, name := range []string{"trusted", "tampered", "forged"} {
		history := current.DeepCopy()
		history.Name, history.UID, history.ResourceVersion = name, types.UID(name), ""
		history.Spec.Version = trustedVersion
		history.Spec.Resources = resources
		history.Status = marin3rv1alpha1.EnvoyConfigRevisionStatus{}

		switch name {
		case "tampered":
			history.Spec.Version = "tampered-version"
			history.Spec.Resources = []marin3rv1alpha1.Resource{{
				Type:  envoy.Cluster,
				Value: &runtime.RawExtension{Raw: []byte(`{"name":"changed-after-the-fact"}`)},
			}}
		case "forged":
			history.Spec.Version = trustedVersion + "-forged"
			history.Spec.Resources = resources
		}

		if err := r.client.Create(context.Background(), history); err != nil {
			t.Fatal(err)
		}

		if name != "forged" {
			tracked = append(tracked, *history)
		}
	}

	ec.Status.ConfigRevisions = generateRevisionList(&marin3rv1alpha1.EnvoyConfigRevisionList{Items: tracked})
	// A fresh reconciler reconstructs history from the EnvoyConfig status.
	r = NewRevisionReconciler(context.Background(), r.logger, r.client, s, ec)
	if _, err := r.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}

	if r.PublishedVersion() != trustedVersion || len(r.GetRevisionList().Items) != 2 {
		t.Fatalf("unexpected rollback: version=%s revisions=%v", r.PublishedVersion(), r.GetRevisionList().Items)
	}
}

func TestRevisionReconciler_newRevisionForCurrentResources(t *testing.T) {
	tests := []struct {
		name string
		r    RevisionReconciler
		want *marin3rv1alpha1.EnvoyConfigRevision
	}{
		{
			name: "Generates a new EnvoyConfigRevision v3 for current EnvoyConfig resources",
			r: testRevisionReconcilerBuilder(s,
				&marin3rv1alpha1.EnvoyConfig{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "ec",
						Namespace: "test",
					},
					Spec: marin3rv1alpha1.EnvoyConfigSpec{
						NodeID: "node",
						Resources: []marin3rv1alpha1.Resource{
							{

								Type:  "endpoint",
								Value: k8sutil.StringtoRawExtension("{\"cluster_name\": \"correct_endpoint\"}"),
							},
						},
					},
				},
			),
			want: &marin3rv1alpha1.EnvoyConfigRevision{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "node-v3-85cdf4df4",
					Namespace: "test",
					Labels: map[string]string{
						filters.EnvoyAPITag: envoy.APIv3.String(),
						filters.NodeIDTag:   "node",
						filters.VersionTag:  "85cdf4df4",
					},
				},
				Spec: marin3rv1alpha1.EnvoyConfigRevisionSpec{
					NodeID:   "node",
					EnvoyAPI: ptr.To(envoy.APIv3),
					Version:  "85cdf4df4",
					Resources: []marin3rv1alpha1.Resource{
						{
							Type:  "endpoint",
							Value: k8sutil.StringtoRawExtension("{\"cluster_name\": \"correct_endpoint\"}"),
						},
					},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if diff := deep.Equal(tt.r.newRevisionForCurrentResources(), tt.want); len(diff) > 0 {
				t.Errorf("RevisionReconciler.newRevisionForCurrentResources() = diff %v", diff)
			}
		})
	}
}

func TestRevisionReconciler_isRevisionRetentionReconciled(t *testing.T) {
	type fields struct {
		ctx              context.Context
		logger           logr.Logger
		client           client.Client
		scheme           *runtime.Scheme
		ec               *marin3rv1alpha1.EnvoyConfig
		desiredVersion   *string
		publishedVersion *string
		cacheState       *string
		revisionList     *marin3rv1alpha1.EnvoyConfigRevisionList
	}

	type args struct {
		retention int
	}

	tests := []struct {
		name        string
		fields      fields
		args        args
		wantTrimmed []marin3rv1alpha1.EnvoyConfigRevision
		wantList    *marin3rv1alpha1.EnvoyConfigRevisionList
	}{
		{
			name: "Resulting list has 'retention' elements and returns trimmed elements",
			fields: fields{nil, logr.Logger{}, nil, nil, nil, nil, nil, nil,
				&marin3rv1alpha1.EnvoyConfigRevisionList{
					Items: []marin3rv1alpha1.EnvoyConfigRevision{
						{ObjectMeta: metav1.ObjectMeta{Name: "ecr1"}},
						{ObjectMeta: metav1.ObjectMeta{Name: "ecr2"}},
						{ObjectMeta: metav1.ObjectMeta{Name: "ecr3"}},
					},
				},
			},
			args: args{retention: 1},
			wantTrimmed: []marin3rv1alpha1.EnvoyConfigRevision{
				{ObjectMeta: metav1.ObjectMeta{Name: "ecr1"}},
				{ObjectMeta: metav1.ObjectMeta{Name: "ecr2"}},
			},
			wantList: &marin3rv1alpha1.EnvoyConfigRevisionList{
				Items: []marin3rv1alpha1.EnvoyConfigRevision{
					{ObjectMeta: metav1.ObjectMeta{Name: "ecr3"}},
				},
			},
		},
		{
			name: "List is not modified if elements within 'retention' parameter",
			fields: fields{nil, logr.Logger{}, nil, nil, nil, nil, nil, nil,
				&marin3rv1alpha1.EnvoyConfigRevisionList{
					Items: []marin3rv1alpha1.EnvoyConfigRevision{
						{ObjectMeta: metav1.ObjectMeta{Name: "ecr1"}},
					},
				},
			},
			args:        args{retention: 1},
			wantTrimmed: []marin3rv1alpha1.EnvoyConfigRevision{},
			wantList: &marin3rv1alpha1.EnvoyConfigRevisionList{
				Items: []marin3rv1alpha1.EnvoyConfigRevision{
					{ObjectMeta: metav1.ObjectMeta{Name: "ecr1"}},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &RevisionReconciler{
				logger:           tt.fields.logger,
				client:           tt.fields.client,
				scheme:           tt.fields.scheme,
				ec:               tt.fields.ec,
				desiredVersion:   tt.fields.desiredVersion,
				publishedVersion: tt.fields.publishedVersion,
				cacheState:       tt.fields.cacheState,
				revisionList:     tt.fields.revisionList,
			}
			if got := r.isRevisionRetentionReconciled(tt.args.retention); !reflect.DeepEqual(got, tt.wantTrimmed) {
				t.Errorf("RevisionReconciler.isRevisionRetentionReconciled() = %v, want %v", got, tt.wantTrimmed)
			}

			if !reflect.DeepEqual(r.GetRevisionList(), tt.wantList) {
				t.Errorf("RevisionReconciler.isRevisionRetentionReconciled() = %v, want %v", tt.fields.revisionList, tt.wantList)
			}
		})
	}
}

func TestRetentionPreservesSelectedRollback(t *testing.T) {
	r := RevisionReconciler{
		publishedVersion: ptr.To("good"),
		revisionList: &marin3rv1alpha1.EnvoyConfigRevisionList{Items: []marin3rv1alpha1.EnvoyConfigRevision{
			{Spec: marin3rv1alpha1.EnvoyConfigRevisionSpec{Version: "good"}},
			{Spec: marin3rv1alpha1.EnvoyConfigRevisionSpec{Version: "bad"}},
			{Spec: marin3rv1alpha1.EnvoyConfigRevisionSpec{Version: "desired"}},
		}},
	}
	deleted := r.isRevisionRetentionReconciled(2)

	if len(deleted) != 1 || deleted[0].Spec.Version != "bad" || r.revisionList.Items[0].Spec.Version != "good" {
		t.Fatalf("retention removed selected rollback: deleted=%v retained=%v", deleted, r.revisionList.Items)
	}
}

func TestRevisionReconciler_ReportsRevisionConflict(t *testing.T) {
	ec := &marin3rv1alpha1.EnvoyConfig{
		ObjectMeta: metav1.ObjectMeta{Name: "ec", Namespace: "test", UID: "ec-uid"},
		Spec:       marin3rv1alpha1.EnvoyConfigSpec{NodeID: "node"},
	}

	r := testRevisionReconcilerBuilder(s, ec)
	if _, err := r.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}

	existing := r.newRevisionForCurrentResources()
	if err := r.client.Get(context.Background(), client.ObjectKeyFromObject(existing), existing); err != nil {
		t.Fatal(err)
	}

	// Contents differ from what the EnvoyConfig desires under this name.
	existing.Spec.Resources = []marin3rv1alpha1.Resource{{
		Type:  envoy.Cluster,
		Value: &runtime.RawExtension{Raw: []byte(`{"name":"squatter"}`)},
	}}
	if err := r.client.Update(context.Background(), existing); err != nil {
		t.Fatal(err)
	}

	r = NewRevisionReconciler(context.Background(), r.logger, r.client, s, ec)
	if _, err := r.Reconcile(context.Background()); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("expected ErrRevisionConflict, got %v", err)
	}
}
