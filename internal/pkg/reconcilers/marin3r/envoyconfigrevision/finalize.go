package reconcilers

import (
	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	xdss "github.com/3scale-sre/marin3r/internal/pkg/discoveryservice/xdss"
	"github.com/3scale-sre/marin3r/internal/pkg/discoveryservice/xdss/stats"
	"github.com/go-logr/logr"
)

// CleanupLogic clears a snapshot after the controller verifies its installed UID.
func CleanupLogic(ecr *marin3rv1alpha1.EnvoyConfigRevision, xdssCache xdss.Cache, discoveryStats *stats.Stats, log logr.Logger) {
	discoveryStats.DeleteKeysByFilter(ecr.Spec.NodeID)
	xdssCache.ClearSnapshot(ecr.Spec.NodeID)
	log.Info("Successfully cleared xDS server cache", "XDSS", string(ecr.GetEnvoyAPIVersion()), "NodeID", ecr.Spec.NodeID)
}
