package e2e

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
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
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var _ = Describe("Envoy pods", func() {
	var testNamespace string

	BeforeEach(func() {
		// Suite setup assigns one namespace exclusively to this Ginkgo process.
		testNamespace = workloadNamespace()

		By("creating a DiscoveryService instance")
		ds = &operatorv1alpha1.DiscoveryService{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "instance",
				Namespace: testNamespace,
			},
			Spec: operatorv1alpha1.DiscoveryServiceSpec{
				Debug: ptr.To(true),
			},
		}
		err := k8sClient.Create(context.Background(), ds)
		Expect(err).ToNot(HaveOccurred())
		cleanup.add(ds)

		Eventually(func() int {
			dep := &appsv1.Deployment{}
			key := types.NamespacedName{
				Name:      "marin3r-instance",
				Namespace: testNamespace,
			}
			if err := k8sClient.Get(context.Background(), key, dep); err != nil {
				return 0
			}

			return int(dep.Status.ReadyReplicas)
		}, 600*time.Second, poll).Should(Equal(1))

	})

	Context("Envoy Pod with xDS configured", func() {
		var pod *corev1.Pod
		var ec *marin3rv1alpha1.EnvoyConfig
		var localPort int
		var nodeID string
		var stopCh chan struct{}
		var readyCh chan struct{}

		BeforeEach(func() {
			var err error
			localPort, err = freeport.GetFreePort()
			Expect(err).ToNot(HaveOccurred())

			nodeID = nameGenerator.Generate()

			By("applying an EnvoyConfig that configures the Pod with a direct response")
			key := types.NamespacedName{Name: "test-envoyconfig", Namespace: testNamespace}
			ec = testutil.GenerateEnvoyConfig(key, nodeID, envoy.APIv3,
				nil,
				nil,
				[]envoy.Resource{testutil.DirectResponseRouteV3("direct_response", "OK")},
				// Envoy listeners don't allow bind address changes
				[]envoy.Resource{testutil.HTTPListener("http", "direct_response", "router_filter", testutil.GetAddressV3("0.0.0.0", envoyListenerPort), nil)},
				[]envoy.Resource{testutil.HTTPFilterRouter("router_filter")},
				nil,
				nil,
			)

			Eventually(func() error {
				return k8sClient.Create(context.Background(), ec)
			}, timeout, poll).ShouldNot(HaveOccurred())
			cleanup.add(ec)

			By("deploying a Pod that will consume the EnvoyConfig through xDS")
			key = types.NamespacedName{Name: "test-pod", Namespace: testNamespace}
			pod = testutil.GeneratePod(key, nodeID, "v3", envoyVersionV3, "instance")

			Eventually(func() error {
				return k8sClient.Create(context.Background(), pod)
			}, timeout, poll).ShouldNot(HaveOccurred())
			cleanup.add(pod)

			selector := client.MatchingLabels{testutil.PodLabelKey: testutil.PodLabelValue}
			Eventually(func() int {
				return testutil.ReadyReplicas(k8sClient, testNamespace, selector)
			}, timeout, poll).Should(Equal(1))

			By(fmt.Sprintf("forwarding the Pod's port to localhost: %v", localPort))
			stopCh = make(chan struct{})
			readyCh = make(chan struct{})
			logger.Info(fmt.Sprintf("%v", cfg))
			go func() {
				defer GinkgoRecover()
				fw, err := testutil.NewTestPortForwarder(cfg, *pod, uint32(localPort), envoyListenerPort, GinkgoWriter, stopCh, readyCh)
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
		})

		AfterEach(func() {
			if stopCh != nil {
				close(stopCh)
			}
		})

		It("will reply with 200 ok to any request", func() {
			var resp *http.Response
			var err error

			Eventually(func() error {
				resp, err = http.Get(fmt.Sprintf("http://localhost:%v", localPort))

				return err
			}, timeout, poll).ShouldNot(HaveOccurred())

			defer resp.Body.Close()
			Expect(resp.StatusCode).To(Equal(http.StatusOK))

			scanner := bufio.NewScanner(resp.Body)
			Expect(scanner.Scan()).To(BeTrue())
			Expect(scanner.Text()).To(Equal("OK"))
		})

		It("it will rollback the config on an Envoy NACK", func() {

			By("updating the envoy resources with a listener that will fail to update")
			key := types.NamespacedName{Name: "test-envoyconfig", Namespace: testNamespace}
			patch := client.MergeFrom(ec.DeepCopy())
			ec.Spec = testutil.GenerateEnvoyConfig(key, nodeID, envoy.APIv3,
				nil,
				nil,
				[]envoy.Resource{testutil.DirectResponseRouteV3("direct_response", "OK")},
				// Envoy listeners don't allow bind address changes
				[]envoy.Resource{testutil.HTTPListener("http", "direct_response", "router_filter", testutil.GetAddressV3("0.0.0.0", 30333), nil)},
				[]envoy.Resource{testutil.HTTPFilterRouter("router_filter")},
				nil,
				nil,
			).Spec
			err := k8sClient.Patch(context.Background(), ec, patch)
			Expect(err).ToNot(HaveOccurred())

			Eventually(func() bool {
				err = k8sClient.Get(context.Background(), key, ec)

				return *ec.Status.CacheState == marin3rv1alpha1.RollbackState
			}, timeout, poll).ShouldNot(BeTrue())

			By("validating the envoy Pod still replis anything with 200 OK")
			var resp *http.Response
			Eventually(func() error {
				resp, err = http.Get(fmt.Sprintf("http://localhost:%v", localPort))

				return err
			}, timeout, poll).ShouldNot(HaveOccurred())

			defer resp.Body.Close()
			Expect(resp.StatusCode).To(Equal(http.StatusOK))

			scanner := bufio.NewScanner(resp.Body)
			Expect(scanner.Scan()).To(BeTrue())
			Expect(scanner.Text()).To(Equal("OK"))

		})

		Context("using certificates from Secrets", func() {

			It("the xDS server feeds certificates from Secrets", func() {
				var secret *corev1.Secret

				By("creating a self-signed certificate with very low validity")
				{
					var err error
					key := types.NamespacedName{Name: "self-signed-cert", Namespace: testNamespace}
					secret, err = testutil.GenerateTLSSecret(key, "localhost", "10m")
					Expect(err).ToNot(HaveOccurred())

					err = k8sClient.Create(context.Background(), secret)
					Expect(err).ToNot(HaveOccurred())
					cleanup.add(secret)
				}

				By("updating the envoy resources with an https listener")
				{
					key := types.NamespacedName{Name: "test-envoyconfig", Namespace: testNamespace}
					patch := client.MergeFrom(ec.DeepCopy())
					ec.Spec = testutil.GenerateEnvoyConfig(key, nodeID, envoy.APIv3,
						nil,
						nil,
						[]envoy.Resource{testutil.DirectResponseRouteV3("direct_response", "OK")},
						[]envoy.Resource{testutil.HTTPListener("https", "direct_response", "router_filter", testutil.GetAddressV3("0.0.0.0", envoyListenerPort), testutil.TransportSocketV3("self-signed-cert"))},
						[]envoy.Resource{testutil.HTTPFilterRouter("router_filter")},
						[]string{"self-signed-cert"},
						nil,
					).Spec
					err := k8sClient.Patch(context.Background(), ec, patch)
					Expect(err).ToNot(HaveOccurred())
				}

				By("validating the envoy Pod still replies anything with 200 OK, using the provided certificate")
				{
					var resp *http.Response
					var err error

					tlsClient := &http.Client{
						Transport: &http.Transport{
							TLSClientConfig: &tls.Config{
								RootCAs: func() *x509.CertPool {
									roots := x509.NewCertPool()
									Expect(roots.AppendCertsFromPEM(secret.Data["tls.crt"])).To(BeTrue())

									return roots
								}(),
							}}}
					Eventually(func() error {
						resp, err = tlsClient.Get(fmt.Sprintf("https://localhost:%v", localPort))

						return err
					}, timeout, poll).ShouldNot(HaveOccurred())

					defer resp.Body.Close()
					Expect(resp.StatusCode).To(Equal(http.StatusOK))

					scanner := bufio.NewScanner(resp.Body)
					Expect(scanner.Scan()).To(BeTrue())
					Expect(scanner.Text()).To(Equal("OK"))
					Expect(resp.TLS.VerifiedChains[0][0].Subject.CommonName).To(Equal("localhost"))
				}

				By("updating the Secret with a new certificate")
				{
					patch := client.MergeFrom(secret.DeepCopy())
					secret.Data = func() map[string][]byte {
						key := types.NamespacedName{Name: "self-signed-cert"}
						secret, err := testutil.GenerateTLSSecret(key, "127.0.0.1", "10m")
						Expect(err).ToNot(HaveOccurred())

						return secret.Data
					}()
					err := k8sClient.Patch(context.Background(), secret, patch)
					Expect(err).ToNot(HaveOccurred())
				}

				By("validating the envoy Pod still replis anything with 200 OK, but the certificate common name is different")
				{
					var resp *http.Response
					var err error

					tlsClient := &http.Client{
						Transport: &http.Transport{
							TLSClientConfig: &tls.Config{
								RootCAs: func() *x509.CertPool {
									roots := x509.NewCertPool()
									Expect(roots.AppendCertsFromPEM(secret.Data["tls.crt"])).To(BeTrue())

									return roots
								}(),
							}}}
					Eventually(func() string {
						resp, err = tlsClient.Get(fmt.Sprintf("https://127.0.0.1:%v", localPort))
						if err != nil {
							return ""
						}

						return resp.TLS.VerifiedChains[0][0].Subject.CommonName
					}, timeout, poll).Should(Equal("127.0.0.1"))
				}
			})

		})
	})
})
