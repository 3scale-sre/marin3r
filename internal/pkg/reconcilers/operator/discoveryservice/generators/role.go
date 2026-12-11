package generators

import (
	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func (cfg *GeneratorOptions) Role() *rbacv1.Role {
	return &rbacv1.Role{
		ObjectMeta: metav1.ObjectMeta{
			Name:      cfg.ResourceName(),
			Namespace: cfg.Namespace,
			Labels:    cfg.labels(),
		},
		Rules: []rbacv1.PolicyRule{
			{
				APIGroups: []string{corev1.SchemeGroupVersion.Group},
				Resources: []string{"secrets", "pods"},
				Verbs:     []string{"get", "list", "watch"},
			},
			// The shared lifecycle reconciler persists EnvoyConfig defaults.
			{
				APIGroups: []string{marin3rv1alpha1.GroupVersion.Group},
				Resources: []string{"envoyconfigs"},
				Verbs:     []string{"get", "list", "watch", "update"},
			},
			// Revision owner references use blockOwnerDeletion, which requires
			// update permission on the owning EnvoyConfig's finalizers.
			{
				APIGroups: []string{marin3rv1alpha1.GroupVersion.Group},
				Resources: []string{"envoyconfigs/finalizers"},
				Verbs:     []string{"update"},
			},
			// Revisions are created and retained by the EnvoyConfig controller;
			// their lifecycle reconciler updates metadata to manage finalizers.
			{
				APIGroups: []string{marin3rv1alpha1.GroupVersion.Group},
				Resources: []string{"envoyconfigrevisions"},
				Verbs:     []string{"get", "list", "watch", "create", "update", "delete"},
			},
			{
				APIGroups: []string{marin3rv1alpha1.GroupVersion.Group},
				Resources: []string{"envoyconfigs/status", "envoyconfigrevisions/status"},
				Verbs:     []string{"get", "update", "patch"},
			},
			{
				APIGroups: []string{discoveryv1.SchemeGroupVersion.Group},
				Resources: []string{"endpointslices"},
				Verbs:     []string{"get", "list", "watch"},
			},
		},
	}
}
