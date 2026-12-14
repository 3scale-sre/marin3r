package e2e

import (
	"context"

	"github.com/3scale-sre/marin3r/api/envoy"
	marin3rv1alpha1 "github.com/3scale-sre/marin3r/api/marin3r/v1alpha1"
	operatorv1alpha1 "github.com/3scale-sre/marin3r/api/operator.marin3r/v1alpha1"
	testutil "github.com/3scale-sre/marin3r/test/e2e/util"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Serial keeps the cross-namespace boundary fixtures separate from every
// process's functional fixtures, using the same installation built by setup.
var _ = Describe("OLM runtime identity namespace boundary", Serial, func() {
	It("allows selected-namespace operations and denies reads, status writes and RBAC escalation outside them", func() {
		if run.Mode != "olm-selected" {
			Skip("namespace isolation is an OLM selected-namespace contract")
		}
		ctx := context.Background()
		groups, err := testutil.ListOLMObjects(ctx, k8sClient, testutil.OperatorGroupGVK, run.InstallNamespace)
		Expect(err).NotTo(HaveOccurred())
		Expect(groups).To(HaveLen(1))
		targets, _, err := unstructured.NestedStringSlice(groups[0].Object, "spec", "targetNamespaces")
		Expect(err).NotTo(HaveOccurred())
		Expect(targets).To(ConsistOf(run.WorkloadNamespaces))
		Expect(targets).NotTo(ContainElement(run.UnselectedNamespace))

		csv, err := testutil.GetOLMObject(ctx, k8sClient, testutil.ClusterServiceVersionGVK,
			"marin3r.v"+run.Candidate.Version, run.InstallNamespace)
		Expect(err).NotTo(HaveOccurred())
		Expect(testutil.CSVPhase(csv)).To(Equal("Succeeded"))
		accounts, err := testutil.CSVDeploymentServiceAccounts(csv)
		Expect(err).NotTo(HaveOccurred())
		operatorAccount := accounts["marin3r-controller-manager"]
		webhookAccount := accounts["marin3r-controller-webhook"]
		Expect(operatorAccount).NotTo(BeEmpty())
		Expect(webhookAccount).NotTo(BeEmpty())
		Expect(operatorAccount).NotTo(Equal(webhookAccount))
		operatorClient := impersonatingClient(run.InstallNamespace, operatorAccount)
		webhookClient := impersonatingClient(run.InstallNamespace, webhookAccount)

		for _, namespace := range run.WorkloadNamespaces {
			By("exercising actual allowed get/list/status requests in " + namespace)
			assertSelectedAccess(ctx, namespace, operatorClient, webhookClient)
		}

		By("denying actual get/list/status requests in the unselected namespace")
		key := types.NamespacedName{Name: "e2e-boundary", Namespace: run.UnselectedNamespace}
		Expect(apierrors.IsForbidden(operatorClient.List(ctx, &marin3rv1alpha1.EnvoyConfigList{},
			client.InNamespace(key.Namespace)))).To(BeTrue())
		Expect(apierrors.IsForbidden(operatorClient.Get(ctx, key, &marin3rv1alpha1.EnvoyConfig{}))).To(BeTrue())
		config := &marin3rv1alpha1.EnvoyConfig{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace}}
		Expect(apierrors.IsForbidden(operatorClient.Status().Patch(ctx, config,
			client.RawPatch(types.MergePatchType, []byte(`{"status":{}}`))))).To(BeTrue())
		Expect(apierrors.IsForbidden(webhookClient.List(ctx, &operatorv1alpha1.DiscoveryServiceList{},
			client.InNamespace(key.Namespace)))).To(BeTrue())
		Expect(apierrors.IsForbidden(webhookClient.Get(ctx, key, &operatorv1alpha1.DiscoveryService{}))).To(BeTrue())

		By("denying unselected-namespace RoleBinding creation and privilege escalation")
		emptyRole := &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: "e2e-boundary-empty", Namespace: run.UnselectedNamespace}}
		Expect(k8sClient.Create(ctx, emptyRole)).To(Succeed())
		DeferCleanup(func() {
			Expect(client.IgnoreNotFound(k8sClient.Delete(context.Background(), emptyRole))).To(Succeed())
		})
		for account, impersonated := range map[string]client.Client{operatorAccount: operatorClient, webhookAccount: webhookClient} {
			for _, role := range []rbacv1.RoleRef{
				{APIGroup: rbacv1.GroupName, Kind: "Role", Name: emptyRole.Name},
				{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "cluster-admin"},
			} {
				// Binding an empty Role requires no escalation, so the first
				// request proves create itself is denied, not just bind.
				binding := &rbacv1.RoleBinding{
					ObjectMeta: metav1.ObjectMeta{Name: "e2e-boundary-" + account, Namespace: run.UnselectedNamespace},
					RoleRef:    role,
					Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Namespace: run.InstallNamespace, Name: account}},
				}
				err := impersonated.Create(ctx, binding, client.DryRunAll)
				Expect(apierrors.IsForbidden(err)).To(BeTrue(), "%s must not create/escalate an unselected RoleBinding to %s: %v", account, role.Name, err)
			}
		}
	})
})

func assertSelectedAccess(ctx context.Context, namespace string, operatorClient, webhookClient client.Client) {
	tracker := &testutil.FixtureCleanup{}
	defer func() {
		if CurrentSpecReport().Failed() {
			collectDiagnostics(ctx)
		}

		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		Expect(tracker.Cleanup(cleanupCtx, k8sClient, namespace)).To(Succeed())
	}()

	discovery := &operatorv1alpha1.DiscoveryService{
		ObjectMeta: metav1.ObjectMeta{Name: "e2e-boundary", Namespace: namespace},
	}
	Expect(k8sClient.Create(ctx, discovery)).To(Succeed())
	tracker.Add(discovery)

	config := testutil.GenerateEnvoyConfig(types.NamespacedName{Name: "e2e-boundary", Namespace: namespace},
		"e2e-boundary", envoy.APIv3, nil, nil,
		[]envoy.Resource{testutil.DirectResponseRouteV3("boundary-route", "boundary")}, nil, nil, nil, nil)
	Expect(k8sClient.Create(ctx, config)).To(Succeed())
	tracker.Add(config)

	Expect(operatorClient.List(ctx, &marin3rv1alpha1.EnvoyConfigList{}, client.InNamespace(namespace))).To(Succeed())
	Expect(operatorClient.Get(ctx, client.ObjectKeyFromObject(config), &marin3rv1alpha1.EnvoyConfig{})).To(Succeed())
	Expect(operatorClient.Status().Patch(ctx, config,
		client.RawPatch(types.MergePatchType, []byte(`{"status":{}}`)))).To(Succeed())
	Expect(webhookClient.List(ctx, &operatorv1alpha1.DiscoveryServiceList{}, client.InNamespace(namespace))).To(Succeed())
	Expect(webhookClient.Get(ctx, client.ObjectKeyFromObject(discovery), &operatorv1alpha1.DiscoveryService{})).To(Succeed())
}

func impersonatingClient(namespace, serviceAccount string) client.Client {
	config := rest.CopyConfig(cfg)
	config.Impersonate = rest.ImpersonationConfig{UserName: "system:serviceaccount:" + namespace + ":" + serviceAccount}
	impersonated, err := client.New(config, client.Options{Scheme: k8sClient.Scheme()})
	Expect(err).NotTo(HaveOccurred())

	return impersonated
}
