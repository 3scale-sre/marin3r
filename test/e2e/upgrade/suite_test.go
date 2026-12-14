package upgrade

import (
	"context"
	"os"
	"testing"
	"time"

	testutil "github.com/3scale-sre/marin3r/test/e2e/util"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
)

var (
	cfg       *rest.Config
	k8sClient client.Client
	run       *testutil.Run
	cleanup   testutil.FixtureCleanup
)

func TestUpgrade(t *testing.T) {
	RegisterFailHandler(Fail)

	RunSpecs(t, "olm stable to current upgrade suite")
}

var _ = BeforeSuite(func() {
	logf.SetLogger(zap.New(zap.WriteTo(GinkgoWriter), zap.UseDevMode(true)))

	suiteConfig, _ := GinkgoConfiguration()
	Expect(suiteConfig.ParallelTotal).To(Equal(1), "the upgrade lane is one serial happy path")
	var err error
	cfg, k8sClient, err = testutil.NewClient()
	Expect(err).NotTo(HaveOccurred())
	run, err = testutil.NewRun(os.Getenv("E2E_MODE"), suiteConfig.ParallelTotal)
	Expect(err).NotTo(HaveOccurred())
	Expect(run.Mode).To(Equal("olm-upgrade"))

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Minute)
	defer cancel()
	Expect(run.Setup(ctx, k8sClient)).To(Succeed())
	Expect(os.Setenv("MARIN3R_E2E_OPERATOR_IMAGE", run.Candidate.Image)).To(Succeed())
	Expect(run.WorkloadNamespaces).To(HaveLen(1))
	workloadNamespace = run.WorkloadNamespaces[0]
})

var _ = AfterEach(func() {
	if CurrentSpecReport().Failed() {
		collectDiagnostics()
	}
})

var _ = AfterSuite(func() {
	collectDiagnostics()
	if run == nil || k8sClient == nil || workloadNamespace == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	Expect(cleanup.Cleanup(ctx, k8sClient, workloadNamespace)).To(Succeed())
})

func collectDiagnostics() {
	if run == nil || cfg == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	if err := run.Diagnostics(ctx, cfg); err != nil {
		AddReportEntry("diagnostics-error", err.Error())
	}
}
