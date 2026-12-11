package v1alpha1

import (
	"context"
	"fmt"

	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/webhook"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

// SetupEnvoyConfigRevisionWebhookWithManager registers the validating webhook for
// the only served EnvoyConfigRevision version, v1alpha1.
func SetupEnvoyConfigRevisionWebhookWithManager(mgr ctrl.Manager) error {
	return ctrl.NewWebhookManagedBy(mgr).For(&marin3rv1alpha1.EnvoyConfigRevision{}).
		WithValidator(&EnvoyConfigRevisionCustomValidator{}).
		Complete()
}

type EnvoyConfigRevisionCustomValidator struct{}

var _ webhook.CustomValidator = &EnvoyConfigRevisionCustomValidator{}

// +kubebuilder:webhook:path=/validate-marin3r-3scale-net-v1alpha1-envoyconfigrevision,mutating=false,failurePolicy=fail,sideEffects=None,groups=marin3r.3scale.net,resources=envoyconfigrevisions,verbs=create;update,versions=v1alpha1,name=envoyconfigrevision.marin3r.3scale.net-v1alpha1,admissionReviewVersions=v1

func (validator *EnvoyConfigRevisionCustomValidator) ValidateCreate(ctx context.Context, obj runtime.Object) (admission.Warnings, error) {
	ecr, ok := obj.(*marin3rv1alpha1.EnvoyConfigRevision)
	if !ok || ecr == nil {
		return nil, fmt.Errorf("expected EnvoyConfigRevision, got %T", obj)
	}

	if err := marin3rv1alpha1.ValidateEnvoyConfigRevisionSpec(ecr.Spec, ecr.Namespace); err != nil {
		return nil, apierrors.NewInvalid(marin3rv1alpha1.GroupVersion.WithKind("EnvoyConfigRevision").GroupKind(), ecr.Name,
			field.ErrorList{field.Invalid(field.NewPath("spec"), ecr.Spec, err.Error())})
	}

	return nil, nil
}

func (validator *EnvoyConfigRevisionCustomValidator) ValidateUpdate(ctx context.Context, oldObj, newObj runtime.Object) (admission.Warnings, error) {
	oldRevision, oldOK := oldObj.(*marin3rv1alpha1.EnvoyConfigRevision)
	newRevision, newOK := newObj.(*marin3rv1alpha1.EnvoyConfigRevision)

	if !oldOK || !newOK || oldRevision == nil || newRevision == nil {
		return nil, fmt.Errorf("expected old and new EnvoyConfigRevision objects, got %T and %T", oldObj, newObj)
	}

	if !marin3rv1alpha1.EqualEnvoyConfigRevisionSpec(oldRevision.Spec, newRevision.Spec) {
		return nil, apierrors.NewInvalid(marin3rv1alpha1.GroupVersion.WithKind("EnvoyConfigRevision").GroupKind(), newRevision.Name,
			field.ErrorList{field.Forbidden(field.NewPath("spec"), "EnvoyConfigRevision specs are immutable; update the owning EnvoyConfig instead")})
	}
	// Do not revalidate unchanged legacy specs: metadata, status and finalizers
	// must remain writable even when a pre-existing revision is malformed.
	return nil, nil
}

func (validator *EnvoyConfigRevisionCustomValidator) ValidateDelete(ctx context.Context, obj runtime.Object) (admission.Warnings, error) {
	return nil, nil
}
