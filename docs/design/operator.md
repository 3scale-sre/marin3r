# Operator

The operator part of MARIN3R is a group of controllers that manage the deployment and lifecycle of all the other components. It is composed by three different controllers:

* DiscoveryService controller
* DiscoveryServiceCertificate controller

## Authorization and namespace scope

The operator manages discovery-service infrastructure across the namespaces selected for the installation. Each discovery-service Pod runs with a generated service account, Role and RoleBinding in its own namespace. Selecting multiple namespaces or all namespaces for the operator does not require making those worker service accounts cluster-wide.

The operator's permissions include the permissions it delegates in those generated Roles: Kubernetes checks Role creation/update and RoleBinding creation/update against the caller's existing grants. The operator does not need unrestricted RBAC `bind` or `escalate` permissions for this delegation. Discovery-service workers read Secrets, Pods and EndpointSlices; their EnvoyConfig/EnvoyConfigRevision writes, including status, are trusted configuration-publication operations, not read-only access.

The webhook runs with a separate `controller-webhook` service account, not the operator's `controller-manager` identity. The shipped `webhook-role` and `webhook-rolebinding` grant only `get`, `list`, and `watch` on DiscoveryServices for sidecar discovery; resource validation does not require the operator's write permissions. Kustomize adds the installation name prefix to these resource names. OLM separately adds `get` access to the named serving-certificate Secret `marin3r-controller-webhook-service-cert` in the installation namespace and a ClusterRoleBinding to `system:auth-delegator`, permitting creation of TokenReviews and SubjectAccessReviews. The resource-name-restricted Secret grant does not allow reading tenant Secrets or listing/watching Secrets. These OLM-owned grants are additional to the shipped runtime role, so inspect effective bindings rather than inferring authorization solely from CSV permissions. Restrict both identities' effective bindings when narrowing namespace authorization.

There are three independent scope controls:

* **API authorization:** effective Roles/ClusterRoles and RoleBindings/ClusterRoleBindings determine what each service account can do. A ClusterRole bound through a RoleBinding grants namespaced access only in that RoleBinding's namespace; a ClusterRoleBinding grants its permissions cluster-wide.
* **Controller cache scope:** `WATCH_NAMESPACE` on both the operator and webhook Deployments selects a single namespace, a comma-separated set, or all namespaces when empty. This limits namespaced cache watches, not the credentials' authorization or direct API requests.
* **Admission matching:** the cluster-scoped MutatingWebhookConfiguration and ValidatingWebhookConfiguration determine which requests reach the webhook. Restrict their relevant entries to the managed namespace set independently of cache settings. The sidecar injector's Pod label selector alone does not restrict namespaces. Requests outside the managed set can otherwise hit missing cache entries or denied API reads and be rejected by fail-closed admission.

OLM supports `OwnNamespace`, `SingleNamespace`, `MultiNamespace`, and `AllNamespaces`. The OperatorGroup selects the managed namespaces; the OLM deployment patches set both processes' `WATCH_NAMESPACE` from `olm.targetNamespaces`. Review the delivered CSV/InstallPlan and OLM-created bindings for the resulting grants. The direct `config/default` and `config/test` Kustomize assemblies instead intentionally promote the manager and read-only webhook Roles and RoleBindings to cluster-wide authorization for local/E2E use across arbitrary namespaces. That assembly choice is separate from the OLM delivery path.

OLM may also grant both service accounts cluster-wide Namespace discovery (`get`, `list`, and `watch`), and retains installation-namespace permissions when other target namespaces are selected. Narrowing an existing OperatorGroup is not proof that previous access has been revoked: copied CSVs or cluster-wide bindings can outlive a scope change. Check effective authorization in every removed namespace and cluster-wide after reconciliation; if old grants remain, use the supported OLM uninstall/reinstallation procedure for the intended scope. Do not edit OLM-owned bindings as a durable fix, because OLM may recreate them.

A restricted direct installation must narrow the actual bindings as well as both processes' cache scope and webhook namespace matching. Preserve installation-namespace infrastructure even when that namespace is not managed: service accounts, webhook networking and TLS certificates, and the namespace-local leader-election Role/RoleBinding. Do not add the installation namespace to `WATCH_NAMESPACE` merely to make leader election work; its API client accesses the Lease independently of the managed-resource cache.

### Leader election

The operator explicitly uses client-go's Lease lock. Acquisition reads the Lease and creates it if absent; renewal updates it. The Role therefore grants only `get`, `create`, and `update` on `coordination.k8s.io/leases`, plus `create` and `patch` on core Events for election notifications. It does not grant ConfigMap locking permissions or Lease list/watch/patch/delete permissions. When release-on-cancel is enabled, client-go releases leadership by updating the Lease rather than deleting it; restricting these verbs does not change the configured shutdown/release behavior.

## DiscoveryService controller

The DiscoveryService controller watches for DiscoveryService resources. The DiscoveryService resource is a namespace scoped resource and only watches for resources in its same namespace.

The DiscoveryService controller deploys the discovery service and sets up all the requirements for sidecar injection to work in a given namespace. It is also in charge of creating the certificates required for all components.

### Certificates

When a new DiscoveryService instance is created, a PKI is created to issue all the required certificates. To generate certificates, the DiscoveryService controller creates DiscoveryServiceCertificate resources. This is a list of all the certificates that are created:

* A self signed CA certificate that will be used as the root certificate for the DiscoveryService PKI. All other certificates are signed with this CA.
* A server certificate for both the discovery service server and the mutating webhook server.
* Client certificates for the envoy clients to authenticate against the discovery service server. One client certificate is issued per namespace enabled in the `spec.enabledNamespaces` field of the DiscoveryService resource.

When certificates change they need to be reloaded by the applications that are using them. There are currently two mechanisms to reload certificates.

#### Discovery service server certificate reload

The Pod where the discovery service server run has a label with the hash of the current certificate. Whenever that hash changes a new rollout of the Deployment is triggered, causing a restart and reload of the certificate from disk. This will cause some seconds of unavailability for the xDS server while the new Pod is being started. Running envoy pods won't be affected by this, but any new Pod created with sidecar injection enabled will fail to load resources from the discovery service until the latter is available again.

#### Envoy proxy client certificate reload

The sidecar envoy proxies consume the client certificate by mounting the Secret holding the certificate into the container's filesystem. Envoy watches the path of the certificate for changes in its contents and automatically reloads the certificate because MARIN3R uses filesystem service discovery in the envoy proxy container's configuration. This configuration looks like the following:

```yaml
      name: envoy.transport_sockets.tls
      typedConfig:
        "@type": type.googleapis.com/envoy.api.v2.auth.UpstreamTlsContext
        commonTlsContext:
          tlsCertificateSdsSecretConfigs:
          - sdsConfig:
              path: "/etc/envoy/bootstrap/tls_certificate_sds_secret.yaml"
```

## DiscoveryServiceCertificate controller

This controller is responsible for creating certificates matching the spec defined in DiscoveryServiceCertificate resources. Both self-signed and ca-signed certificates are supported.

Certificates are stored as kubernetes Secrets of type `kubernetes.io/tls`.

`spec.secretRef.namespace` must be empty or equal to the DiscoveryServiceCertificate's namespace. A different namespace is never read or written; the controller reports the `InvalidSecretRef` condition and retries with backoff until the reference is corrected.

### Certificate renewal

The DiscoveryServiceCertificate controller starts trying to reissue a given certificate when the 80% of the certificate's duration has passed. Certificate renewal can be disabled setting `spec.certificateRenewalConfig.enabled: false` in the DiscoveryServiceCertificate resource.
