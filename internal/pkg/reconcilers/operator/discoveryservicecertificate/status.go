package reconcilers

import (
	"reflect"
	"time"

	operatorv1alpha1 "github.com/3scale-sre/marin3r/api/operator.marin3r/v1alpha1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
)

// IsStatusReconciled calculates the status of the resource
func IsStatusReconciled(dsc *operatorv1alpha1.DiscoveryServiceCertificate, certificateHash string,
	ready bool, notBefore, notAfter time.Time) bool {
	ok := true

	if dsc.Status.GetCertificateHash() != certificateHash {
		dsc.Status.CertificateHash = ptr.To(certificateHash)
		ok = false
	}

	if dsc.Status.IsReady() != ready {
		dsc.Status.Ready = ptr.To(ready)
		ok = false
	}

	if !reflect.DeepEqual(dsc.Status.NotBefore, &metav1.Time{Time: notBefore}) {
		dsc.Status.NotBefore = &metav1.Time{Time: notBefore}
		ok = false
	}

	if !reflect.DeepEqual(dsc.Status.NotAfter, &metav1.Time{Time: notAfter}) {
		dsc.Status.NotAfter = &metav1.Time{Time: notAfter}
		ok = false
	}

	if dsc.Status.Conditions == nil {
		dsc.Status.Conditions = []metav1.Condition{}
		ok = false
	}

	// A reconcile that reaches the status calculation found a usable secretRef.
	if meta.IsStatusConditionTrue(dsc.Status.Conditions, operatorv1alpha1.InvalidSecretRefCondition) {
		meta.SetStatusCondition(&dsc.Status.Conditions, metav1.Condition{
			Type:    operatorv1alpha1.InvalidSecretRefCondition,
			Status:  metav1.ConditionFalse,
			Reason:  "ValidSecretRef",
			Message: "spec.secretRef references the namespace of the DiscoveryServiceCertificate",
		})

		ok = false
	}

	return ok
}

// SetInvalidSecretRef records that spec.secretRef cannot be used. It returns
// true if the status changed and needs to be persisted.
func SetInvalidSecretRef(dsc *operatorv1alpha1.DiscoveryServiceCertificate, message string) bool {
	if cond := meta.FindStatusCondition(dsc.Status.Conditions, operatorv1alpha1.InvalidSecretRefCondition); cond != nil &&
		cond.Status == metav1.ConditionTrue && cond.Message == message {
		return false
	}

	meta.SetStatusCondition(&dsc.Status.Conditions, metav1.Condition{
		Type:    operatorv1alpha1.InvalidSecretRefCondition,
		Status:  metav1.ConditionTrue,
		Reason:  "SecretRefNamespaceMismatch",
		Message: message,
	})

	return true
}
