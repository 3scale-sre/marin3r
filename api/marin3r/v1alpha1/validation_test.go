package v1alpha1

import (
	"testing"

	"github.com/3scale-sre/marin3r/api/envoy"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
)

func TestValidateResourceShapes(t *testing.T) {
	value := &runtime.RawExtension{Raw: []byte(`{"name":"resource"}`)}
	opaque := &SecretKeySelector{Name: "secret", Key: "key", Alias: "alias"}
	type testCase struct {
		name     string
		resource Resource
		wantErr  bool
	}
	tests := []testCase{
		{name: "inline endpoint", resource: Resource{Type: envoy.Endpoint, Value: value}},
		{name: "discovered endpoint", resource: Resource{Type: envoy.Endpoint, GenerateFromEndpointSlices: &GenerateFromEndpointSlices{}}},
		{name: "TLS secret", resource: Resource{Type: envoy.Secret, GenerateFromTlsSecret: ptr.To("secret")}},
		{name: "opaque secret", resource: Resource{Type: envoy.Secret, GenerateFromOpaqueSecret: opaque}},
		{name: "missing endpoint", resource: Resource{Type: envoy.Endpoint}, wantErr: true},
		{name: "both endpoint sources", resource: Resource{Type: envoy.Endpoint, Value: value, GenerateFromEndpointSlices: &GenerateFromEndpointSlices{}}, wantErr: true},
		{name: "missing secret", resource: Resource{Type: envoy.Secret}, wantErr: true},
		{name: "both secret sources", resource: Resource{Type: envoy.Secret, GenerateFromTlsSecret: ptr.To("secret"), GenerateFromOpaqueSecret: opaque}, wantErr: true},
		{name: "inline secret", resource: Resource{Type: envoy.Secret, Value: value, GenerateFromTlsSecret: ptr.To("secret")}, wantErr: true},
		{name: "endpoint source on secret", resource: Resource{Type: envoy.Secret, GenerateFromTlsSecret: ptr.To("secret"), GenerateFromEndpointSlices: &GenerateFromEndpointSlices{}}, wantErr: true},
		{name: "empty TLS source", resource: Resource{Type: envoy.Secret, GenerateFromTlsSecret: ptr.To("")}, wantErr: true},
		{name: "empty opaque source", resource: Resource{Type: envoy.Secret, GenerateFromOpaqueSecret: &SecretKeySelector{}}, wantErr: true},
		{name: "opaque source missing key", resource: Resource{Type: envoy.Secret, GenerateFromOpaqueSecret: &SecretKeySelector{Name: "secret", Alias: "alias"}}, wantErr: true},
		{name: "opaque source missing alias", resource: Resource{Type: envoy.Secret, GenerateFromOpaqueSecret: &SecretKeySelector{Name: "secret", Key: "key"}}, wantErr: true},
		{name: "unsupported blueprint", resource: Resource{Type: envoy.Secret, GenerateFromTlsSecret: ptr.To("secret"), Blueprint: ptr.To(Blueprint("unsupported"))}, wantErr: true},
		{name: "opaque source on endpoint", resource: Resource{Type: envoy.Endpoint, Value: value, GenerateFromOpaqueSecret: opaque}, wantErr: true},
		{name: "unknown resource type", resource: Resource{Type: envoy.Type("unknown"), Value: value}, wantErr: true},
		{name: "null inline value", resource: Resource{Type: envoy.Cluster, Value: &runtime.RawExtension{Raw: []byte(`null`)}}, wantErr: true},
		{name: "empty inline value", resource: Resource{Type: envoy.Cluster, Value: &runtime.RawExtension{}}, wantErr: true},
	}
	for _, resourceType := range []envoy.Type{envoy.Cluster, envoy.Route, envoy.ScopedRoute, envoy.Listener, envoy.Runtime, envoy.ExtensionConfig} {
		tests = append(tests,
			testCase{name: string(resourceType) + " missing value", resource: Resource{Type: resourceType}, wantErr: true},
			testCase{name: string(resourceType) + " opaque source", resource: Resource{Type: resourceType, Value: value, GenerateFromOpaqueSecret: opaque}, wantErr: true},
			testCase{name: string(resourceType) + " endpoint source", resource: Resource{Type: resourceType, Value: value, GenerateFromEndpointSlices: &GenerateFromEndpointSlices{}}, wantErr: true},
			testCase{name: string(resourceType) + " blueprint", resource: Resource{Type: resourceType, Value: value, Blueprint: ptr.To(TlsCertificate)}, wantErr: true},
		)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateResourceShapes([]Resource{tt.resource}); (err != nil) != tt.wantErr {
				t.Fatalf("ValidateResourceShapes() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestEqualEnvoyConfigRevisionSpec(t *testing.T) {
	spec := func(value string) EnvoyConfigRevisionSpec {
		return EnvoyConfigRevisionSpec{NodeID: "node", Version: "version", Resources: []Resource{{
			Type: envoy.Runtime, Value: &runtime.RawExtension{Raw: []byte(value)},
		}}}
	}
	tests := []struct {
		name  string
		left  string
		right string
		equal bool
	}{
		{name: "nested key order", left: `{"a":{"b":1,"c":[{"d":true,"e":null}]},"f":2}`, right: ` {"f":2,"a":{"c":[{"e":null,"d":true}],"b":1}} `, equal: true},
		{name: "nested mutation", left: `{"a":{"b":1}}`, right: `{"a":{"b":2}}`},
		{name: "array order matters", left: `{"a":[1,2]}`, right: `{"a":[2,1]}`},
		{name: "large numbers do not round", left: `{"a":9007199254740992}`, right: `{"a":9007199254740993}`},
		{name: "invalid JSON fails closed", left: `{"a":`, right: `{"a":`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if equal := EqualEnvoyConfigRevisionSpec(spec(tt.left), spec(tt.right)); equal != tt.equal {
				t.Fatalf("EqualEnvoyConfigRevisionSpec() = %v, want %v", equal, tt.equal)
			}
		})
	}
}

func TestEqualEnvoyConfigRevisionSpecCanonicalEmptyResources(t *testing.T) {
	persisted := EnvoyConfigRevisionSpec{NodeID: "node", Version: "empty"}
	desired := persisted
	desired.Resources = []Resource{}
	if !EqualEnvoyConfigRevisionSpec(desired, persisted) {
		t.Fatal("empty desired resources do not match omitted persisted resources")
	}
	if !EqualEnvoyConfigRevisionSpec(persisted, desired) {
		t.Fatal("omitted persisted resources do not match empty desired resources")
	}
	desired.Resources = []Resource{{Type: envoy.Cluster, Value: &runtime.RawExtension{Raw: []byte(`{"name":"cluster"}`)}}}
	if EqualEnvoyConfigRevisionSpec(desired, persisted) {
		t.Fatal("nonempty desired resources match omitted persisted resources")
	}
}
