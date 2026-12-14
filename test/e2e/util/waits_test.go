package e2e

import (
	"context"
	"strings"
	"testing"

	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	operatorv1alpha1 "github.com/3scale-sre/marin3r/api/operator.marin3r/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestDeploymentReadyRejectsFalseGreenRollouts(t *testing.T) {
	const image = "registry.test/marin3r:candidate"

	tests := []struct {
		name      string
		mutate    func(*appsv1.Deployment, *appsv1.ReplicaSet, *corev1.Pod)
		wantReady bool
	}{
		{name: "completed rollout with running candidate", wantReady: true},
		{name: "desired template changed but old replica ready", mutate: func(d *appsv1.Deployment, _ *appsv1.ReplicaSet, _ *corev1.Pod) {
			d.Status.UpdatedReplicas = 0
		}},
		{name: "unobserved generation", mutate: func(d *appsv1.Deployment, _ *appsv1.ReplicaSet, _ *corev1.Pod) {
			d.Status.ObservedGeneration = d.Generation - 1
		}},
		{name: "old replica still present", mutate: func(d *appsv1.Deployment, _ *appsv1.ReplicaSet, _ *corev1.Pod) {
			d.Status.Replicas = 2
		}},
		{name: "no actual pod", mutate: func(_ *appsv1.Deployment, _ *appsv1.ReplicaSet, p *corev1.Pod) {
			p.Labels = map[string]string{"app": "unrelated"}
		}},
		{name: "ready old image pod", mutate: func(_ *appsv1.Deployment, _ *appsv1.ReplicaSet, p *corev1.Pod) {
			p.Spec.Containers[0].Image = "registry.test/marin3r:baseline"
			p.Status.ContainerStatuses[0].Image = p.Spec.Containers[0].Image
		}},
		{name: "candidate desired but old container running", mutate: func(_ *appsv1.Deployment, _ *appsv1.ReplicaSet, p *corev1.Pod) {
			p.Status.ContainerStatuses[0].Image = "registry.test/marin3r:baseline"
		}},
		{name: "terminating ready pod", mutate: func(_ *appsv1.Deployment, _ *appsv1.ReplicaSet, p *corev1.Pod) {
			now := metav1.Now()
			p.DeletionTimestamp = &now
			p.Finalizers = []string{"test.example/hold"}
		}},
		{name: "container not ready", mutate: func(_ *appsv1.Deployment, _ *appsv1.ReplicaSet, p *corev1.Pod) {
			p.Status.ContainerStatuses[0].Ready = false
		}},
		{name: "container has not started", mutate: func(_ *appsv1.Deployment, _ *appsv1.ReplicaSet, p *corev1.Pod) {
			p.Status.ContainerStatuses[0].State.Running = nil
		}},
		{name: "unrelated replica set with identical labels", mutate: func(_ *appsv1.Deployment, r *appsv1.ReplicaSet, _ *corev1.Pod) {
			r.OwnerReferences[0].UID = "other-deployment"
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			labels := map[string]string{"app": "operator"}
			deployment := &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{Name: "operator", Namespace: "test", UID: "deployment", Generation: 2},
				Spec: appsv1.DeploymentSpec{Replicas: ptr.To(int32(1)), Selector: &metav1.LabelSelector{MatchLabels: labels},
					Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "manager", Image: image}}}}},
				Status: appsv1.DeploymentStatus{ObservedGeneration: 2, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1},
			}
			replicaSet := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "operator-rs", Namespace: "test", UID: "replicaset",
				Labels: labels, OwnerReferences: []metav1.OwnerReference{{UID: deployment.UID, Controller: ptr.To(true)}}}}
			pod := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: "operator-pod", Namespace: "test", UID: "pod", Labels: labels,
					OwnerReferences: []metav1.OwnerReference{{UID: replicaSet.UID, Controller: ptr.To(true)}}},
				Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "manager", Image: image}}},
				Status: corev1.PodStatus{Phase: corev1.PodRunning,
					Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
					ContainerStatuses: []corev1.ContainerStatus{{Name: "manager", Image: image, ImageID: "sha256:candidate", Ready: true,
						State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}},
			}

			if tt.mutate != nil {
				tt.mutate(deployment, replicaSet, pod)
			}

			c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(deployment, replicaSet, pod).Build()

			err := DeploymentReady(context.Background(), c, "test", "operator", image)
			if (err == nil) != tt.wantReady {
				t.Fatalf("DeploymentReady() = %v, want ready %t", err, tt.wantReady)
			}
		})
	}
}

func TestResourceOwnershipRetainsOldUIDGrandchildrenAndLeavesOLMResources(t *testing.T) {
	ctx := context.Background()

	s := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{scheme.AddToScheme, marin3rv1alpha1.AddToScheme, operatorv1alpha1.AddToScheme} {
		if err := add(s); err != nil {
			t.Fatal(err)
		}
	}

	metadata := func(name string, uid, owner types.UID) metav1.ObjectMeta {
		m := metav1.ObjectMeta{Name: name, Namespace: "test", UID: uid}
		if owner != "" {
			m.OwnerReferences = []metav1.OwnerReference{{UID: owner}}
		}

		return m
	}
	root := &operatorv1alpha1.DiscoveryService{ObjectMeta: metadata("instance", "old-root", "")}
	certificate := &operatorv1alpha1.DiscoveryServiceCertificate{ObjectMeta: metadata("certificate", "old-certificate", root.UID)}
	secret := &corev1.Secret{ObjectMeta: metadata("certificate-secret", "old-secret", certificate.UID)}
	binding := &rbacv1.RoleBinding{ObjectMeta: metadata("worker-rbac", "old-binding", root.UID)}
	service := &corev1.Service{ObjectMeta: metadata("worker-service", "old-service", root.UID)}
	deployment := &appsv1.Deployment{ObjectMeta: metadata("worker", "old-deployment", root.UID)}
	replicaSet := &appsv1.ReplicaSet{ObjectMeta: metadata("worker-rs", "old-rs", deployment.UID)}
	pod := &corev1.Pod{ObjectMeta: metadata("worker-pod", "old-pod", replicaSet.UID)}
	olmSecret := &corev1.Secret{ObjectMeta: metadata("olm-managed", "olm-secret", "copied-csv")}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(root, certificate, secret, binding, service, deployment, replicaSet, pod, olmSecret).Build()
	ownership := NewResourceOwnership(root)

	remaining, err := ownership.Remaining(ctx, c, "test")
	if err != nil || len(remaining) != 8 {
		t.Fatalf("initial owned tree = %v, %v; want eight objects", remaining, err)
	}

	// Simulate background GC removing intermediate owners first. A new root
	// with the same name must not hide old descendants or become test-owned.
	for _, object := range []client.Object{root, certificate, deployment, replicaSet} {
		if err := c.Delete(ctx, object); err != nil {
			t.Fatal(err)
		}
	}

	replacement := &operatorv1alpha1.DiscoveryService{ObjectMeta: metadata("instance", "new-root", "")}
	if err := c.Create(ctx, replacement); err != nil {
		t.Fatal(err)
	}

	remaining, err = ownership.Remaining(ctx, c, "test")
	if err != nil || len(remaining) != 4 {
		t.Fatalf("old-UID descendants after parents disappear = %v, %v; want four objects", remaining, err)
	}

	for _, name := range []string{"certificate-secret", "worker-rbac", "worker-service", "worker-pod"} {
		if !strings.Contains(strings.Join(remaining, "\n"), "/"+name+"(") {
			t.Errorf("owned tree lost %s: %v", name, remaining)
		}
	}

	for _, object := range []client.Object{secret, binding, service, pod} {
		if err := c.Delete(ctx, object); err != nil {
			t.Fatal(err)
		}
	}

	remaining, err = ownership.Remaining(ctx, c, "test")
	if err != nil || len(remaining) != 0 {
		t.Fatalf("cleanup did not quiesce: %v, %v", remaining, err)
	}

	for _, object := range []client.Object{replacement, olmSecret} {
		if err := c.Get(ctx, client.ObjectKeyFromObject(object), object); err != nil {
			t.Errorf("unrelated object %T/%s was removed: %v", object, object.GetName(), err)
		}
	}
}

func TestStandalonePodReadyRejectsOtherIdentitiesAndIncompleteContainers(t *testing.T) {
	tests := []struct {
		name      string
		mutate    func(*corev1.Pod)
		wantReady bool
	}{
		{name: "exact running standalone pod", wantReady: true},
		{name: "replacement pod", mutate: func(p *corev1.Pod) { p.UID = "replacement" }},
		{name: "controlled pod", mutate: func(p *corev1.Pod) {
			p.OwnerReferences = []metav1.OwnerReference{{UID: "another-root"}}
		}},
		{name: "pending pod with stale ready condition", mutate: func(p *corev1.Pod) { p.Status.Phase = corev1.PodPending }},
		{name: "container not running", mutate: func(p *corev1.Pod) { p.Status.ContainerStatuses[0].State.Running = nil }},
		{name: "missing running image identity", mutate: func(p *corev1.Pod) { p.Status.ContainerStatuses[0].ImageID = "" }},
		{name: "terminating pod", mutate: func(p *corev1.Pod) {
			now := metav1.Now()
			p.DeletionTimestamp, p.Finalizers = &now, []string{"test.example/hold"}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expected := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: "envoy", Namespace: "test", UID: "fixture"},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "envoy", Image: "envoy:test"}}},
				Status: corev1.PodStatus{Phase: corev1.PodRunning,
					Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
					ContainerStatuses: []corev1.ContainerStatus{{Name: "envoy", Ready: true, ImageID: "sha256:envoy",
						State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}},
			}

			current := expected.DeepCopy()
			if tt.mutate != nil {
				tt.mutate(current)
			}

			c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(current).Build()
			if err := StandalonePodReady(context.Background(), c, expected); (err == nil) != tt.wantReady {
				t.Fatalf("StandalonePodReady() = %v, want ready %t", err, tt.wantReady)
			}
		})
	}
}

func TestExactCSVSucceededRequiresNamedSuccessfulCSV(t *testing.T) {
	for _, phase := range []string{"Succeeded", "Pending", "Replacing", ""} {
		t.Run(phase, func(t *testing.T) {
			csv := &unstructured.Unstructured{Object: map[string]interface{}{
				"apiVersion": "operators.coreos.com/v1alpha1", "kind": "ClusterServiceVersion",
				"metadata": map[string]interface{}{"name": "marin3r.v1", "namespace": "install"},
				"status":   map[string]interface{}{"phase": phase},
			}}
			c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(csv).Build()

			if _, err := ExactCSVSucceeded(context.Background(), c, "install", csv.GetName()); (err == nil) != (phase == "Succeeded") {
				t.Fatalf("ExactCSVSucceeded() = %v for phase %q", err, phase)
			}

			if _, err := ExactCSVSucceeded(context.Background(), c, "install", "different-csv"); err == nil {
				t.Fatal("a different successful CSV satisfied the exact-name wait")
			}
		})
	}
}
