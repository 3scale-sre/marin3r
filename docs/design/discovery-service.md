<!-- omit in toc -->
# Discovery Service

The discovery service is the piece of MARIN3R in charge of delivering envoy configurations to envoy proxies. It uses [aggregated discovery service](https://www.envoyproxy.io/docs/envoy/v1.16.0/api-docs/xds_protocol#aggregated-discovery-service) protocol, one of the variants of [envoy's xDS protocols](https://www.envoyproxy.io/docs/envoy/v1.16.0/api-docs/xds_protocol). The implementation of the discovery service gRPC server is based on [envoy/proxy/go-control-plane](https://github.com/envoyproxy/go-control-plane).

Two kubernetes controllers run alongside the discovery service server: the EnvoyConfig controller and the EnvoyConfigRevision controller. Toghether with the xDS server, they are the core of MARIN3R functionality.

As of today, the discovery service runs in a single pod.

- [Configuration as CRDs](#configuration-as-crds)
- [Envoy nodeIDs](#envoy-nodeids)
  - [Command line parameters](#command-line-parameters)
  - [Static config](#static-config)
- [Certificates](#certificates)

## Configuration as CRDs

The mechanism by which configurations get to the discovery service server and are then delivered to envoy proxies follows the follwing design:

- Users or other software/controllers create EnvoyConfig custom resources in the Kubernetes API. The EnvoyConfig controller watches these resources and generates owned EnvoyConfigRevision custom resources, one per version of the envoy resources contained in the EnvoyConfig custom resource (in the `spec.resources` field), up to a maximum of 10. This is effectively a list of the config versions that have been applied to a set of envoy proxies over time.

- The EnvoyConfig controller selects the **published version** in its own `status.selectedRevision`. This reference records the exact EnvoyConfigRevision name, UID and version; a revision's labels, owner reference or self-reported published status cannot select it for publication. The selection algorithm is:

    1. EnvoyConfig keeps trusted revision references in `status.revisions`, ordered by publication, with the most recently requested revision at the highest index.
    2. Revisions are versioned by hashing the resource definitions. Before adopting an existing desired revision, the controller validates its full spec against the desired configuration; a matching name or hash alone is insufficient.
    3. The highest-index eligible, non-tainted revision is selected in `status.selectedRevision`. Historical rollback candidates must match a previously tracked revision identity, including its UID.
    4. If there is no eligible revision, there is no selected revision. Conditions and revision status report observations rather than grant publication authority.

- When an EnvoyConfig resource gets updated, the hash of `spec.resources` is recalculated and a new EnvoyConfigRevision for that hash is created. If a valid EnvoyConfigRevision already exists with the desired spec, its reference in `status.revisions` moves to the highest index, triggering selection of that exact revision.

- The EnvoyConfigRevision controller watches both revisions and EnvoyConfig selection changes. It publishes only the exact revision selected by the owning EnvoyConfig, validates resource sources before loading them, and writes the resulting proto messages to the xDS server in-memory cache. The same selection is checked when reconstructing the cache after a restart and when refreshing dynamically generated Secrets or endpoints. The xDS server delivers changed cached resources to subscribed Envoy proxies.

- Selecting another revision for the same node and Envoy API replaces the cached snapshot in place, preserving existing xDS stream watches and discovery statistics. The previous revision's unselection or finalization must not clear that state, even if it runs before the successor publishes. Process-local cleanup responsibility transfers to the exact live successor UID selected by the owning EnvoyConfig; it is not proof that the successor's payload is already installed. A missing, deleting or replaced successor cannot inherit cleanup responsibility. An empty selection, owner deletion, or node/API change still clears the obsolete cache and statistics. Stale or forged revisions cannot clear state owned by another revision UID, and a restart reconstructs publication only from the owning EnvoyConfig's selection.

- EnvoyConfigRevision specs are immutable. The fail-closed validating webhook validates resource shapes and Envoy schemas on creation, then rejects changes to any spec field, including nested resource data, while ignoring JSON object key order and whitespace. Metadata, finalizers and status remain writable. Change the owning EnvoyConfig to request another revision instead of editing a revision directly. Both EnvoyConfig and EnvoyConfigRevision admission use the same resource validation policy, including the existing namespace restriction for deprecated Secret references. The loader also rejects malformed or conflicting resource sources instead of dereferencing a missing inline value.

- The xDS server gathers statistics of configuration updates accepted or rejected by Envoy clients. When all clients subscribed to a configuration reject an update, the revision is marked `RevisionTainted`. The EnvoyConfig controller rolls back by selecting the most recent eligible, non-tainted tracked revision and reports `Rollback` in `status.cacheState`. If all revisions are tainted, it clears `status.selectedRevision`, reports `RollbackFailed`, and no revision is published; the old selected snapshot is removed. A corrected EnvoyConfig can produce a new eligible revision. Partial rejection does not trigger automatic rollback.

- A tracked historical revision is only eligible for rollback if its `spec.version` is still the hash of its resources, because revision specs were mutable before the admission webhook enforced immutability. Revisions that fail this check are ignored. If the revision that should hold the desired resources already exists with different contents or another owner, the EnvoyConfig controller publishes nothing new, keeps the previously selected revision, and reports the `RevisionConflict` condition with the reason; delete the conflicting revision to recover.

The following image depicts the described process.

![Discovery service](discovery-service.svg)

## Envoy nodeIDs

When an envoy proxy connects to the xDS server it presents itself with a nodeID. This ID identifies which resources the given envoy proxy is interested in. The nodeID is configured either via command line arguments when launching envoy or via static config in envoy's config file:

### Command line parameters

```bash
▶ docker run -ti --rm envoyproxy/envoy:v1.16.0 --service-node my-proxy

```

### Static config

```yaml
node:
  id: my-proxy
static_resources: {}
```

Internally, the discovery service server stores a snapshot of the configuration per each discovered nodeID in the in-memory cache and delivers to each envoy proxy only the configuration snapshot that matches with the `nodeID` that has been sent in the DiscoveryRequest of the xDS protocol.

The in-memory cache is built by the discovery service with the process described in [this section](#config-as-crds), using the `spec.nodeID` field of the EnvoyConfig custom resource to know which config belongs to each envoy proxy.

## Certificates

The discovery service can also deliver certificates to the envoy proxies. When an envoy configuration references an envoy secret resource to be used as a certificate (the secret type must be "kubernetes.io/tls"), this needs to be specified in the EnvoyConfig custom resource as a reference to a kubernetes Secret.

For example, in the following EnvoyConfig there is a listener configured for TLS termination. The TLS config of the listener specifies that the certificate needs to be retrieved from the discovery service, referencing it by name. This name needs to match the name given to the secret in the secret reference in `spec.resources`.

```yaml
apiVersion: marin3r.3scale.net/v1alpha1
kind: EnvoyConfig
metadata:
  name: test
spec:
  nodeID: my-proxy
  serialization: yaml
  resources:
    - type: secret
      generateFromTlsSecret: my-certificate
      blueprint: tlsCertificate
    - type: listener
      value
        name: https
        address: { socket_address: { address: 0.0.0.0, port_value: 1443 }}
        filter_chains:
          - filters:
            - name: envoy.http_connection_manager
              typed_config:
                "@type": type.googleapis.com/envoy.config.filter.network.http_connection_manager.v2.HttpConnectionManager
                stat_prefix: ingress_http
                route_config:
                  name: local_route
                  virtual_hosts:
                    - name: my-proxy
                      domains: ["*"]
                      routes:
                        - match: { prefix: "/" }
                          direct_response: { status: 200, body: { inline_string: ok }}
                http_filters: [ name: envoy.router ]
            transport_socket:
              name: envoy.transport_sockets.tls
              typed_config:
                "@type": "type.googleapis.com/envoy.api.v2.auth.DownstreamTlsContext"
                common_tls_context:
                  tls_certificate_sds_secret_configs:
                    - name: my-certificate
                      sds_config: { ads: {}}
```

Using references to kubernetes Secret resources avoids having to write sensitive information like the certificate's private key directly into the EnvoyConfig custom resource. This is a standard way to manage sensitive information inside Kubernetes and allows to safely keep the EnvoyConfig custom resources under version control.

The EnvoyConfigRevision controller keeps track of changes to the Secrets that hold certificates and sends configuration updates to subscribed clients whenever a Secret changes, typically when the certificate is re-issued before expiration by the user or other controller (i.e. cert-manager).
