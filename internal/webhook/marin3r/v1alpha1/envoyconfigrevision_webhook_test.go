package v1alpha1

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/3scale-sre/marin3r/api/envoy"
	envoy_serializer "github.com/3scale-sre/marin3r/api/envoy/serializer"
	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
)

func admissionRevision() *marin3rv1alpha1.EnvoyConfigRevision {
	return &marin3rv1alpha1.EnvoyConfigRevision{
		ObjectMeta: metav1.ObjectMeta{Name: "revision", Namespace: "test"},
		Spec: marin3rv1alpha1.EnvoyConfigRevisionSpec{
			NodeID: "node", Version: "version",
			Resources: []marin3rv1alpha1.Resource{{
				Type:  envoy.Cluster,
				Value: &runtime.RawExtension{Raw: []byte(`{"name":"cluster","connect_timeout":"2s"}`)},
			}},
		},
	}
}

func TestEnvoyConfigRevisionValidateUpdate(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*marin3rv1alpha1.EnvoyConfigRevision)
		wantErr bool
	}{
		{name: "unchanged", mutate: func(*marin3rv1alpha1.EnvoyConfigRevision) {}},
		{name: "metadata and finalizers", mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) {
			r.Labels = map[string]string{"label": "value"}
			r.Annotations = map[string]string{"annotation": "value"}
			r.Finalizers = []string{"finalizer"}
			r.OwnerReferences = []metav1.OwnerReference{{Name: "owner", UID: "owner-uid"}}
		}},
		{name: "status", mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) {
			r.Status.Published = ptr.To(true)
			r.Status.Tainted = ptr.To(true)
		}},
		{name: "JSON key order and whitespace", mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) {
			r.Spec.Resources[0].Value.Raw = []byte(`{ "connect_timeout": "2s", "name": "cluster" }`)
		}},
		{name: "node ID", wantErr: true, mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) { r.Spec.NodeID = "other" }},
		{name: "version", wantErr: true, mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) { r.Spec.Version = "other" }},
		{name: "explicit API default", wantErr: true, mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) { r.Spec.EnvoyAPI = ptr.To(envoy.APIv3) }},
		{name: "serialization", wantErr: true, mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) { r.Spec.Serialization = ptr.To(envoy_serializer.YAML) }},
		{name: "inline proto", wantErr: true, mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) {
			r.Spec.Resources[0].Value.Raw = []byte(`{"name":"other","connect_timeout":"2s"}`)
		}},
		{name: "resource type", wantErr: true, mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) { r.Spec.Resources[0].Type = envoy.Listener }},
		{name: "source", wantErr: true, mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) {
			r.Spec.Resources[0] = marin3rv1alpha1.Resource{Type: envoy.Secret, GenerateFromTlsSecret: ptr.To("secret")}
		}},
		{name: "legacy resources", wantErr: true, mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) {
			r.Spec.Resources = nil
			r.Spec.EnvoyResources = &marin3rv1alpha1.EnvoyResources{}
		}},
	}
	validator := &EnvoyConfigRevisionCustomValidator{}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old := admissionRevision()
			updated := old.DeepCopy()
			tt.mutate(updated)

			_, err := validator.ValidateUpdate(context.Background(), old, updated)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ValidateUpdate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestEnvoyConfigRevisionValidateCreate(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*marin3rv1alpha1.EnvoyConfigRevision)
		wantErr bool
	}{
		{name: "inline resources", mutate: func(*marin3rv1alpha1.EnvoyConfigRevision) {}},
		{name: "missing value", wantErr: true, mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) { r.Spec.Resources[0].Value = nil }},
		{name: "null value", wantErr: true, mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) { r.Spec.Resources[0].Value.Raw = []byte(`null`) }},
		{name: "invalid proto", wantErr: true, mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) {
			r.Spec.Resources[0].Value.Raw = []byte(`{"name":"cluster","connect_timeout":"bad"}`)
		}},
		{name: "both representations", wantErr: true, mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) {
			r.Spec.EnvoyResources = &marin3rv1alpha1.EnvoyResources{}
		}},
		{name: "legacy same namespace secret", mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) {
			r.Spec.Resources = nil
			r.Spec.EnvoyResources = &marin3rv1alpha1.EnvoyResources{Secrets: []marin3rv1alpha1.EnvoySecretResource{{
				Name: "secret", Ref: &corev1.SecretReference{Name: "secret", Namespace: "test"},
			}}}
		}},
		{name: "legacy cross namespace secret", wantErr: true, mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) {
			r.Spec.Resources = nil
			r.Spec.EnvoyResources = &marin3rv1alpha1.EnvoyResources{Secrets: []marin3rv1alpha1.EnvoySecretResource{{
				Name: "secret", Ref: &corev1.SecretReference{Name: "secret", Namespace: "other"},
			}}}
		}},
		{name: "legacy extension config schema", wantErr: true, mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) {
			r.Spec.Resources = nil
			r.Spec.EnvoyResources = &marin3rv1alpha1.EnvoyResources{ExtensionConfigs: []marin3rv1alpha1.EnvoyResource{{Value: `{"unknown_field":true}`}}}
		}},
	}
	validator := &EnvoyConfigRevisionCustomValidator{}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := admissionRevision()
			tt.mutate(r)

			_, err := validator.ValidateCreate(context.Background(), r)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ValidateCreate() error = %v, wantErr %v", err, tt.wantErr)
			}

			_, ecErr := (&EnvoyConfigCustomValidator{}).ValidateCreate(context.Background(), &marin3rv1alpha1.EnvoyConfig{
				ObjectMeta: r.ObjectMeta,
				Spec:       marin3rv1alpha1.EnvoyConfigSpec{Resources: r.Spec.Resources, EnvoyResources: r.Spec.EnvoyResources},
			})
			if (ecErr != nil) != tt.wantErr {
				t.Fatalf("EnvoyConfig policy diverges: error = %v, wantErr %v", ecErr, tt.wantErr)
			}
		})
	}
}

func TestEnvoyConfigRevisionAllowsMalformedLegacyMetadataUpdate(t *testing.T) {
	old := admissionRevision()
	old.Spec.Resources[0].Value = nil
	updated := old.DeepCopy()
	updated.Finalizers = []string{"cleanup"}
	validator := &EnvoyConfigRevisionCustomValidator{}

	if _, err := validator.ValidateUpdate(context.Background(), old, updated); err != nil {
		t.Fatalf("metadata update of existing malformed revision denied: %v", err)
	}

	if _, err := validator.ValidateCreate(context.Background(), updated); err == nil {
		t.Fatal("creation of malformed revision allowed")
	}
}

func TestEnvoyConfigRevisionValidatorFailsClosedForWrongTypes(t *testing.T) {
	validator := &EnvoyConfigRevisionCustomValidator{}
	if _, err := validator.ValidateCreate(context.Background(), &corev1.ConfigMap{}); err == nil {
		t.Fatal("wrong object type accepted on create")
	}

	if _, err := validator.ValidateUpdate(context.Background(), nil, admissionRevision()); err == nil {
		t.Fatal("missing old object accepted on update")
	}

	if _, err := validator.ValidateDelete(context.Background(), admissionRevision()); err != nil {
		t.Fatalf("deletion denied: %v", err)
	}
}

func TestEnvoyConfigRevisionRejectsNestedSourceMutations(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*marin3rv1alpha1.EnvoyConfigRevision)
	}{
		{name: "TLS name", mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) { *r.Spec.Resources[0].GenerateFromTlsSecret = "other" }},
		{name: "blueprint", mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) {
			r.Spec.Resources[0].Blueprint = ptr.To(marin3rv1alpha1.TlsValidationContext)
		}},
		{name: "opaque key", mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) {
			r.Spec.Resources[1].GenerateFromOpaqueSecret.Key = "other"
		}},
		{name: "opaque alias", mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) {
			r.Spec.Resources[1].GenerateFromOpaqueSecret.Alias = "other"
		}},
		{name: "endpoint selector", mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) {
			r.Spec.Resources[2].GenerateFromEndpointSlices.Selector.MatchLabels["service"] = "other"
		}},
		{name: "endpoint port", mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) {
			r.Spec.Resources[2].GenerateFromEndpointSlices.TargetPort = "other"
		}},
		{name: "resource list order", mutate: func(r *marin3rv1alpha1.EnvoyConfigRevision) {
			r.Spec.Resources[0], r.Spec.Resources[1] = r.Spec.Resources[1], r.Spec.Resources[0]
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old := admissionRevision()
			old.Spec.Resources = []marin3rv1alpha1.Resource{
				{Type: envoy.Secret, GenerateFromTlsSecret: ptr.To("tls")},
				{Type: envoy.Secret, GenerateFromOpaqueSecret: &marin3rv1alpha1.SecretKeySelector{Name: "opaque", Key: "key", Alias: "alias"}},
				{Type: envoy.Endpoint, GenerateFromEndpointSlices: &marin3rv1alpha1.GenerateFromEndpointSlices{
					ClusterName: "cluster", TargetPort: "http", Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"service": "original"}},
				}},
			}
			updated := old.DeepCopy()
			tt.mutate(updated)

			if _, err := (&EnvoyConfigRevisionCustomValidator{}).ValidateUpdate(context.Background(), old, updated); err == nil {
				t.Fatal("nested spec mutation accepted")
			}
		})
	}
}

func TestEnvoyConfigRevisionAcceptsPersistedEmptyResources(t *testing.T) {
	tests := []struct {
		name string
		spec marin3rv1alpha1.EnvoyConfigSpec
	}{
		{name: "empty legacy conversion", spec: marin3rv1alpha1.EnvoyConfigSpec{EnvoyResources: &marin3rv1alpha1.EnvoyResources{}}},
		{name: "empty modern resources", spec: marin3rv1alpha1.EnvoyConfigSpec{Resources: []marin3rv1alpha1.Resource{}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ec := &marin3rv1alpha1.EnvoyConfig{Spec: tt.spec}
			if _, err := (&EnvoyConfigCustomValidator{}).ValidateCreate(context.Background(), ec); err != nil {
				t.Fatalf("empty source rejected by EnvoyConfig admission: %v", err)
			}

			resources := tt.spec.Resources

			if tt.spec.EnvoyResources != nil {
				var err error

				resources, err = tt.spec.EnvoyResources.Resources(envoy_serializer.JSON)
				if err != nil {
					t.Fatalf("converting empty legacy resources: %v", err)
				}
			}

			revision := admissionRevision()
			revision.Spec.Resources = resources

			encoded, err := json.Marshal(revision)
			if err != nil {
				t.Fatalf("serializing empty revision: %v", err)
			}

			var persisted marin3rv1alpha1.EnvoyConfigRevision
			if err := json.Unmarshal(encoded, &persisted); err != nil {
				t.Fatalf("decoding persisted empty revision: %v", err)
			}

			if persisted.Spec.Resources != nil || persisted.Spec.EnvoyResources != nil {
				t.Fatal("expected empty canonical resources to be omitted on persistence")
			}

			validator := &EnvoyConfigRevisionCustomValidator{}
			if _, err := validator.ValidateCreate(context.Background(), &persisted); err != nil {
				t.Fatalf("persisted empty revision rejected: %v", err)
			}

			if err := marin3rv1alpha1.ValidateEnvoyConfigRevisionSpec(persisted.Spec, persisted.Namespace); err != nil {
				t.Fatalf("persisted empty revision rejected before loading: %v", err)
			}

			if _, err := validator.ValidateUpdate(context.Background(), revision, &persisted); err != nil {
				t.Fatalf("empty resource serialization changed immutable spec: %v", err)
			}
		})
	}

	if _, err := (&EnvoyConfigCustomValidator{}).ValidateCreate(context.Background(), &marin3rv1alpha1.EnvoyConfig{}); err == nil {
		t.Fatal("EnvoyConfig without either source unexpectedly accepted")
	}
}
