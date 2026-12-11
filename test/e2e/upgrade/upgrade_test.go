package upgrade

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/3scale-sre/marin3r/api/envoy"
	"github.com/3scale-sre/marin3r/api/envoy/defaults"
	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	operatorv1alpha1 "github.com/3scale-sre/marin3r/api/operator.marin3r/v1alpha1"
	testutil "github.com/3scale-sre/marin3r/test/e2e/util"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/phayes/freeport"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	envoyListenerPort   uint32 = 8080
	beforeUpgrade              = "before-upgrade"
	afterUpgrade               = "after-upgrade"
	operatorDeployment         = "marin3r-controller-manager"
	webhookDeployment          = "marin3r-controller-webhook"
	discoveryDeployment        = "marin3r-instance"
)

var (
	timeout = 300 * time.Second
	poll    = 5 * time.Second

	httpClient        = &http.Client{Timeout: 10 * time.Second}
	workloadNamespace string
)

var _ = Describe("stable to current OLM upgrade", Ordered, func() {
	var (
		installationPlanBefore map[string]struct{}
		subscriptionUID        types.UID
		discoveryService       *operatorv1alpha1.DiscoveryService
		envoyConfig            *marin3rv1alpha1.EnvoyConfig
		envoyDeployment        *operatorv1alpha1.EnvoyDeployment
		nodeID                 string
	)

	It("installs the resolved stable baseline through OLM", func() {
		ctx := context.Background()
		Expect(run.InstallOLM(ctx, k8sClient, run.Baseline.Catalog, run.Baseline.CSV)).To(Succeed())
		csv := waitForCSV(ctx, run.Baseline.CSV)
		Expect(csv.GetName()).To(Equal(run.Baseline.CSV))

		subscription, err := testutil.GetOLMObject(ctx, k8sClient, testutil.SubscriptionGVK, "marin3r", run.InstallNamespace)
		Expect(err).NotTo(HaveOccurred())
		subscriptionUID = subscription.GetUID()
		Expect(subscriptionUID).NotTo(BeEmpty())

		By("recording the pre-upgrade InstallPlans")
		installationPlanBefore = installPlanNames(ctx)
		Expect(installationPlanBefore).NotTo(BeEmpty())
	})

	It("creates the pre-upgrade fixture with the stable API", func() {
		ctx := context.Background()
		nodeID = "upgrade-node"

		discoveryService = &operatorv1alpha1.DiscoveryService{
			ObjectMeta: metav1.ObjectMeta{Name: "instance", Namespace: workloadNamespace},
			Spec:       operatorv1alpha1.DiscoveryServiceSpec{},
		}
		Expect(k8sClient.Create(ctx, discoveryService)).To(Succeed())

		Expect(testutil.WaitForDeployment(ctx, k8sClient, workloadNamespace, discoveryDeployment, "")).To(Succeed())

		envoyConfig = testutil.GenerateEnvoyConfig(
			types.NamespacedName{Name: "upgrade-config", Namespace: workloadNamespace},
			nodeID, envoy.APIv3,
			nil,
			nil,
			[]envoy.Resource{testutil.DirectResponseRouteV3("direct_response", beforeUpgrade)},
			[]envoy.Resource{testutil.HTTPListener("http", "direct_response", "router_filter",
				testutil.GetAddressV3("0.0.0.0", envoyListenerPort), nil)},
			[]envoy.Resource{testutil.HTTPFilterRouter("router_filter")},
			nil,
			nil,
		)
		Expect(k8sClient.Create(ctx, envoyConfig)).To(Succeed())

		envoyDeployment = &operatorv1alpha1.EnvoyDeployment{
			ObjectMeta: metav1.ObjectMeta{Name: "envoy", Namespace: workloadNamespace},
			Spec: operatorv1alpha1.EnvoyDeploymentSpec{
				DiscoveryServiceRef: discoveryService.Name,
				EnvoyConfigRef:      envoyConfig.Name,
				Image:               new(defaults.ImageRepo + ":" + defaults.EnvoyRelease),
				InitManager:         &operatorv1alpha1.InitManager{},
			},
		}
		Expect(k8sClient.Create(ctx, envoyDeployment)).To(Succeed())

		waitForEnvoyDeploymentReady()
		expectBody(ctx, beforeUpgrade)

		Expect(discoveryService).NotTo(BeNil())
		Expect(envoyConfig).NotTo(BeNil())
		Expect(envoyDeployment).NotTo(BeNil())
	})

	It("extends the frozen catalog and lets OLM resolve the candidate", func() {
		Expect(discoveryService.UID).NotTo(BeEmpty())
		Expect(envoyConfig.UID).NotTo(BeEmpty())
		Expect(envoyDeployment.UID).NotTo(BeEmpty())
		Expect(run.UpgradeCatalog).NotTo(BeEmpty())

		ctx := context.Background()

		// The test-only catalog is the frozen published catalog plus one stable
		// channel edge to the candidate bundle. Pointing the existing
		// CatalogSource at it keeps the Subscription and lets OLM produce the
		// InstallPlan and CSV transition itself.
		catalogSource, err := testutil.GetOLMObject(ctx, k8sClient,
			testutil.CatalogSourceGVK, "marin3r-baseline", run.InstallNamespace)
		Expect(err).ToNot(HaveOccurred())

		Expect(unstructured.SetNestedField(catalogSource.Object, run.UpgradeCatalog, "spec", "image")).To(Succeed())
		unstructured.RemoveNestedField(catalogSource.Object, "spec", "address")
		unstructured.RemoveNestedField(catalogSource.Object, "spec", "secrets")
		Expect(k8sClient.Update(ctx, catalogSource)).To(Succeed())
	})

	It("converges the CSV, Subscription and deployments to the candidate", func() {
		ctx := context.Background()
		candidateCSV := waitForCSV(ctx, "marin3r.v"+run.Candidate.Version)
		Expect(testutil.CSVPhase(candidateCSV)).To(Equal("Succeeded"))

		Eventually(func() error {
			subscription, err := testutil.GetOLMObject(ctx, k8sClient, testutil.SubscriptionGVK, "marin3r", run.InstallNamespace)
			if err != nil {
				return err
			}
			if subscription.GetUID() != subscriptionUID {
				return fmt.Errorf("Subscription UID changed from %s to %s", subscriptionUID, subscription.GetUID())
			}
			for _, field := range []string{"currentCSV", "installedCSV"} {
				value, _, err := unstructured.NestedString(subscription.Object, "status", field)
				if err != nil {
					return err
				}
				if value != candidateCSV.GetName() {
					return fmt.Errorf("Subscription %s=%s, want %s", field, value, candidateCSV.GetName())
				}
			}

			return nil
		}, timeout, poll).Should(Succeed(), "the original Subscription must converge to the exact candidate CSV")

		By("asserting a new completed InstallPlan selected the candidate CSV")
		Eventually(func() bool {
			for _, plan := range installPlans(ctx) {
				if _, existed := installationPlanBefore[plan.GetName()]; existed {
					continue
				}
				names, _, _ := unstructured.NestedStringSlice(plan.Object, "spec", "clusterServiceVersionNames")
				phase, _, _ := unstructured.NestedString(plan.Object, "status", "phase")
				if contains(names, candidateCSV.GetName()) && phase == "Complete" {
					return true
				}
			}

			return false
		}, timeout, poll).Should(BeTrue(), "no completed InstallPlan introduced the exact candidate CSV")

		By("waiting for completed operator/webhook rollouts and ready candidate-image Pods")
		for _, deployment := range []string{operatorDeployment, webhookDeployment} {
			Expect(testutil.WaitForDeployment(ctx, k8sClient, run.InstallNamespace, deployment, run.Candidate.Image)).To(Succeed())
		}
	})

	It("converges the existing DiscoveryService to the candidate image", func() {
		ctx := context.Background()

		Expect(testutil.WaitForDeployment(ctx, k8sClient, workloadNamespace,
			discoveryDeployment, run.Candidate.Image)).To(Succeed())
	})

	It("preserves the application CRs and keeps serving the existing response", func() {
		ctx := context.Background()

		currentDS := &operatorv1alpha1.DiscoveryService{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "instance", Namespace: workloadNamespace}, currentDS)).To(Succeed())
		Expect(currentDS.UID).To(Equal(discoveryService.UID))

		currentEC := &marin3rv1alpha1.EnvoyConfig{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "upgrade-config", Namespace: workloadNamespace}, currentEC)).To(Succeed())
		Expect(currentEC.UID).To(Equal(envoyConfig.UID))

		currentED := &operatorv1alpha1.EnvoyDeployment{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "envoy", Namespace: workloadNamespace}, currentED)).To(Succeed())
		Expect(currentED.UID).To(Equal(envoyDeployment.UID))

		waitForEnvoyDeploymentReady()
		expectBody(ctx, beforeUpgrade)
	})

	It("delivers an updated EnvoyConfig to the existing workload", func() {
		ctx := context.Background()

		currentEC := &marin3rv1alpha1.EnvoyConfig{}
		key := types.NamespacedName{Name: "upgrade-config", Namespace: workloadNamespace}
		Expect(k8sClient.Get(ctx, key, currentEC)).To(Succeed())

		patch := client.MergeFrom(currentEC.DeepCopy())
		currentEC.Spec = testutil.GenerateEnvoyConfig(
			key, nodeID, envoy.APIv3,
			nil,
			nil,
			[]envoy.Resource{testutil.DirectResponseRouteV3("direct_response", afterUpgrade)},
			[]envoy.Resource{testutil.HTTPListener("http", "direct_response", "router_filter",
				testutil.GetAddressV3("0.0.0.0", envoyListenerPort), nil)},
			[]envoy.Resource{testutil.HTTPFilterRouter("router_filter")},
			nil,
			nil,
		).Spec
		Expect(k8sClient.Patch(ctx, currentEC, patch)).To(Succeed())

		waitForEnvoyDeploymentReady()

		// xDS delivery is asynchronous; use a fresh, bounded HTTP attempt on
		// every observation of the existing workload.
		expectBody(ctx, afterUpgrade)
	})
})

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}

func waitForCSV(ctx context.Context, name string) *unstructured.Unstructured {
	var result *unstructured.Unstructured

	Eventually(func() bool {
		csv, err := testutil.GetOLMObject(ctx, k8sClient, testutil.ClusterServiceVersionGVK, name, run.InstallNamespace)
		if err != nil || testutil.CSVPhase(csv) != "Succeeded" {
			return false
		}
		result = csv

		return true
	}, 900*time.Second, poll).Should(BeTrue(), "exact CSV %s did not reach Succeeded", name)

	return result
}

func waitForEnvoyDeploymentReady() {
	selector := client.MatchingLabels{
		"app.kubernetes.io/name":       "marin3r",
		"app.kubernetes.io/managed-by": "marin3r-operator",
		"app.kubernetes.io/component":  "envoy-deployment",
		"app.kubernetes.io/instance":   "envoy",
	}

	//nolint:contextcheck // ReadyReplicas is a context-free polling helper.
	Eventually(func() int {
		return testutil.ReadyReplicas(k8sClient, workloadNamespace, selector)
	}, 600*time.Second, poll).Should(Equal(1))
}

func envoyPod(ctx context.Context) (corev1.Pod, error) {
	selector := client.MatchingLabels{
		"app.kubernetes.io/name":       "marin3r",
		"app.kubernetes.io/managed-by": "marin3r-operator",
		"app.kubernetes.io/component":  "envoy-deployment",
		"app.kubernetes.io/instance":   "envoy",
	}

	pods := &corev1.PodList{}
	if err := k8sClient.List(ctx, pods, client.InNamespace(workloadNamespace), selector); err != nil {
		return corev1.Pod{}, err
	}

	// Rollouts may briefly leave a terminating pod next to the new one; the
	// suite guarantees a working service, not unchanged Pod UIDs.
	for i := range pods.Items {
		pod := pods.Items[i]
		if !pod.DeletionTimestamp.IsZero() {
			continue
		}

		if condition := testutil.GetPodCondition(pod.Status.Conditions, corev1.PodReady); condition != nil &&
			condition.Status == corev1.ConditionTrue {
			return pod, nil
		}
	}

	return corev1.Pod{}, errors.New("no ready Envoy pod found")
}

// Each attempt opens a fresh port-forward, since upgrade rollouts may replace
// the Pod. Both forwarding setup and the HTTP exchange honor bounded context.
func fetchBody(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	pod, err := envoyPod(ctx)
	if err != nil {
		return "", err
	}

	localPort, err := freeport.GetFreePort()
	if err != nil {
		return "", fmt.Errorf("allocating local forwarding port: %w", err)
	}

	stopCh := make(chan struct{})
	defer close(stopCh)

	readyCh := make(chan struct{})
	errCh := make(chan error, 1)

	go func() {
		forwarder, err := testutil.NewTestPortForwarder(cfg, pod,
			uint32(localPort), envoyListenerPort, GinkgoWriter, stopCh, readyCh)
		if err != nil {
			errCh <- err

			return
		}
		errCh <- forwarder.ForwardPorts()
	}()

	select {
	case <-readyCh:
	case err := <-errCh:
		return "", fmt.Errorf("opening port forward: %v", err)
	case <-ctx.Done():
		return "", fmt.Errorf("waiting for port forward: %w", ctx.Err())
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://localhost:%d", localPort), nil)
	if err != nil {
		return "", fmt.Errorf("creating workload request: %w", err)
	}

	response, err := httpClient.Do(request)
	if err != nil {
		return "", fmt.Errorf("requesting workload response: %w", err)
	}

	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("unexpected workload response status %d", response.StatusCode)
	}

	scanner := bufio.NewScanner(response.Body)
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return "", fmt.Errorf("reading workload response: %w", err)
		}

		return "", errors.New("empty workload response body")
	}

	return scanner.Text(), nil
}

func expectBody(ctx context.Context, wanted string) {
	Eventually(func() (string, error) {
		return fetchBody(ctx)
	}, timeout, poll).Should(Equal(wanted))
}

func installPlans(ctx context.Context) []unstructured.Unstructured {
	plans, err := testutil.ListOLMObjects(ctx, k8sClient, testutil.InstallPlanGVK, run.InstallNamespace)
	Expect(err).ToNot(HaveOccurred())

	return plans
}

func installPlanNames(ctx context.Context) map[string]struct{} {
	names := make(map[string]struct{})

	for _, plan := range installPlans(ctx) {
		names[plan.GetName()] = struct{}{}
	}

	return names
}
