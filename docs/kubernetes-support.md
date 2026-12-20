# Kubernetes support architecture

## Goal

Aven supports Docker hosts and Kubernetes clusters as parallel runtime types. Docker remains the default and fully schedulable path. Kubernetes clusters can run Aven workloads and manage native Kubernetes resources. Features that a cluster cannot provide yet are rejected or reported as unavailable, as listed in the checkpoint below.

“Full support” has two parts:

1. Every existing Aven feature that affects workloads, node placement, traffic, storage, operations, or observability works on a Kubernetes target. A feature must be implemented, or be reported as unavailable with a concrete cluster requirement; silently dropping configuration is not acceptable.
2. Kubernetes users can manage Kubernetes-native resources from Aven, including manifests, Helm releases, and custom resources, while Aven provides ownership, access control, change previews, reconciliation, events, and logs.

The Aven control plane may also be installed on Kubernetes. This is an additional install profile, not a requirement for Kubernetes workload support and not a change to the existing Docker installer.

## Current implementation checkpoint

The control-plane foundation adds a Kubernetes runtime agent, authenticated cluster enrollment, runtime and capability reporting, ownership-checked server-side apply/delete for YAML/JSON resources, CRD discovery after apply, a multi-architecture controller image, and a Helm chart to install the agent. It also supports persistent Kubernetes manifest stacks: encrypted desired manifests, ownership-scoped prune, status reporting, reconnect recovery, periodic reconciliation, and a dashboard editor with a server-side dry-run preview and prune list. The workload implementation now has an internal Kubernetes driver for Deployment/Job creation, PVC-backed mounts, registry pull secrets, health checks, status, logs, one-shot pre-deploy/cron Jobs, Metrics API reads, and interactive/non-interactive exec into owned running app Pods. Logical database backups and restores, including PostgreSQL/MySQL PITR helper actions, stream through short-lived Aven Jobs using the database Service and owned PVCs. Storage drivers using `ReadWriteOncePod` cannot mount a second helper Pod while the database Pod is active, so WAL collection needs a compatible access mode. Aven volume archives, restores, and used-space measurements run through short-lived PVC helper Jobs; the helper image is configurable with the chart's `volumeHelperImage`. New PVCs default to the cluster StorageClass and `ReadWriteOnce`, and can select a StorageClass and access mode. Templates and environment sync preserve these settings. `ReadOnlyMany` workloads are mounted read-only and database data volumes reject that mode. Existing claims cannot change class or access mode; their requested capacity never shrinks when the Aven limit is lowered. The controller reports each StorageClass with its provisioner, whether it is the cluster default, whether it allows volume expansion, and whether a VolumeSnapshotClass exists for its provisioner. It also reports whether the class's provisioner is known to support `ReadWriteMany` (`supported`, `unsupported` or `unknown`), because Kubernetes has no API for a provisioner's access modes. The node list shows this, and the node API returns it as `storage_classes`. Creating a `ReadWriteMany` volume on a class known not to support it returns `409`. Raising the size limit of a deployed volume whose StorageClass does not allow expansion is rejected, and the controller refuses to grow such a PVC with an error that names the class. A volume's backup method can be set to `snapshot` when its StorageClass has a VolumeSnapshotClass. Each backup is then a VolumeSnapshot in the cluster, created with the class matching the PVC's provisioner, and it is restored through a temporary PVC provisioned from the snapshot and copied in with the same staged restore. Snapshot backups stay in the cluster, so they are lost with it; the default `archive` method keeps a copy on the Aven server. Restore waits for Aven-managed Pods to stop and refuses to modify a PVC still mounted by any active Pod. A restore extracts the archive into a staging directory on the same volume and swaps it in only after it extracted completely, so a failed restore keeps the previous data; the volume needs free space for the archive while it restores. Docker volumes restore the same way. File-level backups taken while a workload is writing are not guaranteed application-consistent. Metrics Server is required for Kubernetes workload and cluster CPU/memory usage. Pod network counters come from the kubelet Summary API and need the chart's `rbac.kubeletStats=true`. Like Docker nodes, clusters do not report per-workload disk I/O. Source builds for a Kubernetes placement run on the cluster's own rootless BuildKit when the chart is installed with `builds.enabled=true`, and on the Aven server's Docker engine otherwise. Both push to a selected project registry, and Kubernetes pulls the image using a generated image pull Secret. The chart provides Aven-managed Caddy ingress Pods and a LoadBalancer Service for public HTTP(S), including Aven route configuration for domains, TLS, path rules, redirects, basic auth, domain checks, and access logs. It also supports Aven TCP proxies through an optional dedicated LoadBalancer Service, with route ports reconciled from persisted desired state and client allowlists enforced by the TCP Pods. Clusters installed with `workloads.enabled=true` (the chart default) advertise the `aven.workloads` capability and accept Aven services, databases, cron jobs, and functions; set it to `false` to register a cluster only for manifests, stacks, and Helm releases. Docker remains the default runtime. The control plane itself can also run on Kubernetes with the `aven-server` chart, in a mode without a local Docker engine (see [Install the control plane on Kubernetes](#install-the-control-plane-on-kubernetes)).

These features need extra cluster setup or behave differently on a cluster. Without the setup, they are rejected or reported instead of being dropped:

| Feature | Behavior on a Kubernetes cluster |
| --- | --- |
| Multi-node placement | A service can place replicas on a cluster and on other nodes when every node with replicas joined the node mesh, which keeps one private name for all of them. Otherwise the API and deploy queue reject the placement. Other nodes pull the build image from the project's build registry. |
| Private networking across nodes | A cluster joins the node mesh when its agent chart is installed with `mesh.enabled=true` and `mesh.address`, a private IP and port where the other nodes reach the chart's mesh Service. Without it, private DNS names work inside one cluster only, and deploy logs warn when an environment has services on both sides. |
| Database HA | A cluster can hold HA members when it joined the node mesh, because members replicate by their private names. A cluster outside the mesh is left out of the member candidates, and converting a database on it reports a blocking problem. |
| Sandboxes | Sandboxes run as workloads on a cluster. An isolated sandbox gets a NetworkPolicy that allows egress only to public addresses and the Aven private DNS, which needs a CNI that enforces NetworkPolicy. Forks and checkpoints need `builds.enabled=true`: the controller archives the sandbox's filesystem through exec and BuildKit pushes it as an image to the project's build registry, where the snapshot stays after the sandbox or checkpoint is deleted. The archive is staged on the controller's data volume. |
| Per-domain IPv6 pools | With the agent chart's `ingress.domainIPv6.enabled=true`, a cluster node accepts an `ipv6_pool`. Each domain's address gets its own LoadBalancer Service that requests it with `loadBalancerIP` and forwards to the ingress Pods, so the load balancer must assign requested IPv6 addresses (MetalLB, kube-vip). Without the option, setting `ipv6_pool` on a cluster is rejected and public addresses come from the ingress LoadBalancer Service. |
| Network logs | DNS queries that workloads send through Aven's private DNS are recorded with their service, answers and resolver. Connection (flow) logs need `flowLogs.enabled=true`: a DaemonSet captures packet headers on the Pods' host interfaces of every node with host networking and `CAP_NET_RAW` (running as root), so the release namespace's Pod Security level must allow host networking. It counts each packet once, on the sending Pod's interface, or on the receiving Pod's for traffic from outside the node, and names a service reached through its Service ClusterIP. `flowLogs.interfaces` lists the interface names of the cluster's CNI. |

The chart installs a cluster-local DNS Service that maps environment-qualified Aven names to stable per-instance ClusterIP Services and forwards native Kubernetes and external lookups to cluster DNS. A workload receives its own environment's private DNS suffix as a search domain, so short service aliases remain environment-scoped. IPv6 egress blocking can use a Kubernetes NetworkPolicy when the operator confirms CNI enforcement and confirms that no broader policy grants override it; IPv6 reachability is still reported as unknown. With `mesh.enabled=true` the mesh Pods run the mesh gateway. They export the cluster's services to other nodes by dialing their Pods, and it imports services from other nodes through one ClusterIP Service per imported service, which the private DNS server answers for the service's private names. Only Pods of the same environment can connect to an import. The chart enables the ingress Pods and an HTTP(S) `LoadBalancer` Service by default; set `ingress.enabled=false` to run without public ingress, or configure `ingress.proxy.service` for the cluster's load balancer. `ingress.tlsMode` accepts `auto`, `internal`, or `off`; automatic public certificates require ports 80 and 443 to reach the Service, and `ingress.acmeEmail` is optional. TCP proxy support is opt-in with `tcp.enabled=true` and creates a separate `LoadBalancer` Service, which may incur an additional provider charge. Its address must be allocated before Aven can enable a proxy. The Service uses `externalTrafficPolicy: Local` so the TCP Pods can enforce IPv4 client allowlists; the cluster's load balancer must preserve client source addresses for those lists to work as intended. Aven adds and removes public TCP ports as proxy routes change. Instance admins can apply/delete owned manifests, manage persistent stacks and Helm releases from the node dashboard, and use the corresponding APIs. Helm accepts public chart repositories, HTTPS repositories with username/password authentication, and `oci://` chart references, including OCI registries that need a username and password. Passwords are used for the request and are not saved by Aven. CRD definitions and custom resources can be applied as manifests when the controller has the required cluster-scoped RBAC.

Stack list responses contain metadata and status. A single-stack GET also returns its desired manifest for editing. Manifests are encrypted at rest using Aven's configured master key. Stack deletion removes only resources still carrying that stack's owner labels; failed cleanup remains visible as `deleting` and retries when the controller reconnects.

### Install the Kubernetes agent

Choose **Kubernetes cluster** in *Admin → Server nodes → Add node*. The dialog gives you a one-time join token and a command that stores it in a Kubernetes Secret without putting it in shell history or process arguments. On tagged releases, the command installs the version-matched chart attached to the [Aven GitHub release](https://github.com/turin-dev/aven/releases). From a source checkout, use the local chart path instead.

```sh
kubectl create namespace aven-system
kubectl -n aven-system create secret generic aven-join --from-file=token=/secure/path/to/join-token
helm upgrade --install aven-kubernetes-agent \
  https://github.com/turin-dev/aven/releases/download/v1.2.3/aven-kubernetes-agent-1.2.3.tgz \
  --namespace aven-system \
  --create-namespace \
  --set-string serverURL=https://aven.example.com \
  --set-string joinTokenSecretName=aven-join
```

Add `--set workloads.enabled=false` to register the cluster only for Kubernetes resources and Helm releases. Workloads need the release namespace and the chart's private DNS Service, which the chart always installs.

Enable the separate TCP LoadBalancer when Aven TCP proxies are needed by adding `--set tcp.enabled=true`. Configure provider-specific annotations with `tcp.service.annotations`; the TCP service always uses `externalTrafficPolicy: Local` to preserve client IPs. This can create a second billable LoadBalancer alongside the HTTP(S) service.

Add `--set builds.enabled=true` to build source images inside the cluster. The chart then runs a rootless BuildKit Deployment with a layer cache PVC and a ClusterIP Service that only accepts the controller's client certificate. Rootless BuildKit needs the `Unconfined` seccomp and AppArmor profiles (Kubernetes 1.30 or later for the `appArmorProfile` field), so this is off by default and Pod Security admission must allow those profiles in the release namespace. Sources are cloned into the controller's scratch volume, so raise `controller.workDirSizeLimit` for large repositories. List registries that BuildKit reaches over plain HTTP or with an untrusted certificate, such as an in-cluster registry, in `builds.insecureRegistries`.

With `rbac.nodeCapacity=true` (the default) the chart also grants read access to Nodes, node metrics, StorageClasses, and VolumeSnapshotClasses for capacity and storage reporting. Without it, the cluster reports no StorageClasses and Aven does not check volume expansion before a deploy.

Set `rbac.kubeletStats=true` to show network traffic for workloads on the cluster. The controller then reads each kubelet's Summary API through the API server node proxy. The `nodes/proxy` permission this grants also reaches other kubelet endpoints, so it is off by default.

The chart runs `controller.replicas` controller replicas (2 by default). One replica leads through a Lease named after the release and is the only one that talks to the Aven server and changes the cluster; it labels its Pod `aven.dev/controller-leader=true`, which the `<release>-controller` Service selects, so wake requests reach it. When it stops, another replica takes over within about 15 seconds; a replica that loses the Lease exits at once so two replicas never act together. The enrolled node credentials are kept in the `<release>-credentials` Secret, so every replica uses the same node identity. The chart grants write access to namespaced resources only in the release namespace by default; list additional existing namespaces with `rbac.managedNamespaces`. Cluster-scoped manifests and CRDs require both `rbac.clusterScoped=true` at installation and `allow_cluster_scoped=true` on the Aven apply request. The cluster-scoped option grants broad cluster resource access to the agent service account. IPv6 egress blocking is off by default; set `networkPolicy.confirmEgressEnforcement=true` only after verifying the CNI enforces Kubernetes NetworkPolicy and that no broader egress policy permits blocked IPv6 traffic.

The server must have `AVEN_PUBLIC_URL` set to an HTTPS URL. The controller needs outbound HTTPS access to Aven and in-cluster access to the Kubernetes API. Tagged releases publish a version-matched chart asset and controller image `ghcr.io/turin-dev/aven-kubernetes-agent:<release-tag>`. The default chart also creates a persistent 1 GiB PVC per ingress Pod for its Caddy certificates. If the LoadBalancer reports a hostname, Aven exposes it as the node's `ingress_hostname` for DNS setup; if it reports an IP, that address is reported as the node's IPv4/IPv6 address.

### Install the control plane on Kubernetes

The `aven-server` chart in `deploy/charts/aven-server` runs the Aven control plane as a single-replica Deployment with `AVEN_LOCAL_RUNTIME=none`. In this mode the server has no Docker engine, aven-proxy, edge engine, wake handler, network log collector or node mesh. Workloads run only on connected Kubernetes clusters and Docker nodes:

- A service still on the server's local node, which is where new services start, moves to the first schedulable node (by name) that can run Aven workloads when it is deployed. With no such node, the deploy fails with `409` and asks you to add a cluster.
- Replicas cannot be placed on the local node.
- Source builds need a cluster installed with `builds.enabled=true`, or a Docker node. The server cannot build images itself.
- The dashboard's Docker and proxy checks show as not applicable.
- The Aven self service (updating Aven from its own canvas) is off. Upgrade with `helm upgrade`.

Remote agents enroll and connect over TLS only, so the chart needs one of two TLS setups:

- **Ingress** (default): set `ingress.className`, `ingress.tlsSecretName` or cert-manager annotations, and `ingress.trustedProxies` with the Ingress controller Pod addresses or CIDRs. aven-server trusts `X-Forwarded-Proto` only from those addresses.
- **Server TLS**: set `ingress.enabled=false` and `tls.secretName` to a `kubernetes.io/tls` Secret. aven-server serves HTTPS itself. Expose it with `service.type` and `service.port`, for example a LoadBalancer on port 443.

```sh
kubectl create namespace aven
kubectl -n aven create secret generic aven-admin --from-literal=password='<at least 8 characters>'
helm upgrade --install aven deploy/charts/aven-server \
  --namespace aven \
  --set-string publicURL=https://aven.example.com \
  --set-string adminPasswordSecretName=aven-admin \
  --set-string ingress.className=nginx \
  --set-string ingress.tlsSecretName=aven-example-com-tls \
  --set 'ingress.trustedProxies={10.244.0.0/16}'
```

Then add a cluster in *Admin → Server nodes → Add node*, including the cluster that runs the control plane, and install the agent chart with the join token. When the server certificate comes from a private CA, create a Secret with the CA certificate and pass it to the agent chart as `serverCASecretName`. Other server settings, for example GitHub OAuth, go in `extraEnv` or `envFrom`.

The PersistentVolumeClaim `<release>-aven-server-data` holds the SQLite database, the master key that encrypts stored secrets, the agent CA, logs and backups. It is kept when the release is uninstalled. Back it up with your storage's snapshots or by copying `/var/lib/aven` while the Deployment is scaled to zero. A backup without `master.key` cannot decrypt stored secrets, and agents need the agent CA to reconnect. The Deployment uses the `Recreate` strategy because SQLite has a single writer, so an upgrade has a short outage.

## Architecture

The sections below describe the full-support target model, including behavior that is still planned. The implementation checkpoint above is the source of truth for what works today.

### Control plane and cluster controller

- `aven-server` remains the source of truth for projects, environments, service settings, deployment history, and Aven permissions.
- A small Aven controller runs inside each registered cluster as a Deployment. It connects outbound to the server over the existing authenticated agent channel; the server does not need cluster-admin credentials or direct access to the Kubernetes API.
- The controller uses in-cluster identity and namespace-scoped RBAC by default. Cluster-wide permissions are opt-in and limited to features that require them.
- A Kubernetes target is an Aven node with a runtime kind, cluster version, capability report, and the same scheduling traits and drain state as other nodes. A host node and a Kubernetes cluster can coexist in the same project and environment.
- The current public HTTP(S) ingress mode is a set of Aven-managed Caddy Pods behind a Kubernetes `LoadBalancer` Service. It reuses Aven's generated Caddy routes and streams access logs through the Kubernetes Pod Logs API. Native Kubernetes Ingress/Gateway resources are not the active Aven workload ingress path yet.
- Agent protocol operations describe Aven workload intent and results. Kubernetes objects are reconciled desired state, not an incidental translation of Docker CLI arguments.

### Control plane and data plane

The chart separates the controller, which talks to the Aven server and changes cluster resources, from the Pods that carry traffic. Already deployed services keep serving while the controller or the Aven server is down:

| Data-plane role | Workload | What it does | Settings it reads |
| --- | --- | --- | --- |
| Ingress | StatefulSet, `ingress.replicas` (2) | Caddy, the edge engine, on-demand TLS checks and access logs | Routes Secret (`<release>-routes`) |
| DNS | Deployment, `dns.replicas` (2) | Aven private names, other names forwarded to the cluster DNS, query logs | Services and Pods in the namespace |
| TCP | Deployment, `tcp.replicas` (2), with `tcp.enabled` | Public TCP ports and client allowlists | ConfigMap `aven-tcp-proxy-routes` |
| Mesh | Deployment, `mesh.replicas` (2), with `mesh.enabled` | Mesh gateway for exports and imports | Mesh settings and node identity Secrets |

- The controller saves each role's settings in the cluster, and the Pods read them every 2 seconds. A Pod that restarts while the controller is down loads the last saved settings.
- After saving routes, the controller asks the ingress Pods for their status (port 9095, `GET /status`) and returns when at least one of them and every ready one serve the new routes. If a Pod's Caddy rejects them, even a Pod that is still starting, the controller restores the previous routes and the deploy reports the error. NetworkPolicies in the release namespace must allow the controller to reach port 9095 of the data-plane Pods.
- The data-plane Pods use their own ServiceAccount, which can only read Pods, Services and their own settings. With `serviceAccount.create=false` they use `serviceAccount.dataPlaneName`, or `serviceAccount.name` when that is empty. The TCP Pods serve their status on port 9095, so TCP proxies cannot use it as a public port.
- Each role spreads its replicas over nodes and zones (`dataPlane.topologySpread`), and a PodDisruptionBudget lets a drain stop one replica of a role at a time (`dataPlane.podDisruptionBudget`).
- Each ingress Pod keeps its own certificate storage. When an ACME HTTP-01 request reaches a Pod that did not start the order, the Pod passes it to the other ingress Pods in turn, and TLS-ALPN-01 is off for those hosts. Every ingress Pod orders its own certificate for each domain, so keep `ingress.replicas` small: Let's Encrypt issues at most 5 certificates for the same names per week.
- The mesh Pods hold a copy of the cluster node's private key and certificate in a Secret, so they can authenticate to other nodes without the controller. The controller updates it when the certificate is renewed.
- Waking a sleeping service still needs the controller and the Aven server: the ingress Pods pass wake requests to the controller's `<release>-controller` Service with a shared secret.

### Project namespaces

With `workloads.projectNamespaces.enabled=true` (the default), each project's workloads, volumes, environment network policies, private Services and helper Jobs run in a namespace of their own, `<prefix>-<project id>` (for example `aven-prj-2nonijucwxfv4`). The controller creates the namespace on the project's first deploy on the cluster, with:

- the Pod Security admission level `workloads.projectNamespaces.podSecurity` (`baseline` by default),
- a RoleBinding that grants the controller the chart's workload ClusterRole in that namespace only,
- a ResourceQuota from `workloads.projectNamespaces.resourceQuota` and LimitRange defaults from `defaultRequests` and `defaultLimits`, when set. CPU and memory quotas reject Pods without requests or limits, so set the defaults with them.

The ingress, DNS, TCP and mesh Pods stay in the release namespace and reach workloads across namespaces; environment NetworkPolicies admit them by namespace and the `aven.role=proxy` label. The private DNS server answers a private name only with the querying workload's own environment, because environment names such as `production` repeat across projects.

Project namespaces need more cluster access than a single namespace: the controller can create namespaces and RoleBindings, bind the workload ClusterRole, and read Pods, Services, PVCs, Deployments, Jobs, NetworkPolicies and VolumeSnapshots in all namespaces; the data-plane Pods can read Pods and Services in all namespaces. Set `workloads.projectNamespaces.enabled=false` to keep every workload in the release namespace with namespace-scoped RBAC. Project namespaces are not deleted with the project; remove an empty one with `kubectl delete namespace`.

### Build and runtime separation

- Builds produce immutable OCI images and record the resulting digest.
- Runtime placement is independent of the build location. A deployment with a Kubernetes placement pushes its image to one project registry selected in **Project Settings → Registries**. The registry needs push permission; its password remains encrypted in Aven storage.
- A cluster installed with `builds.enabled=true` advertises the `kubernetes.builds` capability and builds its own deployments. The controller clones the repository or receives the upload, runs `railpack prepare` when needed, and sends the build to a rootless BuildKit Deployment over mutual TLS. BuildKit pushes the image directly to the build registry and keeps its layer cache on a PVC (`builds.cache.size`, 20 GiB by default). Set `build_node` to `local` on a service to build it on the Aven server instead.
- Without `builds.enabled`, Aven builds the source on the server's Docker engine and pushes it to the registry.
- The build image reference uses the configured repository prefix plus the Aven project/service IDs and deployment tag. Kubernetes nodes receive an image pull Secret and pull the image when the Pod starts. Externally supplied images use their matching project registry credentials and are not republished.
- Docker-only builds keep their existing behavior. Kubernetes source builds skip the reuse of earlier build images, because the image is pushed to the registry on every build. Cluster builds still reuse unchanged layers from the BuildKit cache. Dockerfile and Railpack builders, source uploads, GitHub deploys, exact-SHA deploys, wait-for-CI, and build logs use the existing build pipeline.

### Workload resources

The cluster controller owns labeled Aven resources and reconciles them from the deployment snapshot:

- `Deployment` and `Service` for long-running app and database replicas.
- `Job` for one-shot tasks, pre-deploy commands, backup/restore, and ad-hoc commands.
- `CronJob` for scheduled services, with Aven run history and logs.
- `ConfigMap` and `Secret` for configuration, with secret values never exposed in status or logs.
- `PersistentVolumeClaim` for Aven volumes, with selected StorageClass and access mode recorded on the volume.
- `Ingress` or Gateway API integration for public HTTP routes, and `NetworkPolicy` for private service and egress rules.
- HPA or an Aven-managed scaler for replica changes; only one controller owns replica count at a time.
- PodDisruptionBudget, topology spread, affinity, tolerations, service accounts, resource quotas, and namespace policies as explicit Aven settings or cluster defaults.

Every resource carries stable Aven IDs and ownership labels. Reconcile, delete, import, and rollback operations must never adopt or delete resources that Aven does not own.

### Traffic and service discovery

- Aven private service names resolve within an environment without exposing services publicly.
- Public domains preserve Aven path rules, target ports, redirects, basic auth, TLS modes, wildcard behavior, and access logs.
- The cluster edge supports both an Aven-managed gateway and supported existing Ingress/Gateway implementations. The selected mode and required controller/CRDs are checked when the cluster is registered.
- Aven TCP proxying uses a dedicated Kubernetes LoadBalancer Service and TCP forwarder Pods that connect to an owned per-instance ClusterIP Service. Cloudflare DNS records point at the ingress LoadBalancer's hostname (CNAME) or addresses, and Cloudflare Load Balancing uses the hostname as the pool origin. The edge engine (CDN cache, WAF and edge rules) runs in each ingress Pod next to Caddy and talks to it over the Pod's loopback interface.
- The ingress LoadBalancer's public addresses and hostname are visible in node and domain status. NodePort and firewall requirements are not yet surfaced.

### Storage and databases

- Aven volumes map to PVCs and keep backup schedules, size reporting, restore behavior, and detach/reattach semantics.
- Volume backups and migrations stream through Jobs and can use local storage or configured object storage. Restore is transactional from Aven's perspective: stop writers, restore, redeploy, and report failure without losing the previous backup.
- PostgreSQL, MySQL, Redis, and MongoDB catalog services retain generated credentials, data browser, logical backups, PITR, connection pooling, upgrades, and HA workflows where the cluster's storage and database operator support them.
- Capabilities such as snapshots, `ReadWriteMany`, volume expansion, and topology constraints are discovered and shown; Aven does not imply a storage guarantee the cluster lacks.

### Operations and observability

The Aven canvas and API continue to report deployment stages, desired and ready replicas, health checks, restarts, rollback state, logs, exec sessions, resource metrics, network logs, traces, alerts, usage, and events. Kubernetes Events and pod termination reasons supplement Aven events. Cluster API failures and reconciliation drift are visible and actionable.

Scale, restart, stop, drain, sleeping, autoscaling, crash recovery, preview environments, Compose imports, templates, IaC, functions, sandboxes, and self-service upgrades must preserve Aven's existing permissions, audit trail, and rollback semantics.

## Full-support inventory

This list is the parity checklist for implementation and review:

| Area | Required behavior on Kubernetes |
| --- | --- |
| Source and build | GitHub/webhook/CLI source, Dockerfile/Railpack, uploads, private registries, exact commits, build secrets/logs/cache, image updates |
| Deployments | Deploy, redeploy, rollback, cancel, health checks, overlap/draining, restart policies, replicas, placement, rollout status |
| Configuration | Variables and references, shared variables, secrets at rest, config-as-code, IaC, templates, Compose import, preview environments |
| Networking | Private DNS, HTTP domains and path rules, TLS/ACME, TCP proxy, egress, IPv6, Cloudflare, edge/WAF/cache, mesh, access logs |
| Storage and data | PVCs, volume limits/usage, backup schedules, remote backup destinations, restore, database logical backup, PITR, HA, upgrades, data browser |
| Workload types | Apps, databases, cron, functions, sleeping/wake, sandboxes, self-hosted Aven service |
| Operations | Shell/exec, logs, metrics, events, tracing, network logs, alerts, usage accounting, node health, labels/traits, scheduling, drain |
| Kubernetes-native | YAML resources, Helm releases, CRDs, safe plan/apply/rollback, ownership, drift detection, RBAC, quotas, policies, cluster events |
| Control plane install | Helm installation, persistent data, ingress/TLS configuration, upgrades and backups; existing systemd/Docker installation remains supported |

Authentication, workspaces, project permissions, SSO/OIDC, notifications, GraphQL, CLI, and audit semantics stay consistent regardless of the workload target.

## Delivery sequence

The sequence is dependency order, not a reduced feature commitment:

1. Inventory the current workload contract and define runtime-neutral desired state, status, logs, metrics, and capability reporting.
2. Add Kubernetes cluster enrollment, identity, controller lifecycle, runtime kind, namespace ownership, and least-privilege RBAC.
3. Separate image build/publish from runtime placement; implement native workloads, Jobs, probes, configuration, resource requests/limits, reconciliation, rollout, and rollback.
4. Complete private service discovery, finish Kubernetes ingress and TLS integration, add cluster-specific networking health checks, and continue the remaining edge/network parity work.
5. Implement PVC lifecycle, backups/restores, database workflows, scheduled jobs, sleep/wake, scaling, and observability.
6. Complete parity for templates, Compose, IaC, previews, functions, sandboxes, self-hosting, Cloudflare/edge, mesh, IPv6, and all operational controls.
7. Add manifest and Helm/CRD management, plan/apply, ownership protection, drift handling, Kubernetes install/upgrade/backup docs, and end-to-end operational verification.

No milestone is complete while an item in the full-support inventory is silently unsupported or unverified.
