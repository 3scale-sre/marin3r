package e2e

import (
	"context"
	"fmt"

	testutil "github.com/3scale-sre/marin3r/test/e2e/util"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	operatorv1alpha1 "github.com/3scale-sre/marin3r/api/operator.marin3r/v1alpha1"
)

var _ = Describe("DiscoveryService intall and lifecycle", func() {
	var testNamespace string
	var ds *operatorv1alpha1.DiscoveryService

	BeforeEach(func() {
		testNamespace = workloadNamespace()
		By("creating a DiscoveryService instance and waiting for its completed rollout")
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		var err error
		ds, err = cleanup.CreateDiscoveryService(ctx, k8sClient,
			types.NamespacedName{Name: "instance", Namespace: testNamespace},
			operatorv1alpha1.DiscoveryServiceSpec{Image: testutil.DiscoveryImage()})
		Expect(err).NotTo(HaveOccurred())
	})

	Context("DiscoveryService installation and lifecycle", func() {
		var deployment *appsv1.Deployment

		BeforeEach(func() {
			deployment = &appsv1.Deployment{}
			Expect(k8sClient.Get(context.Background(), types.NamespacedName{
				Name: ds.OwnedObjectName(), Namespace: testNamespace,
			}, deployment)).To(Succeed())
		})

		It("triggers a rollout on certificate change", func() {
			By("deleting the Secret that holds the current certificate to force recreation")
			serverCert := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      ds.GetServerCertificateOptions().SecretName,
					Namespace: testNamespace,
				},
			}
			generation := deployment.Generation
			Expect(k8sClient.Delete(context.Background(), serverCert)).To(Succeed())

			By("waiting for a new Deployment generation and its completed rollout")
			Eventually(func() error {
				if err := k8sClient.Get(context.Background(), client.ObjectKeyFromObject(deployment), deployment); err != nil {
					return err
				}
				if deployment.Generation <= generation {
					return fmt.Errorf("Deployment generation %d has not advanced past %d", deployment.Generation, generation)
				}

				return testutil.DeploymentReady(context.Background(), k8sClient, testNamespace, deployment.Name, "")
			}, timeout, poll).Should(Succeed())
		})

		It("reconciles the discovery service deployment", func() {
			generation := deployment.Generation
			patch := client.MergeFrom(ds.DeepCopy())
			ds.Spec.Debug = ptr.To(true)
			Expect(k8sClient.Patch(context.Background(), ds, patch)).To(Succeed())

			By("waiting for a new Deployment generation and its completed rollout")
			Eventually(func() error {
				if err := k8sClient.Get(context.Background(), client.ObjectKeyFromObject(deployment), deployment); err != nil {
					return err
				}
				if deployment.Generation <= generation {
					return fmt.Errorf("Deployment generation %d has not advanced past %d", deployment.Generation, generation)
				}

				return testutil.DeploymentReady(context.Background(), k8sClient, testNamespace, deployment.Name, "")
			}, timeout, poll).Should(Succeed())
		})
	})
})
