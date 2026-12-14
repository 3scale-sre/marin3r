package e2e

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// StandalonePodReady checks the exact fixture Pod, never a label-matching
// replacement or a ready Pod left behind by a different owner.
func StandalonePodReady(ctx context.Context, c client.Client, expected *corev1.Pod) error {
	pod := &corev1.Pod{}
	if err := c.Get(ctx, client.ObjectKeyFromObject(expected), pod); err != nil {
		return fmt.Errorf("get fixture Pod: %w", err)
	}

	if expected.UID == "" || pod.UID != expected.UID || len(pod.OwnerReferences) != 0 {
		return fmt.Errorf("pod %s does not have the expected standalone identity %s", pod.Name, expected.UID)
	}

	return runningPod(pod)
}

func GetPodCondition(conditions []corev1.PodCondition, conditionType corev1.PodConditionType) *corev1.PodCondition {
	for i := range conditions {
		if conditions[i].Type == conditionType {
			return &conditions[i]
		}
	}

	return nil
}
