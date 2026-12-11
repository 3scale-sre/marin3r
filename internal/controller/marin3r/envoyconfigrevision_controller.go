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

package controllers

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/3scale-sre/basereconciler/reconciler"
	envoy "github.com/3scale-sre/marin3r/api/envoy"
	envoy_resources "github.com/3scale-sre/marin3r/api/envoy/resources"
	envoy_serializer "github.com/3scale-sre/marin3r/api/envoy/serializer"
	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	xdss "github.com/3scale-sre/marin3r/internal/pkg/discoveryservice/xdss"
	"github.com/3scale-sre/marin3r/internal/pkg/discoveryservice/xdss/stats"
	envoyconfigrevision "github.com/3scale-sre/marin3r/internal/pkg/reconcilers/marin3r/envoyconfigrevision"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// EnvoyConfigRevisionReconciler reconciles a EnvoyConfigRevision object
type EnvoyConfigRevisionReconciler struct {
	*reconciler.Reconciler
	XdsCache       xdss.Cache
	APIVersion     envoy.APIVersion
	DiscoveryStats *stats.Stats
	// snapshotOwners records cleanup responsibility, not the revision currently
	// installed: an owner-selected successor inherits it before publication.
	snapshotOwners map[string]types.UID
	publicationMu  sync.Mutex
}

// Reconcile progresses EnvoyConfigRevision resources to its desired state
// +kubebuilder:rbac:groups=marin3r.3scale.net,namespace=placeholder,resources=envoyconfigrevisions,verbs=get;list;watch;update
// +kubebuilder:rbac:groups=marin3r.3scale.net,namespace=placeholder,resources=envoyconfigrevisions/status,verbs=get;update;patch
// +kubebuilder:rbac:groups="core",namespace=placeholder,resources=secrets,verbs=get;list;watch
// +kubebuilder:rbac:groups="discovery.k8s.io",namespace=placeholder,resources=endpointslices,verbs=get;list;watch
func (r *EnvoyConfigRevisionReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	ctx, logger := r.Logger(ctx, "name", req.Name, "namespace", req.Namespace)
	ecr := &marin3rv1alpha1.EnvoyConfigRevision{}

	result := r.ManageResourceLifecycle(ctx, req, ecr,
		// set finalizer
		reconciler.WithFinalizer(marin3rv1alpha1.EnvoyConfigRevisionFinalizer),
		// cleanup logic
		reconciler.WithFinalizationFunc(func(ctx context.Context, _ client.Client) error {
			ec, err := r.owningEnvoyConfig(ctx, ecr)
			if err != nil {
				return err
			}

			if err := r.cleanupRevision(ctx, ecr, ec, logger); err != nil {
				return err
			}

			logger.Info("finalized EnvoyConfigRevision resource")

			return nil
		}),
	)
	if result.ShouldReturn() {
		return result.Values()
	}

	var vt *marin3rv1alpha1.VersionTracker = nil

	ec, err := r.owningEnvoyConfig(ctx, ecr)
	if err != nil {
		return ctrl.Result{}, err
	}

	selected := isSelectedRevision(ecr, ec)

	publicationStatus := metav1.ConditionFalse
	if selected {
		publicationStatus = metav1.ConditionTrue
	}

	publicationChanged := meta.SetStatusCondition(&ecr.Status.Conditions, metav1.Condition{
		Type:               marin3rv1alpha1.RevisionPublishedCondition,
		Status:             publicationStatus,
		Reason:             "OwnerSelection",
		Message:            "Publication follows the owning EnvoyConfig selected revision identity",
		ObservedGeneration: ecr.Generation,
	})

	if !selected {
		if err := r.cleanupRevision(ctx, ecr, ec, logger); err != nil {
			return ctrl.Result{}, err
		}
	}

	if selected {
		r.publicationMu.Lock()
		defer r.publicationMu.Unlock()

		var err error
		if err := marin3rv1alpha1.ValidateEnvoyConfigRevisionSpec(ecr.Spec, ecr.Namespace); err != nil {
			return ctrl.Result{}, r.taintSelf(ctx, ecr, "FailedLoadingResources", err.Error(), logger)
		}

		resources := ecr.Spec.Resources
		if ecr.Spec.EnvoyResources != nil {
			resources, err = ecr.Spec.EnvoyResources.Resources(ecr.GetSerialization())
			if err != nil {
				return ctrl.Result{}, r.taintSelf(ctx, ecr, "FailedLoadingResources", err.Error(), logger)
			}
		}

		decoder := envoy_serializer.NewResourceUnmarshaller(envoy_serializer.JSON, r.APIVersion)

		cacheReconciler := envoyconfigrevision.NewCacheReconciler(
			r.Client, r.XdsCache, decoder, envoy_resources.NewGenerator(r.APIVersion), logger)

		vt, err = cacheReconciler.Reconcile(ctx, req.NamespacedName, resources, ecr.Spec.NodeID, ecr.Spec.Version)

		// If a type errors.StatusError is returned it means that the config in spec.resources is wrong
		// and cannot be written into the xDS cache. This is true for any error loading all types of resources
		// except for Secrets and generated Endpoints, which are dynamically loaded from the k8s API. In those cases
		// setting a permanent taint could occur for a transient failure, which is not desirable.
		if err != nil {
			switch err.(type) {
			case *errors.StatusError:
				logger.Error(err, fmt.Sprintf("%v", err))

				if err := r.taintSelf(ctx, ecr, "FailedLoadingResources", err.Error(), logger); err != nil {
					return ctrl.Result{}, err
				}
			default:
				return ctrl.Result{}, err
			}
		}

		if err == nil {
			if r.snapshotOwners == nil {
				r.snapshotOwners = make(map[string]types.UID)
			}

			r.snapshotOwners[ecr.Spec.NodeID] = ecr.UID
		}
	}

	if ok := envoyconfigrevision.IsStatusReconciled(ecr, vt, r.XdsCache, r.DiscoveryStats); !ok || publicationChanged {
		if err := r.Client.Status().Update(ctx, ecr); err != nil {
			logger.Error(err, "unable to update EnvoyConfigRevision status")
		}

		logger.Info("status updated for EnvoyConfigRevision resource")
	}

	if selected {
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}

	return ctrl.Result{}, nil
}

// owningEnvoyConfig resolves authority only from the revision's exact owner UID.
func (r *EnvoyConfigRevisionReconciler) owningEnvoyConfig(ctx context.Context, ecr *marin3rv1alpha1.EnvoyConfigRevision) (*marin3rv1alpha1.EnvoyConfig, error) {
	owner := metav1.GetControllerOf(ecr)
	if owner == nil || owner.APIVersion != marin3rv1alpha1.GroupVersion.String() || owner.Kind != "EnvoyConfig" || owner.UID == "" {
		return nil, nil
	}

	ec := &marin3rv1alpha1.EnvoyConfig{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: ecr.Namespace, Name: owner.Name}, ec); err != nil {
		if errors.IsNotFound(err) {
			return nil, nil
		}

		return nil, err
	}

	if ec.UID != owner.UID {
		return nil, nil
	}

	return ec, nil
}

func isSelectedRevision(ecr *marin3rv1alpha1.EnvoyConfigRevision, ec *marin3rv1alpha1.EnvoyConfig) bool {
	if ec == nil {
		return false
	}

	selected := ec.Status.SelectedRevision

	return ec.DeletionTimestamp == nil && ecr.DeletionTimestamp == nil &&
		ec.Spec.NodeID == ecr.Spec.NodeID && ec.GetEnvoyAPIVersion() == ecr.GetEnvoyAPIVersion() &&
		selected != nil && selected.Ref.Name == ecr.Name && selected.Ref.Namespace == ecr.Namespace &&
		selected.Ref.UID != "" && selected.Ref.UID == ecr.UID && selected.Version == ecr.Spec.Version
}

// Only the revision responsible for this process's snapshot may clear it.
// A trusted same-node/API successor inherits cleanup responsibility without
// clearing the cache: ClearSnapshot also discards existing xDS stream watches.
func (r *EnvoyConfigRevisionReconciler) cleanupRevision(ctx context.Context, ecr *marin3rv1alpha1.EnvoyConfigRevision, ec *marin3rv1alpha1.EnvoyConfig, logger logr.Logger) error {
	r.publicationMu.Lock()
	defer r.publicationMu.Unlock()

	if uid, ok := r.snapshotOwners[ecr.Spec.NodeID]; !ok || uid != ecr.UID {
		return nil
	}

	if ec != nil && ec.DeletionTimestamp == nil && ec.Spec.NodeID == ecr.Spec.NodeID &&
		ec.GetEnvoyAPIVersion() == ecr.GetEnvoyAPIVersion() {
		selected := ec.Status.SelectedRevision
		if selected != nil && selected.Ref.Namespace == ecr.Namespace && selected.Ref.Name != "" &&
			selected.Ref.UID != "" && selected.Ref.UID != ecr.UID && selected.Version != "" {
			successor := &marin3rv1alpha1.EnvoyConfigRevision{}

			err := r.Get(ctx, client.ObjectKey{Namespace: selected.Ref.Namespace, Name: selected.Ref.Name}, successor)
			if err != nil && !errors.IsNotFound(err) {
				return fmt.Errorf("resolving selected successor for snapshot handoff: %w", err)
			}

			owner := metav1.GetControllerOf(successor)
			if err == nil && owner != nil && owner.APIVersion == marin3rv1alpha1.GroupVersion.String() &&
				owner.Kind == "EnvoyConfig" && owner.Name == ec.Name && owner.UID == ec.UID &&
				isSelectedRevision(successor, ec) {
				r.snapshotOwners[ecr.Spec.NodeID] = successor.UID

				return nil
			}
		}
	}

	envoyconfigrevision.CleanupLogic(ecr, r.XdsCache, r.DiscoveryStats, logger)
	delete(r.snapshotOwners, ecr.Spec.NodeID)

	return nil
}

func (r *EnvoyConfigRevisionReconciler) EnvoyConfigEventHandler() handler.EventHandler {
	// EnqueueRequestsFromMapFunc invokes the mapping for both old and new
	// objects on update, ensuring both sides of a selection change reconcile.
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, object client.Object) []reconcile.Request {
		ec := object.(*marin3rv1alpha1.EnvoyConfig)
		if ec.Status.SelectedRevision == nil {
			return nil
		}

		return []reconcile.Request{{NamespacedName: types.NamespacedName{
			Namespace: ec.Namespace, Name: ec.Status.SelectedRevision.Ref.Name,
		}}}
	})
}

func (r *EnvoyConfigRevisionReconciler) taintSelf(ctx context.Context, ecr *marin3rv1alpha1.EnvoyConfigRevision,
	reason, msg string, logger logr.Logger) error {
	if !meta.IsStatusConditionTrue(ecr.Status.Conditions, marin3rv1alpha1.RevisionTaintedCondition) {
		patch := client.MergeFrom(ecr.DeepCopy())
		meta.SetStatusCondition(&ecr.Status.Conditions, metav1.Condition{
			Type:    marin3rv1alpha1.RevisionTaintedCondition,
			Status:  metav1.ConditionTrue,
			Reason:  reason,
			Message: msg,
		})

		ecr.Status.Tainted = ptr.To(true)

		if err := r.Client.Status().Patch(ctx, ecr, patch); err != nil {
			return err
		}

		logger.Info(fmt.Sprintf("Tainted revision: %q", msg))
	}

	return nil
}

func filterByAPIVersion(obj runtime.Object, version envoy.APIVersion) bool {
	switch o := obj.(type) {
	case *marin3rv1alpha1.EnvoyConfigRevision:
		if o.GetEnvoyAPIVersion() == version {
			return true
		}

		return false

	default:
		return true
	}
}

func filterByAPIVersionPredicate(version envoy.APIVersion,
	filter func(runtime.Object, envoy.APIVersion) bool) predicate.Predicate {
	return predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool {
			return filter(e.Object, version)
		},
		UpdateFunc: func(e event.UpdateEvent) bool {
			return filter(e.ObjectNew, version)
		},
		DeleteFunc: func(e event.DeleteEvent) bool {
			return filter(e.Object, version)
		},
	}
}

// SecretsEventHandler returns an EventHandler that generates
// reconcile requests for Secrets
func (r *EnvoyConfigRevisionReconciler) SecretsEventHandler() handler.EventHandler {
	return r.FilteredEventHandler(
		&marin3rv1alpha1.EnvoyConfigRevisionList{},
		func(event client.Object, o client.Object) bool {
			secret := event.(*corev1.Secret)
			if secret.Type != corev1.SecretTypeTLS && secret.Type != corev1.SecretTypeOpaque {
				return false
			}

			ecr := o.(*marin3rv1alpha1.EnvoyConfigRevision)
			if ecr.Namespace == secret.Namespace {
				// check if the k8s Secret is relevant for this EnvoyConfigRevision
				for _, s := range ecr.Spec.Resources {
					if s.Type == envoy.Secret {
						if (s.GenerateFromTlsSecret != nil && *s.GenerateFromTlsSecret == secret.GetName()) ||
							(s.GenerateFromOpaqueSecret != nil && s.GenerateFromOpaqueSecret.Name == secret.GetName()) {
							return true
						}
					}
				}
			}

			return false
		},
		logr.Discard(),
	)
}

// EndpointSlicesEventHandler returns an EventHandler that generates
// reconcile requests for EndpointSlices
func (r *EnvoyConfigRevisionReconciler) EndpointSlicesEventHandler() handler.EventHandler {
	return r.FilteredEventHandler(
		&marin3rv1alpha1.EnvoyConfigRevisionList{},
		func(event client.Object, o client.Object) bool {
			endpointSlice := event.(*discoveryv1.EndpointSlice)

			ecr := o.(*marin3rv1alpha1.EnvoyConfigRevision)
			if ecr.Namespace == endpointSlice.Namespace {
				// check if the k8s EndpointSlice is relevant for this EnvoyConfigRevision
				for _, r := range ecr.Spec.Resources {
					if r.Type == envoy.Endpoint && r.GenerateFromEndpointSlices != nil {
						selector, err := metav1.LabelSelectorAsSelector(r.GenerateFromEndpointSlices.Selector)
						if err != nil {
							// skip this item in case of error
							continue
						}

						// generate a reconcile request if this event is relevant for this revision
						if selector.Matches(labels.Set(endpointSlice.GetLabels())) {
							return true
						}
					}
				}
			}

			return false
		},
		logr.Discard(),
	)
}

// SetupWithManager adds the controller to the manager
func (r *EnvoyConfigRevisionReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&marin3rv1alpha1.EnvoyConfigRevision{}).
		WithEventFilter(filterByAPIVersionPredicate(r.APIVersion, filterByAPIVersion)).
		Watches(&marin3rv1alpha1.EnvoyConfig{}, r.EnvoyConfigEventHandler()).
		Watches(&corev1.Secret{}, r.SecretsEventHandler()).
		Watches(&discoveryv1.EndpointSlice{}, r.EndpointSlicesEventHandler()).
		Complete(r)
}
