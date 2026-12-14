package e2e

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// Each Ginkgo process reuses its own namespace allocated and created by the Go
// suite setup, for either Kustomize or selected-namespace OLM installation.
const cleanupTimeout = 180 * time.Second

func validateRunContract() {
	ExpectWithOffset(1, run).NotTo(BeNil())

	suiteConfig, _ := GinkgoConfiguration()
	ExpectWithOffset(1, run.WorkloadNamespaces).To(HaveLen(suiteConfig.ParallelTotal),
		"Run must allocate one namespace per Ginkgo process")
}

// workloadNamespace returns the namespace exclusively assigned to this Ginkgo
// process. Specs in the same process run serially and reuse it.
func workloadNamespace() string {
	ExpectWithOffset(1, run).NotTo(BeNil())
	namespaces := run.WorkloadNamespaces

	index := GinkgoParallelProcess() - 1
	ExpectWithOffset(1, index).To(BeNumerically("<", len(namespaces)),
		"no workload namespace assigned to Ginkgo process %d", GinkgoParallelProcess())

	namespace := namespaces[index]
	ExpectWithOffset(1, namespace).NotTo(BeEmpty())

	return namespace
}
