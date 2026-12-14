package e2e

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	admissionv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Setup prepares every lane, installing the candidate only for functional lanes.
// The upgrade scenario owns baseline installation and the subsequent transition.
func (r *Run) Setup(ctx context.Context, c client.Client) error {
	if r.Mode != "kustomize" && r.Mode != "olm-selected" && r.Mode != "olm-upgrade" {
		return fmt.Errorf("setup does not support lane %q", r.Mode)
	}

	if err := r.CreateNamespaces(ctx, c); err != nil {
		return err
	}

	if r.Mode == "olm-upgrade" {
		baseline, err := r.ResolveBaseline(ctx)
		if err != nil {
			return err
		}

		r.Baseline = baseline

		candidate, err := r.BuildCandidate(ctx, baseline.CandidateVersion, true)
		if err != nil {
			return err
		}

		r.UpgradeCatalog = r.Registry + "/marin3r-" + r.ID + "-upgrade-catalog:v" + candidate.Version
		if err := r.BuildCatalog(ctx, r.UpgradeCatalog, baseline, candidate); err != nil {
			return err
		}

		return r.WriteJSON("run.json", r)
	}

	candidate, err := r.BuildCandidate(ctx, "0.0.0-e2e-"+r.ID, r.Mode == "olm-selected")
	if err != nil {
		return err
	}

	if r.Mode == "olm-selected" {
		candidate.Catalog = r.Registry + "/marin3r-" + r.ID + "-catalog:v" + candidate.Version
		if err := r.BuildCatalog(ctx, candidate.Catalog, nil, candidate); err != nil {
			return err
		}

		if err := r.WriteJSON("candidate.json", candidate); err != nil {
			return err
		}

		if err := r.InstallOLM(ctx, c, candidate.Catalog, "marin3r.v"+candidate.Version); err != nil {
			return err
		}

		return r.WriteJSON("run.json", r)
	}

	if err := r.installKustomize(ctx, c); err != nil {
		return err
	}

	if err := r.waitForOperator(ctx, c, candidate.Image); err != nil {
		return err
	}

	return r.WriteJSON("run.json", r)
}

func (r *Run) installKustomize(ctx context.Context, c client.Client) error {
	data, err := os.ReadFile(filepath.Join(r.Artifacts, "kustomize.yaml"))
	if err != nil {
		return fmt.Errorf("read persisted config/test: %w", err)
	}

	decoder := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096)

	for {
		object := &unstructured.Unstructured{}
		if err := decoder.Decode(&object.Object); err != nil {
			if err == io.EOF {
				return nil
			}

			return fmt.Errorf("decode persisted config/test: %w", err)
		}

		if len(object.Object) == 0 {
			continue
		}
		// Discovery can have cached the API set before our CRDs existed.
		if err := awaitInstallation(ctx, "apply "+object.GetKind()+"/"+object.GetName(), 2*time.Minute, func(ctx context.Context) error {
			err := c.Patch(ctx, object, client.Apply, client.FieldOwner("marin3r-e2e"), client.ForceOwnership)
			if meta.IsNoMatchError(err) {
				if mapper, ok := c.RESTMapper().(meta.ResettableRESTMapper); ok {
					mapper.Reset()
				}

				return err
			}
			if err != nil {
				return fmt.Errorf("apply rendered resource: %w", err)
			}

			return nil
		}); err != nil {
			return err
		}

		if object.GetKind() != "CustomResourceDefinition" {
			continue
		}

		if err := awaitInstallation(ctx, "CRD "+object.GetName()+" Established", 2*time.Minute, func(ctx context.Context) error {
			crd := &apiextensionsv1.CustomResourceDefinition{}
			if err := c.Get(ctx, client.ObjectKey{Name: object.GetName()}, crd); err != nil {
				return err
			}
			for _, condition := range crd.Status.Conditions {
				if condition.Type == apiextensionsv1.Established && condition.Status == apiextensionsv1.ConditionTrue {
					return nil
				}
			}

			return errors.New("CRD has not established its API")
		}); err != nil {
			return err
		}
	}
}

func (r *Run) InstallOLM(ctx context.Context, c client.Client, catalog, csv string) error {
	if err := CreateOperatorGroup(ctx, c, "marin3r-e2e", r.InstallNamespace, r.WorkloadNamespaces); err != nil {
		return fmt.Errorf("create static OperatorGroup: %w", err)
	}

	catalogName := "marin3r-e2e-catalog"
	if r.Mode == "olm-upgrade" {
		catalogName = "marin3r-baseline"
	}

	if err := CreateCatalogSource(ctx, c, catalogName, r.InstallNamespace, catalog); err != nil {
		return fmt.Errorf("create operator CatalogSource: %w", err)
	}

	if err := CreateSubscription(ctx, c, "marin3r", r.InstallNamespace, "marin3r", "stable", catalogName, r.InstallNamespace, "Automatic"); err != nil {
		return fmt.Errorf("create operator Subscription: %w", err)
	}

	if err := awaitInstallation(ctx, "exact CSV "+csv+" and completed InstallPlan", 15*time.Minute, func(ctx context.Context) error {
		if _, err := ExactCSVSucceeded(ctx, c, r.InstallNamespace, csv); err != nil {
			return err
		}
		subscription, err := GetOLMObject(ctx, c, SubscriptionGVK, "marin3r", r.InstallNamespace)
		if err != nil {
			return err
		}
		for _, field := range []string{"currentCSV", "installedCSV"} {
			actual, _, _ := unstructured.NestedString(subscription.Object, "status", field)
			if actual != csv {
				return fmt.Errorf("subscription %s=%q, expected %q", field, actual, csv)
			}
		}
		planName, _, _ := unstructured.NestedString(subscription.Object, "status", "installPlanRef", "name")
		if planName == "" {
			return errors.New("subscription has no InstallPlan reference")
		}
		plan, err := GetOLMObject(ctx, c, InstallPlanGVK, planName, r.InstallNamespace)
		if err != nil {
			return err
		}
		phase, _, _ := unstructured.NestedString(plan.Object, "status", "phase")
		versions, _, _ := unstructured.NestedStringSlice(plan.Object, "spec", "clusterServiceVersionNames")
		if phase != "Complete" || !sets.New(versions...).Has(csv) {
			return fmt.Errorf("InstallPlan %s phase=%q CSVs=%v", planName, phase, versions)
		}

		return nil
	}); err != nil {
		return err
	}

	image := ""
	if r.Candidate != nil && csv == "marin3r.v"+r.Candidate.Version {
		image = r.Candidate.Image
	}

	return r.waitForOperator(ctx, c, image)
}

func (r *Run) waitForOperator(ctx context.Context, c client.Client, image string) error {
	for _, name := range []string{"marin3r-controller-manager", "marin3r-controller-webhook"} {
		rolloutCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		err := WaitForDeployment(rolloutCtx, c, r.InstallNamespace, name, image)

		cancel()

		if err != nil {
			return err
		}
	}

	if err := awaitInstallation(ctx, "operator watch scopes and effective selected-namespace permissions", 5*time.Minute, func(ctx context.Context) error {
		return r.operatorPermissions(ctx, c)
	}); err != nil {
		return err
	}

	return awaitInstallation(ctx, "webhook serving certificates, endpoints and admission", 5*time.Minute, func(ctx context.Context) error {
		return r.webhookServing(ctx, c)
	})
}

func (r *Run) operatorPermissions(ctx context.Context, c client.Client) error {
	cfg, err := clientcmd.BuildConfigFromFlags("", r.Kubeconfig)
	if err != nil {
		return fmt.Errorf("load impersonation client configuration: %w", err)
	}

	for _, name := range []string{"marin3r-controller-manager", "marin3r-controller-webhook"} {
		deployment := &appsv1.Deployment{}
		if err := c.Get(ctx, client.ObjectKey{Namespace: r.InstallNamespace, Name: name}, deployment); err != nil {
			return err
		}

		if r.Mode != "kustomize" {
			scope := deployment.Spec.Template.Annotations["olm.targetNamespaces"]
			actual := sets.New(strings.Split(scope, ",")...)
			expected := sets.New(r.WorkloadNamespaces...)

			if !actual.Equal(expected) {
				return fmt.Errorf("%s watches %q, expected selected namespaces %v", name, scope, r.WorkloadNamespaces)
			}

			usesScope := false

			for _, container := range deployment.Spec.Template.Spec.Containers {
				for _, variable := range container.Env {
					if variable.Name == "WATCH_NAMESPACE" && variable.ValueFrom != nil && variable.ValueFrom.FieldRef != nil && variable.ValueFrom.FieldRef.FieldPath == "metadata.annotations['olm.targetNamespaces']" {
						usesScope = true
					}
				}
			}

			if !usesScope {
				return fmt.Errorf("%s does not consume OLM's target namespace annotation", name)
			}
		}

		serviceAccount := deployment.Spec.Template.Spec.ServiceAccountName
		if serviceAccount == "" {
			return fmt.Errorf("%s has no explicit service account", name)
		}

		impersonated := rest.CopyConfig(cfg)
		impersonated.Impersonate = rest.ImpersonationConfig{UserName: "system:serviceaccount:" + r.InstallNamespace + ":" + serviceAccount,
			Groups: []string{"system:serviceaccounts", "system:serviceaccounts:" + r.InstallNamespace, "system:authenticated"}}

		identity, err := kubernetes.NewForConfig(impersonated)
		if err != nil {
			return fmt.Errorf("create %s permission client: %w", serviceAccount, err)
		}

		permissions := []authorizationv1.ResourceAttributes{
			{Group: "operator.marin3r.3scale.net", Resource: "discoveryservices", Verb: "get"},
			{Group: "operator.marin3r.3scale.net", Resource: "discoveryservices", Verb: "list"},
			{Group: "operator.marin3r.3scale.net", Resource: "discoveryservices", Verb: "watch"},
		}
		if name == "marin3r-controller-manager" {
			permissions = append(permissions,
				authorizationv1.ResourceAttributes{Group: "marin3r.3scale.net", Resource: "envoyconfigs", Verb: "get"},
				authorizationv1.ResourceAttributes{Group: "marin3r.3scale.net", Resource: "envoyconfigs", Verb: "list"},
				authorizationv1.ResourceAttributes{Group: "marin3r.3scale.net", Resource: "envoyconfigs", Subresource: "status", Verb: "patch"})
		}

		for _, namespace := range r.WorkloadNamespaces {
			for _, permission := range permissions {
				permission.Namespace = namespace

				review, err := identity.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &permission}}, metav1.CreateOptions{})
				if err != nil {
					return fmt.Errorf("review %s permissions in %s: %w", serviceAccount, namespace, err)
				}

				if !review.Status.Allowed {
					return fmt.Errorf("%s cannot %s %s/%s in %s: %s %s", serviceAccount, permission.Verb, permission.Resource, permission.Subresource, namespace, review.Status.Reason, review.Status.EvaluationError)
				}
			}
		}
	}

	return nil
}

func (r *Run) webhookCertificates(ctx context.Context, c client.Client) ([]*x509.Certificate, error) {
	deployment := &appsv1.Deployment{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: r.InstallNamespace, Name: "marin3r-controller-webhook"}, deployment); err != nil {
		return nil, err
	}

	var certificates []*x509.Certificate

	for _, volume := range deployment.Spec.Template.Spec.Volumes {
		if volume.Secret == nil {
			continue
		}

		secret := &corev1.Secret{}
		if err := c.Get(ctx, client.ObjectKey{Namespace: r.InstallNamespace, Name: volume.Secret.SecretName}, secret); err != nil {
			return nil, err
		}

		// OLM remaps these Secret keys to apiserver.crt/key in the volume;
		// Secret data retains Kubernetes' standard TLS key names.
		certName, keyName := corev1.TLSCertKey, corev1.TLSPrivateKeyKey

		if len(secret.Data[certName]) == 0 {
			continue
		}

		pair, err := tls.X509KeyPair(secret.Data[certName], secret.Data[keyName])
		if err != nil {
			return nil, fmt.Errorf("webhook Secret %s has no usable serving keypair: %w", secret.Name, err)
		}

		certificate, err := x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			return nil, fmt.Errorf("parse webhook serving certificate: %w", err)
		}

		certificates = append(certificates, certificate)
	}

	if len(certificates) == 0 {
		return nil, errors.New("webhook Deployment has no mounted serving certificate")
	}

	return certificates, nil
}

func (r *Run) webhookServing(ctx context.Context, c client.Client) error {
	certificates, err := r.webhookCertificates(ctx, c)
	if err != nil {
		return err
	}

	mutating := &admissionv1.MutatingWebhookConfigurationList{}
	if err := c.List(ctx, mutating); err != nil {
		return err
	}

	var clients []admissionv1.WebhookClientConfig

	for _, configuration := range mutating.Items {
		for _, webhook := range configuration.Webhooks {
			if webhook.ClientConfig.Service != nil && webhook.ClientConfig.Service.Namespace == r.InstallNamespace {
				clients = append(clients, webhook.ClientConfig)
			}
		}
	}

	if len(clients) == 0 {
		return errors.New("operator mutating admission registration is missing")
	}

	validating := &admissionv1.ValidatingWebhookConfigurationList{}
	if err := c.List(ctx, validating); err != nil {
		return err
	}

	validationCount := 0

	for _, configuration := range validating.Items {
		for _, webhook := range configuration.Webhooks {
			if webhook.ClientConfig.Service != nil && webhook.ClientConfig.Service.Namespace == r.InstallNamespace {
				clients = append(clients, webhook.ClientConfig)
				validationCount++
			}
		}
	}

	if validationCount == 0 {
		return errors.New("operator validating admission registration is missing")
	}

	for _, configuration := range clients {
		service := configuration.Service
		slices := &discoveryv1.EndpointSliceList{}

		if err := c.List(ctx, slices, client.InNamespace(service.Namespace), client.MatchingLabels{discoveryv1.LabelServiceName: service.Name}); err != nil {
			return err
		}

		ready := false

		for _, slice := range slices.Items {
			for _, endpoint := range slice.Endpoints {
				ready = ready || len(endpoint.Addresses) > 0 && (endpoint.Conditions.Ready == nil || *endpoint.Conditions.Ready)
			}
		}

		if !ready {
			return fmt.Errorf("webhook service %s has no ready endpoints", service.Name)
		}

		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(configuration.CABundle) {
			return fmt.Errorf("webhook service %s CA bundle has not been injected", service.Name)
		}

		valid := false

		var verifyErr error
		for _, certificate := range certificates {
			_, verifyErr = certificate.Verify(x509.VerifyOptions{Roots: roots, DNSName: service.Name + "." + service.Namespace + ".svc"})
			if verifyErr == nil {
				valid = true

				break
			}
		}

		if !valid {
			return fmt.Errorf("webhook service %s serving certificate is not trusted: %w", service.Name, verifyErr)
		}
	}
	// Match the mutator's objectSelector, but omit the mandatory node-id.
	// Its specific admission rejection proves the API server reached the
	// handler; an unlabelled Pod would silently bypass MARIN3R admission.
	for _, namespace := range r.WorkloadNamespaces {
		pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
			GenerateName: "webhook-readiness-", Namespace: namespace,
			Labels: map[string]string{"marin3r.3scale.net/status": "enabled"}},
			Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "probe", Image: "registry.k8s.io/pause:3.10"}}}}

		err := c.Create(ctx, pod, client.DryRunAll)
		if err == nil || !strings.Contains(err.Error(), "missing 'marin3r.3scale.net/node-id' annotation") {
			return fmt.Errorf("webhook admission dry-run in %s did not reach the expected handler rejection: %v", namespace, err)
		}
	}

	return nil
}

func awaitInstallation(ctx context.Context, description string, timeout time.Duration, condition func(context.Context) error) error {
	var lastErr error

	err := wait.PollUntilContextTimeout(ctx, 2*time.Second, timeout, true, func(ctx context.Context) (bool, error) {
		lastErr = condition(ctx)
		if apierrors.IsForbidden(lastErr) || apierrors.IsUnauthorized(lastErr) {
			return false, lastErr
		}

		return lastErr == nil, nil
	})
	if err != nil {
		return fmt.Errorf("wait for %s: %w (last observation: %v)", description, err, lastErr)
	}

	return nil
}
