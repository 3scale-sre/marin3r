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
	Expect(run.CreateNamespaces(ctx, k8sClient)).To(Succeed())
	run.Baseline, err = run.ResolveBaseline(ctx)
	Expect(err).NotTo(HaveOccurred())
	run.Candidate, err = run.BuildCandidate(ctx, run.Baseline.CandidateVersion, true)
	Expect(err).NotTo(HaveOccurred())
	Expect(os.Setenv("MARIN3R_E2E_OPERATOR_IMAGE", run.Candidate.Image)).To(Succeed())
	run.UpgradeCatalog = run.Registry + "/marin3r-" + run.ID + "-upgrade-catalog:v" + run.Candidate.Version
	Expect(run.BuildCatalog(ctx, run.UpgradeCatalog, run.Baseline, run.Candidate)).To(Succeed())
	Expect(run.WriteJSON("run.json", run)).To(Succeed())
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
