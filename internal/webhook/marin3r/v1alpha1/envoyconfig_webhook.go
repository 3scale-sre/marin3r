/*


Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

import (
	"context"

	"github.com/3scale-sre/basereconciler/util"
	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/webhook"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

// nolint:unused
// log is for logging in this package.
var envoyconfiglog = logf.Log.WithName("envoyconfig-resource")

// SetupEnvoyConfigWebhookWithManager registers the webhook for EnvoyConfig in the manager.
func SetupEnvoyConfigWebhookWithManager(mgr ctrl.Manager) error {
	return ctrl.NewWebhookManagedBy(mgr).For(&marin3rv1alpha1.EnvoyConfig{}).
		WithValidator(&EnvoyConfigCustomValidator{}).
		Complete()
}

type EnvoyConfigCustomValidator struct{}

var _ webhook.CustomValidator = &EnvoyConfigCustomValidator{}

// +kubebuilder:webhook:path=/validate-marin3r-3scale-net-v1alpha1-envoyconfig,mutating=false,failurePolicy=fail,sideEffects=None,groups=marin3r.3scale.net,resources=envoyconfigs,verbs=create;update,versions=v1alpha1,name=envoyconfig.marin3r.3scale.net-v1alpha1,admissionReviewVersions=v1

// ValidateCreate implements webhook.Validator so a webhook will be registered for the type
func (validator *EnvoyConfigCustomValidator) ValidateCreate(ctx context.Context, obj runtime.Object) (admission.Warnings, error) {
	ec := obj.(*marin3rv1alpha1.EnvoyConfig)
	envoyconfiglog.Info("ValidateCreate", "type", "EnvoyConfig", "resource", util.ObjectKey(ec).String())

	if err := marin3rv1alpha1.ValidateEnvoyConfigSpec(ec.Spec, ec.Namespace); err != nil {
		return nil, err
	}

	return nil, nil
}

// ValidateUpdate implements webhook.Validator so a webhook will be registered for the type
func (validator *EnvoyConfigCustomValidator) ValidateUpdate(ctx context.Context, oldObj, newObj runtime.Object) (admission.Warnings, error) {
	ec := newObj.(*marin3rv1alpha1.EnvoyConfig)
	envoyconfiglog.Info("validateUpdate", "type", "EnvoyConfig", "resource", util.ObjectKey(ec).String())

	if err := marin3rv1alpha1.ValidateEnvoyConfigSpec(ec.Spec, ec.Namespace); err != nil {
		return nil, err
	}

	return nil, nil
}

// ValidateDelete implements webhook.Validator so a webhook will be registered for the type
func (validator *EnvoyConfigCustomValidator) ValidateDelete(ctx context.Context, obj runtime.Object) (admission.Warnings, error) {
	return nil, nil
}
