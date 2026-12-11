package reconcilers

import (
	"reflect"
	"testing"

	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
)

func TestIsStatusReconciled(t *testing.T) {
	type args struct {
		ec               *marin3rv1alpha1.EnvoyConfig
		cacheState       string
		publishedVersion string
		list             *marin3rv1alpha1.EnvoyConfigRevisionList
	}

	tests := []struct {
		name string
		args args
		want bool
	}{
		{
			name: "Status already up to date, returns true",
			args: args{
				ec: &marin3rv1alpha1.EnvoyConfig{
					Status: marin3rv1alpha1.EnvoyConfigStatus{
						DesiredVersion:   ptr.To("6758fd786c"),
						PublishedVersion: ptr.To("6758fd786c"),
						CacheState:       ptr.To(marin3rv1alpha1.InSyncState),
						ConfigRevisions: []marin3rv1alpha1.ConfigRevisionRef{
							{Version: "1", Ref: corev1.ObjectReference{Name: "ecr1", Namespace: "test"}},
							{Version: "2", Ref: corev1.ObjectReference{Name: "ecr2", Namespace: "test"}},
						},
						Conditions: []metav1.Condition{
							{Type: marin3rv1alpha1.CacheOutOfSyncCondition, Status: metav1.ConditionFalse, Message: "a"},
							{Type: marin3rv1alpha1.RollbackFailedCondition, Status: metav1.ConditionFalse, Message: "a"},
						},
					},
				},
				cacheState:       marin3rv1alpha1.InSyncState,
				publishedVersion: "6758fd786c",
				list: &marin3rv1alpha1.EnvoyConfigRevisionList{
					Items: []marin3rv1alpha1.EnvoyConfigRevision{
						{
							ObjectMeta: metav1.ObjectMeta{Name: "ecr1", Namespace: "test"},
							Spec:       marin3rv1alpha1.EnvoyConfigRevisionSpec{Version: "1"},
						},
						{
							ObjectMeta: metav1.ObjectMeta{Name: "ecr2", Namespace: "test"},
							Spec:       marin3rv1alpha1.EnvoyConfigRevisionSpec{Version: "2"},
						},
					},
				},
			},
			want: true,
		},
		{
			name: "RollbackFailedCondition needs to be inactive, returns false",
			args: args{
				ec: &marin3rv1alpha1.EnvoyConfig{
					Status: marin3rv1alpha1.EnvoyConfigStatus{
						DesiredVersion:   ptr.To("6758fd786c"),
						PublishedVersion: ptr.To("6758fd786c"),
						CacheState:       ptr.To(marin3rv1alpha1.InSyncState),
						ConfigRevisions:  []marin3rv1alpha1.ConfigRevisionRef{},
						Conditions: []metav1.Condition{
							{Type: marin3rv1alpha1.CacheOutOfSyncCondition, Status: metav1.ConditionFalse, Message: "a"},
							{Type: marin3rv1alpha1.RollbackFailedCondition, Status: metav1.ConditionTrue, Message: "a"},
						},
					},
				},
				cacheState:       marin3rv1alpha1.InSyncState,
				publishedVersion: "6758fd786c",
				list:             &marin3rv1alpha1.EnvoyConfigRevisionList{},
			},
			want: false,
		},
		{
			name: "CacheOutOfSyncCondition needs to be inactive, returns false",
			args: args{
				ec: &marin3rv1alpha1.EnvoyConfig{
					Status: marin3rv1alpha1.EnvoyConfigStatus{
						DesiredVersion:   ptr.To("6758fd786c"),
						PublishedVersion: ptr.To("6758fd786c"),
						CacheState:       ptr.To(marin3rv1alpha1.InSyncState),
						ConfigRevisions:  []marin3rv1alpha1.ConfigRevisionRef{},
						Conditions: []metav1.Condition{
							{Type: marin3rv1alpha1.CacheOutOfSyncCondition, Status: metav1.ConditionTrue, Message: "a"},
							{Type: marin3rv1alpha1.RollbackFailedCondition, Status: metav1.ConditionFalse, Message: "a"},
						},
					},
				},
				cacheState:       marin3rv1alpha1.InSyncState,
				publishedVersion: "6758fd786c",
				list:             &marin3rv1alpha1.EnvoyConfigRevisionList{},
			},
			want: false,
		},
		{
			name: "CacheOutOfSyncCondition and RollbackFailedCondition need to be active, returns false",
			args: args{
				ec: &marin3rv1alpha1.EnvoyConfig{
					Status: marin3rv1alpha1.EnvoyConfigStatus{
						DesiredVersion:   ptr.To("6758fd786c"),
						PublishedVersion: ptr.To("6758fd786c"),
						CacheState:       ptr.To(marin3rv1alpha1.RollbackFailedState),
						ConfigRevisions:  []marin3rv1alpha1.ConfigRevisionRef{},
						Conditions: []metav1.Condition{
							{Type: marin3rv1alpha1.CacheOutOfSyncCondition, Status: metav1.ConditionFalse, Message: "a"},
							{Type: marin3rv1alpha1.RollbackFailedCondition, Status: metav1.ConditionFalse, Message: "a"},
						},
					},
				},
				cacheState:       marin3rv1alpha1.InSyncState,
				publishedVersion: "6758fd786c",
				list:             &marin3rv1alpha1.EnvoyConfigRevisionList{},
			},
			want: false,
		},
		{
			name: "DesiredVersion needs update, return false",
			args: args{
				ec: &marin3rv1alpha1.EnvoyConfig{
					Status: marin3rv1alpha1.EnvoyConfigStatus{
						DesiredVersion:   ptr.To("xxxx"),
						PublishedVersion: ptr.To("6758fd786c"),
						CacheState:       ptr.To(marin3rv1alpha1.InSyncState),
						ConfigRevisions:  []marin3rv1alpha1.ConfigRevisionRef{},
						Conditions: []metav1.Condition{
							{Type: marin3rv1alpha1.CacheOutOfSyncCondition, Status: metav1.ConditionFalse, Message: "a"},
							{Type: marin3rv1alpha1.RollbackFailedCondition, Status: metav1.ConditionFalse, Message: "a"},
						},
					},
				},
				cacheState:       marin3rv1alpha1.InSyncState,
				publishedVersion: "6758fd786c",
				list:             &marin3rv1alpha1.EnvoyConfigRevisionList{},
			},
			want: false,
		},
		{
			name: "PublishedVersion needs update, return false",
			args: args{
				ec: &marin3rv1alpha1.EnvoyConfig{
					Status: marin3rv1alpha1.EnvoyConfigStatus{
						DesiredVersion:   ptr.To("6758fd786c"),
						PublishedVersion: ptr.To("xxxx"),
						CacheState:       ptr.To(marin3rv1alpha1.InSyncState),
						ConfigRevisions:  []marin3rv1alpha1.ConfigRevisionRef{},
						Conditions: []metav1.Condition{
							{Type: marin3rv1alpha1.CacheOutOfSyncCondition, Status: metav1.ConditionFalse, Message: "a"},
							{Type: marin3rv1alpha1.RollbackFailedCondition, Status: metav1.ConditionFalse, Message: "a"},
						},
					},
				},
				cacheState:       marin3rv1alpha1.InSyncState,
				publishedVersion: "6758fd786c",
				list:             &marin3rv1alpha1.EnvoyConfigRevisionList{},
			},
			want: false,
		},
		{
			name: "CacheState needs update, return false",
			args: args{
				ec: &marin3rv1alpha1.EnvoyConfig{
					Status: marin3rv1alpha1.EnvoyConfigStatus{
						DesiredVersion:   ptr.To("6758fd786c"),
						PublishedVersion: ptr.To("xxxx"),
						CacheState:       ptr.To(marin3rv1alpha1.InSyncState),
						ConfigRevisions:  []marin3rv1alpha1.ConfigRevisionRef{},
						Conditions: []metav1.Condition{
							{Type: marin3rv1alpha1.CacheOutOfSyncCondition, Status: metav1.ConditionFalse, Message: "a"},
							{Type: marin3rv1alpha1.RollbackFailedCondition, Status: metav1.ConditionFalse, Message: "a"},
						},
					},
				},
				cacheState:       marin3rv1alpha1.RollbackState,
				publishedVersion: "xxxx",
				list:             &marin3rv1alpha1.EnvoyConfigRevisionList{},
			},
			want: false,
		},
		{
			name: "Status empty, return false",
			args: args{
				ec: &marin3rv1alpha1.EnvoyConfig{
					Status: marin3rv1alpha1.EnvoyConfigStatus{},
				},
				cacheState:       marin3rv1alpha1.RollbackState,
				publishedVersion: "xxxx",
				list:             &marin3rv1alpha1.EnvoyConfigRevisionList{},
			},
			want: false,
		},
		{
			name: "RollbackFailed/Recovered condition is missing the message property",
			args: args{
				ec: &marin3rv1alpha1.EnvoyConfig{
					Status: marin3rv1alpha1.EnvoyConfigStatus{
						DesiredVersion:   ptr.To("6758fd786c"),
						PublishedVersion: ptr.To("6758fd786c"),
						CacheState:       ptr.To(marin3rv1alpha1.InSyncState),
						ConfigRevisions: []marin3rv1alpha1.ConfigRevisionRef{
							{Version: "1", Ref: corev1.ObjectReference{Name: "ecr1", Namespace: "test"}},
							{Version: "2", Ref: corev1.ObjectReference{Name: "ecr2", Namespace: "test"}},
						},
						Conditions: []metav1.Condition{
							{Type: marin3rv1alpha1.CacheOutOfSyncCondition, Status: metav1.ConditionFalse, Message: "a"},
							{Type: marin3rv1alpha1.RollbackFailedCondition, Status: metav1.ConditionFalse},
						},
					},
				},
				cacheState:       marin3rv1alpha1.InSyncState,
				publishedVersion: "6758fd786c",
				list: &marin3rv1alpha1.EnvoyConfigRevisionList{
					Items: []marin3rv1alpha1.EnvoyConfigRevision{
						{
							ObjectMeta: metav1.ObjectMeta{Name: "ecr1", Namespace: "test"},
							Spec:       marin3rv1alpha1.EnvoyConfigRevisionSpec{Version: "1"},
						},
						{
							ObjectMeta: metav1.ObjectMeta{Name: "ecr2", Namespace: "test"},
							Spec:       marin3rv1alpha1.EnvoyConfigRevisionSpec{Version: "2"},
						},
					},
				},
			},
			want: false,
		},
		{
			name: "Status empty, return false",
			args: args{
				ec: &marin3rv1alpha1.EnvoyConfig{
					Status: marin3rv1alpha1.EnvoyConfigStatus{},
				},
				cacheState:       marin3rv1alpha1.RollbackState,
				publishedVersion: "xxxx",
				list:             &marin3rv1alpha1.EnvoyConfigRevisionList{},
			},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsStatusReconciled(tt.args.ec, tt.args.cacheState, tt.args.publishedVersion, tt.args.list); got != tt.want {
				t.Errorf("IsStatusReconciled() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSelectedRevisionTracksExactIdentity(t *testing.T) {
	ec := &marin3rv1alpha1.EnvoyConfig{}
	list := &marin3rv1alpha1.EnvoyConfigRevisionList{Items: []marin3rv1alpha1.EnvoyConfigRevision{{
		ObjectMeta: metav1.ObjectMeta{Name: "revision", Namespace: "test", UID: "original"},
		Spec:       marin3rv1alpha1.EnvoyConfigRevisionSpec{Version: "version"},
	}}}
	IsStatusReconciled(ec, marin3rv1alpha1.InSyncState, "version", list)

	if ec.Status.SelectedRevision == nil || ec.Status.SelectedRevision.Ref.UID != "original" {
		t.Fatalf("missing original selection: %#v", ec.Status.SelectedRevision)
	}

	list.Items[0].UID = "replacement"
	if IsStatusReconciled(ec, marin3rv1alpha1.InSyncState, "version", list) || ec.Status.SelectedRevision.Ref.UID != "replacement" {
		t.Fatalf("same-version identity change was ignored: %#v", ec.Status.SelectedRevision)
	}

	IsStatusReconciled(ec, marin3rv1alpha1.RollbackFailedState, "", list)

	if ec.Status.SelectedRevision != nil {
		t.Fatal("all-tainted selection was not cleared")
	}
}

func Test_generateRevisionList(t *testing.T) {
	type args struct {
		list *marin3rv1alpha1.EnvoyConfigRevisionList
	}

	tests := []struct {
		name string
		args args
		want []marin3rv1alpha1.ConfigRevisionRef
	}{
		{
			name: "Generates a list of revision references",
			args: args{list: &marin3rv1alpha1.EnvoyConfigRevisionList{
				Items: []marin3rv1alpha1.EnvoyConfigRevision{
					{
						ObjectMeta: metav1.ObjectMeta{
							Name:      "ecr1",
							Namespace: "test",
						},
						Spec: marin3rv1alpha1.EnvoyConfigRevisionSpec{
							Version: "1",
						},
					},
					{
						ObjectMeta: metav1.ObjectMeta{
							Name:      "ecr2",
							Namespace: "test",
						},
						Spec: marin3rv1alpha1.EnvoyConfigRevisionSpec{
							Version: "2",
						},
					},
				},
			}},
			want: []marin3rv1alpha1.ConfigRevisionRef{
				{
					Version: "1",
					Ref: corev1.ObjectReference{
						Name:      "ecr1",
						Namespace: "test",
					},
				},
				{
					Version: "2",
					Ref: corev1.ObjectReference{
						Name:      "ecr2",
						Namespace: "test",
					},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := generateRevisionList(tt.args.list); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("generateRevisionList() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRevisionConflictCondition(t *testing.T) {
	ec := &marin3rv1alpha1.EnvoyConfig{}
	list := &marin3rv1alpha1.EnvoyConfigRevisionList{}

	if !SetRevisionConflict(ec, "conflict") {
		t.Fatal("first conflict must request a status update")
	}

	if SetRevisionConflict(ec, "conflict") {
		t.Fatal("repeated identical conflict must not request a status update")
	}

	if !meta.IsStatusConditionTrue(ec.Status.Conditions, marin3rv1alpha1.RevisionConflictCondition) {
		t.Fatal("conflict condition not set")
	}

	// A reconcile that reaches the status calculation has no conflict.
	if IsStatusReconciled(ec, marin3rv1alpha1.InSyncState, ec.GetEnvoyResourcesVersion(), list) {
		t.Fatal("clearing the conflict must request a status update")
	}

	if !meta.IsStatusConditionFalse(ec.Status.Conditions, marin3rv1alpha1.RevisionConflictCondition) {
		t.Fatalf("conflict condition not cleared: %#v", ec.Status.Conditions)
	}
}
