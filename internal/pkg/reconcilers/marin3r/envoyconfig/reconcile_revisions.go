package reconcilers

import (
	"context"
	stderrors "errors"
	"fmt"
	"time"

	"github.com/3scale-sre/marin3r/api/envoy"
	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	"github.com/3scale-sre/marin3r/api/pkg/util"
	"github.com/3scale-sre/marin3r/internal/pkg/reconcilers/marin3r/envoyconfig/filters"
	"github.com/3scale-sre/marin3r/internal/pkg/reconcilers/marin3r/envoyconfig/revisions"
	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

const (
	maxRevisions = 10
)

// ErrRevisionConflict is returned when the revision that should hold the desired
// resources already exists but has other contents or another owner.
var ErrRevisionConflict = stderrors.New("revision conflict")

// RevisionReconciler is a struct with methods to reconcile EnvoyConfig revisions
type RevisionReconciler struct {
	logger logr.Logger
	client client.Client
	scheme *runtime.Scheme
	ec     *marin3rv1alpha1.EnvoyConfig

	// This fields are only available once Reconcile()
	// has been successfully run
	desiredVersion   *string
	publishedVersion *string
	cacheState       *string
	revisionList     *marin3rv1alpha1.EnvoyConfigRevisionList
}

// NewRevisionReconciler returns a new RevisionReconciler
func NewRevisionReconciler(ctx context.Context, logger logr.Logger, client client.Client,
	s *runtime.Scheme, ec *marin3rv1alpha1.EnvoyConfig) RevisionReconciler {
	return RevisionReconciler{logger, client, s, ec, nil, nil, nil, nil}
}

// Instance returns the EnvoyConfig the reconciler has been instantiated with
func (r *RevisionReconciler) Instance() *marin3rv1alpha1.EnvoyConfig {
	return r.ec
}

// Namespace returns the Namespace of the EnvoyConfig the reconciler
// has been instantiated with
func (r *RevisionReconciler) Namespace() string {
	return r.Instance().GetNamespace()
}

// NodeID returns the nodeID of the EnvoyConfig the reconciler
// has been instantiated with
func (r *RevisionReconciler) NodeID() string {
	return r.Instance().Spec.NodeID
}

// DesiredVersion returns the version of the EnvoyConfig the reconciler
// has been instantiated with
func (r *RevisionReconciler) DesiredVersion() string {
	if r.desiredVersion == nil {
		// Store the version to avoid further computation of the same value
		r.desiredVersion = ptr.To(r.Instance().GetEnvoyResourcesVersion())
	}

	return *r.desiredVersion
}

// EnvoyAPI returns the envoy API version of the EnvoyConfig the reconciler
// has been instantiated with
func (r *RevisionReconciler) EnvoyAPI() envoy.APIVersion {
	return r.Instance().GetEnvoyAPIVersion()
}

// GetRevisionList returns the ordered list of revisions that has been
// computed by the Reconcile() function. If Reconcile() has not yet been
// invoked it will return nil.
func (r *RevisionReconciler) GetRevisionList() *marin3rv1alpha1.EnvoyConfigRevisionList {
	return r.revisionList
}

// PublishedVersion returns the version of the published revision.
// If Reconcile has not been successfully invoked it will return nil.
func (r *RevisionReconciler) PublishedVersion() string {
	return *r.publishedVersion
}

// GetCacheState returns the status of the EnvoyConfig the reconciler
// has been instantiated with. If Reconcile has not been successfully
// invoked it will return nil.
func (r *RevisionReconciler) GetCacheState() string {
	return *r.cacheState
}

// Reconcile progresses EnvoyConfig revisions to match the desired state. It does so
// by creating/updating/deleting EnvoyConfigRevision API resources.
func (r *RevisionReconciler) Reconcile(ctx context.Context) (ctrl.Result, error) {
	log := r.logger

	desired := r.newRevisionForCurrentResources()
	if err := controllerutil.SetControllerReference(r.Instance(), desired, r.scheme); err != nil {
		return ctrl.Result{}, err
	}

	current := &marin3rv1alpha1.EnvoyConfigRevision{}

	err := r.client.Get(ctx, client.ObjectKeyFromObject(desired), current)
	if errors.IsNotFound(err) {
		if err := r.client.Create(ctx, desired); err != nil {
			return ctrl.Result{}, err
		}

		return ctrl.Result{RequeueAfter: time.Millisecond}, nil
	}

	if err != nil {
		return ctrl.Result{}, err
	}
	// Legacy defaults and resource conversion are read-only normalization.
	currentSpec := current.Spec
	currentSpec.EnvoyAPI = ptr.To(current.GetEnvoyAPIVersion())

	if current.Spec.EnvoyResources != nil {
		resources, err := current.Spec.EnvoyResources.Resources(current.GetSerialization())
		if err != nil {
			return ctrl.Result{}, err
		}

		currentSpec.Resources = resources
		currentSpec.EnvoyResources = nil
		currentSpec.Serialization = nil
	}

	if !metav1.IsControlledBy(current, r.ec) || !marin3rv1alpha1.EqualEnvoyConfigRevisionSpec(currentSpec, desired.Spec) {
		return ctrl.Result{}, fmt.Errorf("%w: revision %s does not match the desired configuration and owner",
			ErrRevisionConflict, current.Name)
	}

	list, err := revisions.List(ctx, r.client, r.Namespace())
	if err != nil {
		log.Error(err, "unable to list revisions", "Phase", "BuildRevisionList")

		return ctrl.Result{}, err
	}

	// Labels and owner references are user-controlled. Only the desired contents
	// or an exact identity previously recorded in our own status may enter history.
	trusted := list.Items[:0]

	for _, ecr := range list.Items {
		if ecr.DeletionTimestamp != nil || !metav1.IsControlledBy(&ecr, r.ec) ||
			ecr.Spec.NodeID != r.NodeID() || ecr.GetEnvoyAPIVersion() != r.EnvoyAPI() {
			continue
		}

		if ecr.UID == current.UID && ecr.Name == current.Name {
			trusted = append(trusted, ecr)

			continue
		}

		for _, ref := range r.ec.Status.ConfigRevisions {
			if ref.Ref.UID != "" && ref.Ref.UID == ecr.UID && ref.Ref.Name == ecr.Name &&
				ref.Ref.Namespace == ecr.Namespace && ref.Version == ecr.Spec.Version &&
				versionMatchesContents(&ecr) {
				trusted = append(trusted, ecr)

				break
			}
		}
	}

	list.Items = trusted

	r.revisionList = revisions.SortByPublication(r.DesiredVersion(), list)
	publishedVersion, cacheState := r.getVersionToPublish()
	r.cacheState = &cacheState
	r.publishedVersion = &publishedVersion

	shouldBeDeleted := r.isRevisionRetentionReconciled(maxRevisions)
	for _, ecr := range shouldBeDeleted {
		if err := r.client.Delete(ctx, &ecr); err != nil {
			log.Error(err, "unable to delete revision", "Phase", "ApplyRevisionRetention", "Name/Namespace", client.ObjectKeyFromObject(&ecr))

			return ctrl.Result{}, err
		}

		log.Info("deleted old EnvoyConfigRevision", "Namespace/Name", client.ObjectKeyFromObject(&ecr))
	}

	log.Info(fmt.Sprintf("CacheState is %s after revision reconcile", cacheState))

	return ctrl.Result{}, nil
}

// versionMatchesContents reports whether a revision's version is the hash of its
// resources. Revision specs were mutable before the admission webhook enforced
// immutability, so a tracked identity alone does not prove the contents are the
// ones that were originally recorded.
func versionMatchesContents(ecr *marin3rv1alpha1.EnvoyConfigRevision) bool {
	resources := ecr.Spec.Resources

	if ecr.Spec.EnvoyResources != nil {
		converted, err := ecr.Spec.EnvoyResources.Resources(ecr.GetSerialization())
		if err != nil {
			return false
		}

		resources = converted
	}

	if util.Hash(resources) == ecr.Spec.Version {
		return true
	}

	// Empty resource lists are omitted on persistence, so a revision created
	// from an empty (non-nil) list is read back with a nil one.
	if len(resources) == 0 {
		return util.Hash([]marin3rv1alpha1.Resource(nil)) == ecr.Spec.Version ||
			util.Hash([]marin3rv1alpha1.Resource{}) == ecr.Spec.Version
	}

	return false
}

// getVersionToPublish takes an EnvoyConfigRevisionList and returns the version that should be
// published. It also returns the state of the cache based on the position of the revision
// with the returned version in the list of revisions.
func (r *RevisionReconciler) getVersionToPublish() (string, string) {
	var versionToPublish string

	topIdx := len(r.revisionList.Items) - 1

	// Starting from the highest index in the list and going
	// down, take the first version found that is not tainted
	for idx := topIdx; idx >= 0; idx-- {
		ecr := r.revisionList.Items[idx]
		if !meta.IsStatusConditionTrue(ecr.Status.Conditions, marin3rv1alpha1.RevisionTaintedCondition) {
			versionToPublish = ecr.Spec.Version

			break
		}
	}

	if versionToPublish == "" {
		return "", marin3rv1alpha1.RollbackFailedState
	} else if versionToPublish != r.revisionList.Items[topIdx].Spec.Version {
		return versionToPublish, marin3rv1alpha1.RollbackState
	}

	return versionToPublish, marin3rv1alpha1.InSyncState
}

// isRevisionRetentionReconciled removes items from the revisionList until the list holds the number of items
// determined by the 'retention' parameter
func (r *RevisionReconciler) isRevisionRetentionReconciled(retention int) []marin3rv1alpha1.EnvoyConfigRevision {
	toBeDeleted := []marin3rv1alpha1.EnvoyConfigRevision{}
	revisionList := &(r.GetRevisionList().Items)

	for len(*revisionList) > retention {
		index := 0
		if r.publishedVersion != nil && (*revisionList)[index].Spec.Version == *r.publishedVersion {
			index++
		}

		if index >= len(*revisionList) {
			break
		}

		toBeDeleted = append(toBeDeleted, (*revisionList)[index])
		*revisionList = append((*revisionList)[:index], (*revisionList)[index+1:]...)
	}

	return toBeDeleted
}

// newRevisionForCurrentResources generates an EnvoyConfigRevision resource for the current
// resources in the spec.EnvoyResources field of the EnvoyConfig resource
func (r *RevisionReconciler) newRevisionForCurrentResources() *marin3rv1alpha1.EnvoyConfigRevision {
	return &marin3rv1alpha1.EnvoyConfigRevision{
		ObjectMeta: metav1.ObjectMeta{
			Name:      fmt.Sprintf("%s-%s-%s", r.NodeID(), r.EnvoyAPI(), r.DesiredVersion()),
			Namespace: r.Namespace(),
			Labels: map[string]string{
				filters.NodeIDTag:   r.NodeID(),
				filters.VersionTag:  r.DesiredVersion(),
				filters.EnvoyAPITag: r.EnvoyAPI().String(),
			},
		},
		Spec: marin3rv1alpha1.EnvoyConfigRevisionSpec{
			NodeID:    r.NodeID(),
			EnvoyAPI:  ptr.To(r.EnvoyAPI()),
			Version:   r.DesiredVersion(),
			Resources: r.Instance().Spec.Resources,
		},
	}
}
