package reconcilers

import (
	"context"
	"testing"

	"github.com/3scale-sre/marin3r/api/envoy"
	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	xdss_v3 "github.com/3scale-sre/marin3r/internal/pkg/discoveryservice/xdss/v3"
	envoy_config_endpoint_v3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
)

func TestCacheRejectsMalformedResourceShapesWithoutReplacingSnapshot(t *testing.T) {
	type testCase struct {
		name     string
		resource marin3rv1alpha1.Resource
	}

	tests := make([]testCase, 0, 14)
	tests = append(tests, []testCase{
		{name: "endpoint source conflict", resource: marin3rv1alpha1.Resource{Type: envoy.Endpoint, Value: &runtime.RawExtension{Raw: []byte(`{}`)}, GenerateFromEndpointSlices: &marin3rv1alpha1.GenerateFromEndpointSlices{}}},
		{name: "both secret sources", resource: marin3rv1alpha1.Resource{Type: envoy.Secret, GenerateFromTlsSecret: ptr.To("secret"), GenerateFromOpaqueSecret: &marin3rv1alpha1.SecretKeySelector{Name: "secret", Key: "key", Alias: "alias"}}},
		{name: "opaque source on endpoint", resource: marin3rv1alpha1.Resource{Type: envoy.Endpoint, GenerateFromEndpointSlices: &marin3rv1alpha1.GenerateFromEndpointSlices{}, GenerateFromOpaqueSecret: &marin3rv1alpha1.SecretKeySelector{Name: "secret", Key: "key", Alias: "alias"}}},
		{name: "unknown blueprint", resource: marin3rv1alpha1.Resource{Type: envoy.Secret, GenerateFromTlsSecret: ptr.To("secret"), Blueprint: ptr.To(marin3rv1alpha1.Blueprint("unknown"))}},
		{name: "unknown type", resource: marin3rv1alpha1.Resource{Type: envoy.Type("unknown")}},
		{name: "empty raw value", resource: marin3rv1alpha1.Resource{Type: envoy.Cluster, Value: &runtime.RawExtension{}}},
	}...)

	for _, resourceType := range []envoy.Type{envoy.Endpoint, envoy.Cluster, envoy.Route, envoy.ScopedRoute, envoy.Listener, envoy.Runtime, envoy.ExtensionConfig, envoy.Secret} {
		tests = append(tests, testCase{name: "missing source " + string(resourceType), resource: marin3rv1alpha1.Resource{Type: resourceType}})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			cache := xdss_v3.NewCache()
			old := cache.NewSnapshot().SetResources(envoy.Endpoint, []envoy.Resource{
				&envoy_config_endpoint_v3.ClusterLoadAssignment{ClusterName: "known-good"},
			})

			if err := cache.SetSnapshot(ctx, "node", old); err != nil {
				t.Fatalf("seeding snapshot: %v", err)
			}
			// No client, decoder or generator: malformed shapes must fail before
			// fetching dependencies or dereferencing any inline value.
			r := CacheReconciler{xdsCache: cache}

			got, err := r.Reconcile(ctx, types.NamespacedName{Name: "revision", Namespace: "test"}, []marin3rv1alpha1.Resource{tt.resource}, "node", "bad-version")
			if !apierrors.IsInvalid(err) || got != nil {
				t.Fatalf("Reconcile() = %v, %v; want nil and Invalid", got, err)
			}

			current, err := cache.GetSnapshot("node")
			if err != nil {
				t.Fatalf("reading known-good snapshot: %v", err)
			}

			if current.GetVersion(envoy.Endpoint) != old.GetVersion(envoy.Endpoint) {
				t.Fatal("malformed revision replaced known-good snapshot")
			}
		})
	}
}

func TestCacheLoadsPersistedEmptyRevision(t *testing.T) {
	tests := []struct {
		name      string
		resources []marin3rv1alpha1.Resource
	}{
		{name: "omitted resources"},
		{name: "empty resources", resources: []marin3rv1alpha1.Resource{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := CacheReconciler{xdsCache: xdss_v3.NewCache()}

			snapshot, err := r.GenerateSnapshot(context.Background(), types.NamespacedName{Name: "revision", Namespace: "test"}, tt.resources)
			if err != nil {
				t.Fatalf("loading empty revision: %v", err)
			}

			for _, resourceType := range []envoy.Type{envoy.Endpoint, envoy.Cluster, envoy.Route, envoy.ScopedRoute, envoy.Listener, envoy.Runtime, envoy.ExtensionConfig, envoy.Secret} {
				if len(snapshot.GetResources(resourceType)) != 0 {
					t.Fatalf("empty revision generated %s resources", resourceType)
				}
			}
		})
	}
}
