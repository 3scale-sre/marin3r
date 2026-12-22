<img src="docs/logos/white.svg" height="150px" alt="MARIN3R"></img>

[![Go Report Card](https://goreportcard.com/badge/github.com/3scale-sre/marin3r)](https://goreportcard.com/report/github.com/3scale-sre/marin3r)
[![codecov](https://codecov.io/gh/3scale-sre/marin3r/branch/main/graph/badge.svg)](https://codecov.io/gh/3scale-sre/marin3r)
[![test](https://github.com/3scale-sre/marin3r/actions/workflows/test.yaml/badge.svg)](https://github.com/3scale-sre/marin3r/actions/workflows/test.yaml)
[![release](https://github.com/3scale-sre/marin3r/actions/workflows/alpha-release.yaml/badge.svg)](https://github.com/3scale-sre/marin3r/actions/workflows/alpha-release.yaml)
[![license](https://badgen.net/github/license/3scale-sre/marin3r)](https://github.com/3scale-sre/marin3r/blob/master/LICENSE)

Lighweight, CRD based Envoy control plane for Kubernetes:

- Implemented as a Kubernetes Operator
- Deploy and manage an Envoy xDS server using the DiscoveryService custom resource
- Inject Envoy sidecar containers based on Pod annotations
- Deploy Envoy as a Kubernetes Deployment using the EnvoyDeployment custom resource
- Dynamic Envoy configuration using the EnvoyConfig custom resource
- Use any secret of type `kubernetes.io/tls` as a certificate source
- Syntactic validation of Envoy configurations
- Self-healing
- Controls Envoy connnection draining and graceful shutdown whenever pods are terminated

<!-- omit in toc -->

## Table of Contents

- [**Overview**](#overview)
- [**Getting started**](#getting-started)
  - [**Installation**](#installation)
    - [**Install using OLM**](#install-using-olm)
    - [**Install using kustomize**](#install-using-kustomize)
  - [**Deploy a discovery service**](#deploy-a-discovery-service)
  - [**Next steps**](#next-steps)
    - Walkthrough: [TLS offloading with Envoy sidecars](docs/walkthroughs/tls-offloading-sidecars.md)
    - Walkthrough: [Path routing using Envoy in a Kubernetes Deployment](docs/walkthroughs/path-routing-envoydeployment.md)
    - Walkthrough: [Validation of Envoy resources](docs/walkthroughs/configuration-validation.md)
    - Walkthrough: [Self-Healing](docs/walkthroughs/self-healing.md)
    - Walkthrough: [Connection draining with the shutdown manager](docs/walkthroughs/envoy-connection-draining-on-shutdown.md)
- [**Configuration**](#configuration)
  - [**API reference**](docs/api-reference/reference.asciidoc)
  - [**EnvoyConfig custom resource**](#envoyconfig-custom-resource)
  - [**Secrets**](#secrets)
  - [**Endpoint discovery from EndpointSlices**](#endpoint-discovery-from-endpointslices)
  - [**Sidecar injection configuration**](#sidecar-injection-configuration)
- **Design docs**
  - [**Discovery service**](docs/design/discovery-service.md)
  - [**Sidecar injection**](docs/design/sidecar-injection.md)
  - [**Operator**](docs/design/operator.md)
- [**Development**](docs/development/README.md)
- [**Release**](docs/release.md)
- [**Publishing to the community operator catalogs**](docs/community-catalogs.md)

## **Overview**

MARIN3R is a Kubernetes operator to manage a fleet of Envoy proxies within a Kubernetes cluster. It takes care of the deployment of the proxies and manages their configuration, feeding it to them through a discovery service using Envoy's [xDS protocol](https://www.envoyproxy.io/docs/envoy/latest/api-docs/xds_protocol). This allows for dynamic reconfiguration of the proxies without any reloads or restarts, favoring the ability to perform configuration changes in a non-disruptive way.

Users can write their Envoy configurations by making use of [Kubernetes Custom Resources](https://kubernetes.io/docs/concepts/extend-kubernetes/api-extension/custom-resources/) that the operator will watch and make available to the proxies through the discovery service. Configurations are defined making direct use of Envoy's v3 APIs so anything supported in the Envoy APIs is available in MARIN3R. See the [configuration section](#configuration) or the [API reference](docs/api-reference/reference.asciidoc) for more details.

A great way to use this project is to have your own operator generating the Envoy configurations that your platform/service requires by making use of MARIN3R APIs. This way you can just focus on developing the Envoy configurations you need and let MARIN3R take care of the rest.

## **Getting started**

### **Installation**

MARIN3R can be installed either by using [kustomize](https://kustomize.io/) or by using [Operator Lifecycle Manager (OLM)](https://github.com/operator-framework/operator-lifecycle-manager). We recommend using OLM installation whenever possible.

#### **Install using OLM**

OLM is installed by default in Openshift 4.x clusters. For any other Kubernetes flavor, check if it is already installed in your cluster. If not, you can easily do so by following the [OLM install guide](https://github.com/operator-framework/operator-lifecycle-manager/blob/master/doc/install/install.md).

Once OLM is installed in your cluster, you can proceed with the operator installation by applying the install manifests. The example deploys MARIN3R in `marin3r-system` and selects only `default` as a managed namespace through the OperatorGroup's `spec.targetNamespaces` in `examples/quickstart/olm-install.yaml`.

The CSV supports all four OLM install modes: `OwnNamespace`, `SingleNamespace`, `MultiNamespace`, and `AllNamespaces`. Select the install namespace, a different namespace, or multiple namespaces with `spec.targetNamespaces`; omit `spec.targetNamespaces` and `spec.selector` to select all namespaces. OLM derives the managed namespace set and corresponding permissions from the OperatorGroup. Both the operator and webhook Deployments read `WATCH_NAMESPACE` from the `olm.targetNamespaces` annotation. Review the OperatorGroup and the delivered InstallPlan/CSV permissions together when choosing the installation's authorization scope.

```bash
kubectl apply -f examples/quickstart/olm-install.yaml
```

Wait until you see the following Pods running:

```bash
▶ kubectl -n marin3r-system get pods | grep Running
marin3r-catalog-qsx9t                                             1/1     Running     0          103s
marin3r-controller-manager-5f97f86fc5-qbp6d                       2/2     Running     0          42s
marin3r-controller-webhook-5d4d855859-67zr6                       1/1     Running     0          42s
marin3r-controller-webhook-5d4d855859-6972h                       1/1     Running     0          42s
```

#### **Install using kustomize**

This method requires [cert-manager](https://cert-manager.io/) to be present in the cluster. The direct `config/default` installation intentionally grants cluster-wide manager permissions and watches all namespaces, as does the E2E configuration in `config/test`. These broad defaults support local development and tests that deploy discovery services into arbitrary namespaces; they are not a restricted production installation.

To install cert-manager you can execute the following command in the root directory of this repository:

```bash
make deploy-cert-manager
```

You can also refer to the [cert-manager install documentation](https://cert-manager.io/docs/installation/).

Once cert-manager is available in the cluster, you can install MARIN3R by issuing the following command:

```bash
kustomize build config/default | kubectl apply -f -
```

After a while you should see the following Pods running:

```bash
▶ kubectl -n marin3r-system get pods
NAME                                          READY   STATUS    RESTARTS   AGE
marin3r-controller-manager-6c45f7675f-cs6dq   2/2     Running   0          31s
marin3r-controller-webhook-684bf5bbfd-cp2x4   1/1     Running   0          31s
marin3r-controller-webhook-684bf5bbfd-zdvrk   1/1     Running   0          31s
```

#### **Restricting installation scope**

For a restricted installation, prefer an OLM OperatorGroup selecting only the intended managed namespaces. For a direct Kustomize installation, use an overlay that restricts the effective RoleBindings/ClusterRoleBindings to those namespaces **and** sets the same explicit `WATCH_NAMESPACE` value on both the operator and webhook Deployments. Use a single namespace or a comma-separated namespace list; an empty value means all namespaces. Merely changing `WATCH_NAMESPACE` narrows the controller caches, not Kubernetes API authorization, and merely changing a Role to a ClusterRole does not grant access without a binding.

Keep the operator's installation infrastructure separate from its managed namespaces: its service accounts, webhook Service and TLS certificates, and namespace-local leader-election Role/RoleBinding must still work in `marin3r-system` (or the chosen installation namespace), even when that namespace is not selected for application management. The generated discovery-service service account uses a Role and RoleBinding in its own namespace; it does not need cluster-wide access.

Webhook configurations are cluster-scoped and admission matching is independent of `WATCH_NAMESPACE`. Scope all relevant mutating and validating webhook entries to the managed namespaces when restricting an installation, and keep the API server's access to the webhook Service and TLS trust intact. The Pod injector's object label selector is not a namespace boundary. Otherwise requests in unmanaged namespaces can still reach a webhook whose cache or permissions cannot serve them; fail-closed admission can then block those requests. Do not exclude namespaces that require validation or sidecar injection.

See the [operator design](docs/design/operator.md#authorization-and-namespace-scope) for the separation between management, worker, and installation permissions.

### **Deploy a discovery service**

A discovery service is a Pod that users need to deploy in their namespaces to provide such namespaces with the ability to configure Envoy proxies dynamically using configurations loaded from Kubernetes Custom Resources. This Pod runs a couple of Kubernetes controllers as well as an Envoy xDS server. To deploy a discovery service users make use of the DiscoveryService custom resource that MARIN3R provides. The DiscoveryService is a namespace scoped resource, so one is required for each namespace where Envoy proxies are going to be deployed.

Continuing with our example, we are going to deploy a DiscoveryService resource in the `default` namespace of our cluster:

```bash
cat <<'EOF' | kubectl apply -f -
apiVersion: operator.marin3r.3scale.net/v1alpha1
kind: DiscoveryService
metadata:
  name: discoveryservice
  namespace: default
EOF
```

After a while you should see the discovery service Pod running:

```bash
▶ kubectl -n default get pods
NAME                                READY   STATUS    RESTARTS   AGE
marin3r-discoveryservice-676b5cd7db-xk9rt   1/1     Running   0          4s
```

### **Next steps**

After installing the operator and deploying a DiscoveryService into a namespace, you are ready to start deploying and configuring Envoy proxies within the namespace. You can review the different walkthroughs within this repo to learn more about MARIN3R and its capabilities.

- Walkthrough: [TLS offloading with Envoy sidecars](docs/walkthroughs/tls-offloading-sidecars.md)
- Walkthrough: [Path routing using Envoy in a Kubernetes Deployment](docs/walkthroughs/path-routing-envoydeployment.md)
- Walkthrough: [Validation of Envoy resources](docs/walkthroughs/configuration-validation.md)
- Walkthrough: [Self-Healing](docs/walkthroughs/self-healing.md)
- Walkthrough: [Connection draining with the shutdown manager](docs/walkthroughs/envoy-connection-draining-on-shutdown.md)
- Walkthrough: [Upgrading Envoy API from v2 to v3](docs/walkthroughs/upgrading-v2-to-v3.md)

## **Configuration**

### **API reference**

The full MARIN3R API reference can be found [here](docs/api-reference/reference.asciidoc)

### **EnvoyConfig custom resource**

MARIN3R most core functionality is to feed the Envoy configurations defined in EnvoyConfig custom resources to an Envoy discovery service. The discovery service then sends the resources contained in those configurations to the Envoy proxies that identify themselves with the same `nodeID` defined in the EnvoyConfig resource.

Commented example of an EnvoyConfig resource:

```yaml
cat <<'EOF' | kubectl apply -f -
apiVersion: marin3r.3scale.net/v1alpha1
kind: EnvoyConfig
metadata:
  # name and namespace uniquelly identify an EnvoyConfig but are
  # not relevant in any other way
  name: config
spec:
  # nodeID indicates that the resources defined in this EnvoyConfig are relevant
  # to Envoy proxies that identify themselves to the discovery service with the same
  # nodeID. The nodeID of an Envoy proxy can be specified using the "--node-id" command
  # line flag
  nodeID: proxy
  # resources is where users can write the different type of resources supported by MARIN3R
  resources:
    # type "secret" field holds references to Kubernetes Secrets. Only Secrets of type
    # "kubernetes.io/tls" can be referenced. Any certificate referenced from another Envoy
    # resource (for example a listener or a cluster) needs to be present here so marin3r
    # knows where to get the certificate from.
    - type: secret
      # generateFromTlsSecret is the name of the kubernetes Secret that holds the certificate and by which it can be
      # referenced to from other resources
      generateFromTlsSecret: certificate
      # use "tlsCertificate" to generate a secret for a tlsCertificate (https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/transport_sockets/tls/v3/common.proto#extensions-transport-sockets-tls-v3-tlscertificate)
      # use "validationContext" to generate a secret for a validationContext (https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/transport_sockets/tls/v3/common.proto#extensions-transport-sockets-tls-v3-certificatevalidationcontext)
      blueprint: tlsCertificate

    # type "endpoint" is an Envoy ClusterLoadAssignment resource type.
    # API V3 reference: https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/endpoint/v3/endpoint.proto
    - type: endpoint
      value:
        clusterName: cluster
        endpoints:
        - lbEndpoints:
          - endpoint:
              address:
                socketAddress:
                  address: 127.0.0.1
                  portValue: 8080

    # type "endpoint" supports dynamic discovery of upstream endpoints from Kubernetes EndpointSlices.
    # MARIN3R discovers endpoints matching the selector and publishes them as an Envoy ClusterLoadAssignment.
    - type: endpoint
      generateFromEndpointSlices:
        selector:
          matchLabels:
            kubernetes.io/service-name: my-service
        clusterName: my-service
        targetPort: http

    # type "cluster" is an Envoy Cluster resource type.
    # When using dynamic endpoint discovery, configure an EDS cluster matching the clusterName above.
    # API V3 reference: https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/cluster/v3/cluster.proto
    - type: cluster
      value:
        name: my-service
        type: EDS
        connectTimeout: 2s
        edsClusterConfig:
          edsConfig:
            ads: {}
            resourceApiVersion: "V3"
    # type "route" is an Envoy Route resource type.
    # API V3 reference: https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/route/v3/route.proto
    - type: route
      value:
        name: route1
        virtual_hosts:
        - name: vhost
          domains:
          - "*"
          routes:
          - match:
              prefix: "/"
            direct_response:
              status: 200

    # type "scopedRoutes" is an Envoy Scoped Route resource type.
    # API V3 reference: https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/route/v3/scoped_route.proto
    - type: scopedRoute
      value:
        name: scoped_route1
        route_configuration_name: route1
        key:
          fragments:
          - string_key: test

    # type "listener" is an Envoy Listener resource type.
    # API V3 reference: https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/listener/v3/listener.proto
    - type: listener
      value:
        name: listener1
        address:
          socketAddress:
            address: 0.0.0.0
            portValue: 8443

    # type "runtime" is an Envoy Runtime resource type.
    # API V3 reference: https://www.envoyproxy.io/docs/envoy/latest/api-v3/service/runtime/v3/rtds.proto
    - type: runtime
      value:
        name: runtime1
        layer:
          static_layer_0: value

    # type "extensionConfig" is an Envoy ExtensionConfig resource type
    # API V3 reference: https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/core/v3/extension.proto
    - type: extensionConfig
      value:
        name: http_filter1
        typed_config:
          "@type": type.googleapis.com/envoy.extensions.filters.http.router.v3.Router
          dynamic_stats: false
```

### **Secrets**

Secrets are treated in a special way by MARIN3R as they contain sensitive information. Instead of directly declaring an Envoy API secret resource in the EnvoyConfig CR, you have to reference a Kubernetes Secret, which should exists in the same namespace. MARIN3R expects this Secret to be of type `kubernetes.io/tls` and will load it into an Envoy secret resource. This way you avoid having to insert sensitive data into the EnvoyConfig resources and allows you to use your regular kubernetes Secret management workflow for sensitive data.

Other approach that can be used is to create certificates using cert-manager because cert-manager also uses `kubernetes.io/tls` Secrets to store the certificates it generates. You just need to point the references in your EnvoyConfig to the proper cert-manager generated Secret.

To use a certificate from a kubernetes Secret refer it like this from an EnvoyConfig:

```yaml
spec:
  resources:
    - type: secret
      generateFromTlsSecret: certificate
      blueprint: tlsCertificate
```

This certificate can then be referenced in an Envoy cluster/listener with the following snippet (check the kuard example):

```yaml
transport_socket:
  name: envoy.transport_sockets.tls
  typed_config:
    "@type": "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.DownstreamTlsContext"
    common_tls_context:
      tls_certificate_sds_secret_configs:
        - name: certificate
          sds_config: { ads: {}, resource_api_version: "V3" }
```

### **Endpoint discovery from EndpointSlices**

MARIN3R supports dynamic upstream endpoint discovery by watching Kubernetes [EndpointSlice](https://kubernetes.io/docs/concepts/services-networking/endpoint-slices/) resources. When configured on an `endpoint` resource with `generateFromEndpointSlices`, MARIN3R queries EndpointSlices matching a label selector within the same namespace as the `EnvoyConfig`, extracts the upstream pod/host addresses and health conditions, and publishes them to Envoy as a [`ClusterLoadAssignment`](https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/endpoint/v3/endpoint.proto) (EDS) resource.

#### **Behavior and guarantees**

- **Namespace scope**: Discovery is strictly namespace-scoped. MARIN3R lists and watches EndpointSlices exclusively in the namespace of the `EnvoyConfig` / `EnvoyConfigRevision`. Cross-namespace discovery is not supported.
- **Label selector**: The `selector` specifies a standard Kubernetes `metav1.LabelSelector` (such as `matchLabels: {kubernetes.io/service-name: <service-name>}`). At least one EndpointSlice must match the selector in the namespace; otherwise reconciliation returns an error.
- **Target port resolution**: The `targetPort` field must match the **name** (`EndpointPort.Name`) of a port defined on the discovered EndpointSlice (e.g. `http`). The port number is resolved from the first matching named port in the slice (`EndpointSlice.Ports`). An unresolvable or missing port name results in a reconciliation error.
- **Address types**: IPv4 addresses are parsed and mapped to Envoy upstream hosts. FQDN address types are currently unsupported.
- **Health condition mapping**:
  - If an endpoint has `conditions.terminating: true`, MARIN3R marks its Envoy health status as `DRAINING`.
  - If `conditions.serving` is set, it maps to `HEALTHY` (when true) or `UNHEALTHY` (when false).
  - If `serving` is unset, MARIN3R falls back to `conditions.ready` (`HEALTHY` when true, `UNHEALTHY` when false).
  - If neither is available, the health status is set to `UNKNOWN`.
- **Dynamic updates**: MARIN3R sets up an event handler watching `EndpointSlice` resources. Any creation, modification, or deletion of an EndpointSlice matching the selector for an active revision triggers a reconciliation and automatically pushes updated endpoints to connected Envoy proxies via ADS without restarting Envoy.

#### **Example**

An `EnvoyConfig` resource combining dynamic endpoint discovery with an EDS cluster:

```yaml
cat <<'EOF' | kubectl apply -f -
apiVersion: marin3r.3scale.net/v1alpha1
kind: EnvoyConfig
metadata:
  name: kuard-example
  namespace: default
spec:
  nodeID: kuard
  resources:
    # Generate Envoy ClusterLoadAssignment from Kubernetes EndpointSlices
    - type: endpoint
      generateFromEndpointSlices:
        selector:
          matchLabels:
            kubernetes.io/service-name: kuard
        clusterName: kuard
        targetPort: http

    # Envoy cluster configured with EDS pointing to the clusterLoadAssignment
    - type: cluster
      value:
        name: kuard
        type: EDS
        connect_timeout: 0.25s
        lb_policy: ROUND_ROBIN
        eds_cluster_config:
          eds_config:
            ads: {}
            resource_api_version: "V3"
EOF
```

See the [API reference](docs/api-reference/reference.asciidoc#generatefromendpointslices) for field definitions of `GenerateFromEndpointSlices`.

### **Sidecar injection configuration**

The MARIN3R mutating admission webhook will inject Envoy containers in any Pod annotated with `marin3r.3scale.net/node-id` and labelled with `marin3r.3scale.net/status=enabled`. The following annotations can be used in Pods to control the behavior of the sidecar injection:

| annotations                                               | description                                                                                                                                                                                                    | default value                                            |
| --------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------- |
| marin3r.3scale.net/node-id                                | Envoy's node-id                                                                                                                                                                                                | N/A                                                      |
| marin3r.3scale.net/cluster-id                             | Envoy's cluster-id                                                                                                                                                                                             | same as node-id                                          |
| marin3r.3scale.net/envoy-api-version                      | Envoy's API version (only v3 allowed)                                                                                                                                                                          | v3                                                       |
| marin3r.3scale.net/container-name                         | the name of the Envoy sidecar                                                                                                                                                                                  | envoy-sidecar                                            |
| marin3r.3scale.net/ports                                  | the exposed ports in the Envoy sidecar                                                                                                                                                                         | N/A                                                      |
| marin3r.3scale.net/host-port-mappings                     | Envoy sidecar ports that will be mapped to the host. This is used for local development, no recommended for production use.                                                                                    | N/A                                                      |
| marin3r.3scale.net/envoy-image                            | the Envoy image to be used in the injected sidecar container                                                                                                                                                   | envoyproxy/envoy:v1.20.0                                 |
| marin3r.3scale.net/config-volume                          | the Pod volume where the ads-configmap will be mounted                                                                                                                                                         | envoy-sidecar-bootstrap                                  |
| marin3r.3scale.net/tls-volume                             | the Pod volume where the marin3r client certificate will be mounted.                                                                                                                                           | envoy-sidecar-tls                                        |
| marin3r.3scale.net/client-certificate                     | the marin3r client certificate to use to authenticate to the marin3r control plane (marin3r uses mTLS))                                                                                                        | envoy-sidecar-client-cert                                |
| marin3r.3scale.net/envoy-extra-args                       | extra command line arguments to pass to the Envoy sidecar container                                                                                                                                            | ""                                                       |
| marin3r.3scale.net/admin.port                             | Envoy's admin port                                                                                                                                                                                             | 9901                                                     |
| marin3r.3scale.net/resources.limits.cpu                   | Envoy sidecar container resource cpu limits. See [syntax format](https://v1-17.docs.kubernetes.io/docs/reference/generated/kubernetes-api/v1.17/#quantity-resource-core) to specify the resource quantity      | N/A                                                      |
| marin3r.3scale.net/admin.port                             | Envoy's admin api port                                                                                                                                                                                         | 9901                                                     |
| marin3r.3scale.net/admin.bind-address                     | Envoy's admin api bind address                                                                                                                                                                                 | 0.0.0.0                                                  |
| marin3r.3scale.net/admin.access-log-path                  | Envoy's admin api access logs path                                                                                                                                                                             | /dev/null                                                |
| marin3r.3scale.net/resources.limits.memory                | Envoy sidecar container resource memory limits. See [syntax format](https://v1-17.docs.kubernetes.io/docs/reference/generated/kubernetes-api/v1.17/#quantity-resource-core) to specify the resource quantity   | N/A                                                      |
| marin3r.3scale.net/resources.requests.cpu                 | Envoy sidecar container resource cpu requests. See [syntax format](https://v1-17.docs.kubernetes.io/docs/reference/generated/kubernetes-api/v1.17/#quantity-resource-core) to specify the resource quantity    | N/A                                                      |
| marin3r.3scale.net/resources.requests.memory              | Envoy sidecar container resource memory requests. See [syntax format](https://v1-17.docs.kubernetes.io/docs/reference/generated/kubernetes-api/v1.17/#quantity-resource-core) to specify the resource quantity | N/A                                                      |
| marin3r.3scale.net/shutdown-manager.enabled               | Enable or disables Envoy shutdown manager for graceful shutdown of the Envoy server (true/false)                                                                                                               | false                                                    |
| marin3r.3scale.net/shutdown-manager.port                  | Envoy's shutdown manager server port                                                                                                                                                                           | 8090                                                     |
| marin3r.3scale.net/shutdown-manager.image                 | Envoy's shutdown manager image                                                                                                                                                                                 | If unset, the operator will select the appropriate image |
| marin3r.3scale.net/init-manager.image                     | Envoy's init manager image                                                                                                                                                                                     | If unset, the operator will select the appropriate image |
| marin3r.3scale.net/shutdown-manager.extra-lifecycle-hooks | Comma separated list of container names whose stop should be coordinated with the shutdown-manager. You usually would want to add containers that act as upstream clusters for the Envoy sidecar               | N/A                                                      |
| marin3r.3scale.net/shutdown-manager.drain-time            | The time in seconds that Envoy will drain connections during a shutdown or when individual listeners are being modified or removed via LDS.                                                                    | 300                                                      |
| marin3r.3scale.net/shutdown-manager.drain-strategy        | Determine behaviour of Envoy during the shutdown drain sequence https://www.envoyproxy.io/docs/envoy/latest/operations/cli#cmdoption-drain-strategy                                                            | gradual                                                  |

<!-- omit in toc -->

#### `marin3r.3scale.net/ports` syntax

The `port` syntax is a comma-separated list of `name:port[:protocol]` as in `"envoy-http:1080,envoy-https:1443"`.

<!-- omit in toc -->

#### `marin3r.3scale.net/host-port-mappings` syntax

The `host-port-mappings` syntax is a comma-separated list of `container-port-name:host-port-number` as in `"envoy-http:1080,envoy-https:1443"`.
