package generators

import (
	"os"
	"path/filepath"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/util/yaml"
)

// managerRole loads the operator Role generated from the kubebuilder RBAC markers.
func managerRole(t *testing.T) *rbacv1.Role {
	t.Helper()

	f, err := os.Open(filepath.Join("..", "..", "..", "..", "..", "..", "config", "rbac", "role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	role := &rbacv1.Role{}
	if err := yaml.NewYAMLOrJSONDecoder(f, 4096).Decode(role); err != nil {
		t.Fatal(err)
	}

	if role.Kind != "Role" || len(role.Rules) == 0 {
		t.Fatalf("unexpected content in config/rbac/role.yaml: kind=%q rules=%d", role.Kind, len(role.Rules))
	}

	return role
}

func matches(set []string, v string) bool {
	for _, s := range set {
		if s == v || s == rbacv1.ResourceAll {
			return true
		}
	}

	return false
}

// grants reports whether any rule grants verb on group/resource.
func grants(rules []rbacv1.PolicyRule, group, resource, verb string) bool {
	for _, r := range rules {
		if len(r.ResourceNames) == 0 && len(r.NonResourceURLs) == 0 &&
			matches(r.APIGroups, group) && matches(r.Resources, resource) && matches(r.Verbs, verb) {
			return true
		}
	}

	return false
}

func hasWildcard(rules []rbacv1.PolicyRule) (rbacv1.PolicyRule, bool) {
	for _, r := range rules {
		for _, set := range [][]string{r.APIGroups, r.Resources, r.Verbs} {
			for _, v := range set {
				if v == rbacv1.ResourceAll {
					return r, true
				}
			}
		}
	}

	return rbacv1.PolicyRule{}, false
}

// Kubernetes only lets the operator create the worker Role if the operator
// itself holds every permission in it (it has no bind or escalate verbs), so the
// operator's markers must always be a superset of the generated worker Role.
func TestWorkerRoleIsDelegableByOperator(t *testing.T) {
	manager := managerRole(t).Rules
	worker := (&GeneratorOptions{InstanceName: "test", Namespace: "default"}).Role().Rules

	for _, rule := range worker {
		for _, group := range rule.APIGroups {
			for _, resource := range rule.Resources {
				for _, verb := range rule.Verbs {
					if !grants(manager, group, resource, verb) {
						t.Errorf("operator role does not hold %q on %q/%q, so it cannot grant it to the discovery service: "+
							"add a kubebuilder rbac marker to the DiscoveryService controller and run make manifests",
							verb, group, resource)
					}
				}
			}
		}
	}
}

func TestRolesHaveNoWildcards(t *testing.T) {
	worker := (&GeneratorOptions{InstanceName: "test", Namespace: "default"}).Role().Rules

	if rule, found := hasWildcard(worker); found {
		t.Errorf("discovery service Role grants a wildcard: %v", rule)
	}

	if rule, found := hasWildcard(managerRole(t).Rules); found {
		t.Errorf("operator Role grants a wildcard: %v", rule)
	}
}
