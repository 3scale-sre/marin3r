package v1alpha1

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/3scale-sre/marin3r/api/envoy"
	envoy_resources "github.com/3scale-sre/marin3r/api/envoy/resources"
	envoy_serializer "github.com/3scale-sre/marin3r/api/envoy/serializer"
	errorutil "github.com/3scale-sre/marin3r/api/pkg/error"
)

// ValidateEnvoyConfigSpec validates resource sources and their Envoy schemas.
func ValidateEnvoyConfigSpec(spec EnvoyConfigSpec, namespace string) error {
	ec := EnvoyConfig{Spec: spec}
	return validateResourceSources(spec.Resources, spec.EnvoyResources, namespace, ec.GetEnvoyAPIVersion(), ec.GetSerialization())
}

// ValidateEnvoyConfigRevisionSpec applies resource policy to stored revisions.
func ValidateEnvoyConfigRevisionSpec(spec EnvoyConfigRevisionSpec, namespace string) error {
	// Empty modern resource lists disappear on persistence because of omitempty,
	// including revisions converted from an empty legacy EnvoyResources object.
	if spec.Resources == nil && spec.EnvoyResources == nil {
		return nil
	}
	ecr := EnvoyConfigRevision{Spec: spec}
	return validateResourceSources(spec.Resources, spec.EnvoyResources, namespace, ecr.GetEnvoyAPIVersion(), ecr.GetSerialization())
}

func validateResourceSources(resources []Resource, legacy *EnvoyResources, namespace string, api envoy.APIVersion, serialization envoy_serializer.Serialization) error {
	if (legacy == nil) == (resources == nil) {
		return fmt.Errorf("one and only one of 'spec.envoyResources', 'spec.resources' must be set")
	}
	if legacy != nil {
		return ValidateEnvoyResources(legacy, namespace, api, serialization)
	}
	return ValidateResources(resources, api)
}

// ValidateResourceShapes checks sources before any loader dereferences their values.
// Generated Secret and EndpointSlice resources are always namespace-local.
func ValidateResourceShapes(resources []Resource) error {
	for i := range resources {
		if err := validateResourceShape(&resources[i]); err != nil {
			return fmt.Errorf("spec.resources[%d]: %w", i, err)
		}
	}
	return nil
}

func validateResourceShape(resource *Resource) error {
	switch resource.Type {
	case envoy.Secret:
		if (resource.GenerateFromTlsSecret == nil) == (resource.GenerateFromOpaqueSecret == nil) {
			return fmt.Errorf("exactly one of 'generateFromTlsSecret', 'generateFromOpaqueSecret' must be set for type '%s'", resource.Type)
		}
		if resource.Value != nil || resource.GenerateFromEndpointSlices != nil {
			return fmt.Errorf("'value' and 'generateFromEndpointSlices' cannot be used for type '%s'", resource.Type)
		}
		if resource.GenerateFromTlsSecret != nil && *resource.GenerateFromTlsSecret == "" {
			return fmt.Errorf("'generateFromTlsSecret' cannot be empty")
		}
		if source := resource.GenerateFromOpaqueSecret; source != nil && (source.Name == "" || source.Key == "" || source.Alias == "") {
			return fmt.Errorf("'generateFromOpaqueSecret' requires nonempty 'name', 'key', and 'alias'")
		}
		if resource.Blueprint != nil && *resource.Blueprint != TlsCertificate && *resource.Blueprint != TlsValidationContext {
			return fmt.Errorf("unsupported secret blueprint %q", *resource.Blueprint)
		}
		return nil
	case envoy.Endpoint:
		if (resource.Value == nil) == (resource.GenerateFromEndpointSlices == nil) {
			return fmt.Errorf("exactly one of 'value', 'generateFromEndpointSlices' must be set for type '%s'", resource.Type)
		}
	case envoy.Cluster, envoy.Route, envoy.ScopedRoute, envoy.Listener, envoy.Runtime, envoy.ExtensionConfig:
		if resource.Value == nil {
			return fmt.Errorf("'value' must be set for type '%s'", resource.Type)
		}
		if resource.GenerateFromEndpointSlices != nil {
			return fmt.Errorf("'generateFromEndpointSlices' can only be used for type '%s'", envoy.Endpoint)
		}
	default:
		return fmt.Errorf("unsupported resource type %q", resource.Type)
	}
	if resource.GenerateFromTlsSecret != nil || resource.GenerateFromOpaqueSecret != nil || resource.Blueprint != nil {
		return fmt.Errorf("Secret sources and 'blueprint' can only be used for type '%s'", envoy.Secret)
	}
	if resource.Value != nil {
		value := bytes.TrimSpace(resource.Value.Raw)
		if len(value) == 0 || value[0] != '{' {
			return fmt.Errorf("'value' must be a JSON object for type '%s'", resource.Type)
		}
	}
	return nil
}

// ValidateResources validates modern resource definitions, including inline Envoy protos.
func ValidateResources(resources []Resource, api envoy.APIVersion) error {
	if err := ValidateResourceShapes(resources); err != nil {
		return err
	}
	var errs []error
	for i := range resources {
		resource := &resources[i]
		if resource.Value == nil {
			continue
		}
		if err := envoy_resources.Validate(string(resource.Value.Raw), envoy_serializer.JSON, api, resource.Type); err != nil {
			errs = append(errs, fmt.Errorf("spec.resources[%d].value: %w", i, err))
		}
	}
	if len(errs) != 0 {
		return errorutil.NewMultiError(errs)
	}
	return nil
}

// ValidateEnvoyResources preserves validation of deprecated resources and Secret references.
func ValidateEnvoyResources(resources *EnvoyResources, namespace string, api envoy.APIVersion, serialization envoy_serializer.Serialization) error {
	var errs []error
	groups := []struct {
		typeName envoy.Type
		items    []EnvoyResource
	}{
		{envoy.Endpoint, resources.Endpoints},
		{envoy.Cluster, resources.Clusters},
		{envoy.Route, resources.Routes},
		{envoy.ScopedRoute, resources.ScopedRoutes},
		{envoy.Listener, resources.Listeners},
		{envoy.Runtime, resources.Runtimes},
		{envoy.ExtensionConfig, resources.ExtensionConfigs},
	}
	for _, group := range groups {
		for _, resource := range group.items {
			if err := envoy_resources.Validate(resource.Value, serialization, api, group.typeName); err != nil {
				errs = append(errs, err)
			}
		}
	}
	for _, secret := range resources.Secrets {
		if err := secret.Validate(namespace); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) != 0 {
		return errorutil.NewMultiError(errs)
	}
	return nil
}

// EqualEnvoyConfigRevisionSpec compares the entire spec, ignoring only JSON object
// key order and whitespace. Numbers retain their precision; list order and explicit
// defaults remain significant. Invalid JSON never compares equal.
func EqualEnvoyConfigRevisionSpec(a, b EnvoyConfigRevisionSpec) bool {
	left, err := json.Marshal(a)
	if err != nil {
		return false
	}
	right, err := json.Marshal(b)
	if err != nil {
		return false
	}
	if bytes.Equal(left, right) {
		return true
	}
	var leftValue, rightValue interface{}
	leftDecoder := json.NewDecoder(bytes.NewReader(left))
	leftDecoder.UseNumber()
	rightDecoder := json.NewDecoder(bytes.NewReader(right))
	rightDecoder.UseNumber()
	if leftDecoder.Decode(&leftValue) != nil || rightDecoder.Decode(&rightValue) != nil {
		return false
	}
	return reflect.DeepEqual(leftValue, rightValue)
}
