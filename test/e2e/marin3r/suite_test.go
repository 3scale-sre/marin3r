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

package e2e

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/3scale-sre/marin3r/api/envoy/defaults"
	operatorv1alpha1 "github.com/3scale-sre/marin3r/api/operator.marin3r/v1alpha1"
	testutil "github.com/3scale-sre/marin3r/test/e2e/util"
	"github.com/go-logr/logr"
	"github.com/goombaio/namegenerator"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
)

const (
	envoyListenerPort uint32 = 8080
	// From v1.17.0 forwards only v3 API is supported
	envoyVersionV3 string = defaults.EnvoyRelease
)

var (
	cfg           *rest.Config
	k8sClient     client.Client
	run           *testutil.Run
	nameGenerator namegenerator.Generator
	logger        logr.Logger
	ds            *operatorv1alpha1.DiscoveryService
	timeout       time.Duration = 300 * time.Second
	poll          time.Duration = 5 * time.Second
	cleanup       testutil.FixtureCleanup
)

// Every spec runs in the workload namespace exclusively assigned to this Ginkgo
// process, and must leave no test-owned roots behind for the next spec.
var _ = BeforeEach(func() {
	cleanup.Reset()
})

var _ = AfterEach(func() {
	if CurrentSpecReport().Failed() {
		collectDiagnostics(context.Background())
	}
	if run == nil || k8sClient == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	Expect(cleanup.Cleanup(ctx, k8sClient, workloadNamespace())).To(Succeed())
})

func TestAPIs(t *testing.T) {
	RegisterFailHandler(Fail)

	RunSpecs(t, "e2e test suite")
}

var _ = SynchronizedBeforeSuite(func() []byte {
	logf.SetLogger(zap.New(zap.WriteTo(GinkgoWriter), zap.UseDevMode(true)))

	var err error
	cfg, k8sClient, err = testutil.NewClient()
	Expect(err).NotTo(HaveOccurred())
	suiteConfig, _ := GinkgoConfiguration()
	run, err = testutil.NewRun(os.Getenv("E2E_MODE"), suiteConfig.ParallelTotal)
	Expect(err).NotTo(HaveOccurred())

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Minute)
	defer cancel()
	Expect(run.Setup(ctx, k8sClient)).To(Succeed())

	data, err := json.Marshal(run)
	Expect(err).NotTo(HaveOccurred())

	return data
}, func(data []byte) {
	Expect(json.Unmarshal(data, &run)).To(Succeed())
	var err error
	cfg, k8sClient, err = testutil.NewClient()
	Expect(err).NotTo(HaveOccurred())
	Expect(run.Candidate).NotTo(BeNil())
	Expect(os.Setenv("MARIN3R_E2E_OPERATOR_IMAGE", run.Candidate.Image)).To(Succeed())
	validateRunContract()

	logger = zap.New(zap.WriteTo(GinkgoWriter), zap.UseDevMode(true))
	logf.SetLogger(logger)
	nameGenerator = namegenerator.NewNameGenerator(time.Now().UTC().UnixNano())
})

var _ = SynchronizedAfterSuite(func() {}, func() {
	collectDiagnostics(context.Background())
})

func collectDiagnostics(parent context.Context) {
	if run == nil || cfg == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 2*time.Minute)
	defer cancel()

	if err := run.Diagnostics(ctx, cfg); err != nil {
		AddReportEntry("diagnostics-error", err.Error())
	}
}
