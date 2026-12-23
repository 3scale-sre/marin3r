package e2e

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/3scale-sre/marin3r/api/envoy"
	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	operatorv1alpha1 "github.com/3scale-sre/marin3r/api/operator.marin3r/v1alpha1"
	testutil "github.com/3scale-sre/marin3r/test/e2e/util"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/phayes/freeport"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var _ = Describe("EnvoyDeployment", func() {
	var testNamespace string

	BeforeEach(func() {
		// Suite setup assigns one namespace exclusively to this Ginkgo process.
		testNamespace = workloadNamespace()

		By("creating a DiscoveryService instance")
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		var err error
		ds, err = cleanup.CreateDiscoveryService(ctx, k8sClient,
			types.NamespacedName{Name: "instance", Namespace: testNamespace},
			operatorv1alpha1.DiscoveryServiceSpec{Image: testutil.DiscoveryImage(), Debug: ptr.To(true)})
		Expect(err).NotTo(HaveOccurred())
	})

	Context("Using v3 API", func() {
		var localPort int
		var nodeID string
		var ec *marin3rv1alpha1.EnvoyConfig

		BeforeEach(func() {
			var err error
			localPort, err = freeport.GetFreePort()
			Expect(err).ToNot(HaveOccurred())
			nodeID = nameGenerator.Generate()
		})

		It("deploys Envoy as an EnvoyDeployment", func() {

			By("applying an EnvoyConfig that will configure the envoy Deployment through service discovery")
			key := types.NamespacedName{Name: "envoyconfig", Namespace: testNamespace}
			ec = testutil.GenerateEnvoyConfig(key, nodeID, envoy.APIv3,
				nil,
				[]envoy.Resource{testutil.ClusterWithEdsV3("nginx")},
				[]envoy.Resource{testutil.ProxyPassRouteV3("proxypass", "nginx")},
				[]envoy.Resource{testutil.HTTPListener("http", "proxypass", "router_filter", testutil.GetAddressV3("0.0.0.0", envoyListenerPort), nil)},
				[]envoy.Resource{testutil.HTTPFilterRouter("router_filter")},
				nil,
				[]testutil.EndpointDiscovery{{ClusterName: "nginx", PortName: "http", LabelKey: "kubernetes.io/service-name", LabelValue: "nginx"}},
			)
			Eventually(func() error {
				return k8sClient.Create(context.Background(), ec)
			}, timeout, poll).ShouldNot(HaveOccurred())
			cleanup.Add(ec)

			By("creating an nginx Deployment")
			key = types.NamespacedName{Name: "nginx", Namespace: testNamespace}
			dep := testutil.GenerateDeployment(key)
			err := k8sClient.Create(context.Background(), dep)
			Expect(err).ToNot(HaveOccurred())
			cleanup.Add(dep)

			selector := client.MatchingLabels{testutil.DeploymentLabelKey: testutil.DeploymentLabelValue}
			Eventually(func() error {
				return testutil.DeploymentReady(context.Background(), k8sClient, testNamespace, dep.Name, "")
			}, timeout, poll).Should(Succeed())

			nginxPodList := &corev1.PodList{}
			err = k8sClient.List(context.Background(), nginxPodList,
				[]client.ListOption{selector, client.InNamespace(testNamespace)}...)
			Expect(err).ToNot(HaveOccurred())

			By("creating a headless service pointing to the nginx Deployment")
			key = types.NamespacedName{Name: "nginx", Namespace: testNamespace}
			svc := testutil.GenerateHeadlessService(key)
			err = k8sClient.Create(context.Background(), svc)
			Expect(err).ToNot(HaveOccurred())
			cleanup.Add(svc)

			By("creating an EnvoyDeployment")
			key = types.NamespacedName{Name: "envoy", Namespace: testNamespace}
			edep := &operatorv1alpha1.EnvoyDeployment{
				ObjectMeta: metav1.ObjectMeta{
					Name:      key.Name,
					Namespace: key.Namespace,
				},
				Spec: operatorv1alpha1.EnvoyDeploymentSpec{
					DiscoveryServiceRef: ds.GetName(),
					EnvoyConfigRef:      ec.GetName(),
					Image:               ptr.To(testutil.EnvoyImage(envoyVersionV3)),
					InitManager:         &operatorv1alpha1.InitManager{Image: ptr.To(testutil.HelperImage())},
				},
			}

			Eventually(func() error {
				return k8sClient.Create(context.Background(), edep)
			}, timeout, poll).ShouldNot(HaveOccurred())
			cleanup.Add(edep)

			selector = client.MatchingLabels{
				"app.kubernetes.io/name":       "marin3r",
				"app.kubernetes.io/managed-by": "marin3r-operator",
				"app.kubernetes.io/component":  "envoy-deployment",
				"app.kubernetes.io/instance":   "envoy",
			}
			Eventually(func() error {
				return testutil.DeploymentReady(context.Background(), k8sClient, testNamespace, "marin3r-envoydeployment-"+edep.Name, "")
			}, timeout, poll).Should(Succeed())

			By("getting the Envoy Pod")
			podList := &corev1.PodList{}
			Eventually(func() int {
				err = k8sClient.List(context.Background(), podList,
					[]client.ListOption{selector, client.InNamespace(testNamespace)}...)
				Expect(err).ToNot(HaveOccurred())

				return len(podList.Items)
			}, timeout, poll).Should(Equal(1))

			By(fmt.Sprintf("forwarding the Pod's port to localhost: %v", localPort))
			stopCh := make(chan struct{})
			readyCh := make(chan struct{})
			defer close(stopCh)
			go func() {
				defer GinkgoRecover()
				fw, err := testutil.NewTestPortForwarder(cfg, podList.Items[0], uint32(localPort), envoyListenerPort, GinkgoWriter, stopCh, readyCh)
				Expect(err).ToNot(HaveOccurred())
				err = fw.ForwardPorts()
				Expect(err).ToNot(HaveOccurred())
			}()

			ticker := time.NewTimer(10 * time.Second)
			select {
			case <-ticker.C:
				Fail("timed out while waiting for port forward")
			case <-readyCh:
				ticker.Stop()

				break
			}

			By("doing a request against envoy Deployment, that should be forwarded to the nginx Pod")
			var resp *http.Response
			Eventually(func() error {
				resp, err = http.Get(fmt.Sprintf("http://localhost:%v/test", localPort))

				return err
			}, timeout, poll).ShouldNot(HaveOccurred())

			defer resp.Body.Close()
			Expect(resp.StatusCode).To(Equal(http.StatusOK))

			scanner := bufio.NewScanner(resp.Body)
			Expect(scanner.Scan()).To(BeTrue())
			Expect(scanner.Scan()).To(BeTrue())
			Expect(scanner.Text()).To(Equal("Server name: " + nginxPodList.Items[0].GetName()))
		})
	})
})
