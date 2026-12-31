# Local Provider Extension

The "local provider" extension is used to allow the usage of seed and shoot clusters which run entirely locally without any real infrastructure or cloud provider involved.
It implements Gardener's extension contract ([GEP-0001](https://github.com/gardener/enhancements/tree/main/geps/0001-gardener-extensibility)) and thus comprises several controllers and webhooks acting on resources in seed and shoot clusters.

The code is maintained in [`pkg/provider-local`](../../pkg/provider-local).

## Motivation

The motivation for maintaining such extension is the following:

- 🛡 Output Qualification: Run fast and cost-efficient end-to-end tests, locally and in CI systems (increased confidence ⛑ before merging pull requests)
- ⚙️ Development Experience: Develop Gardener entirely on a local machine without any external resources involved (improved costs 💰 and productivity 🚀)
- 🤝 Open Source: Quick and easy setup for a first evaluation of Gardener and a good basis for first contributions

## `ManagedSeed`s

It is possible to deploy [`ManagedSeed`s](../operations/managed_seed.md) with `provider-local` by first creating a [`Shoot` in the `garden` namespace](../../example/provider-local/managedseeds/shoot-managedseed.yaml) and then creating a referencing [`ManagedSeed` object](../../example/provider-local/managedseeds/managedseed.yaml).

> Please note that this is only supported by the [`Skaffold`-based setup](../deployment/getting_started_locally.md).

The corresponding e2e test can be run via:

```bash
./hack/test-e2e-local.sh --label-filter "ManagedSeed"
```

### Implementation Details

The Gardener images built locally by `Skaffold` are pushed to/pulled from a container registry in the `kind` network managed by [`docker-compose`](../../dev-setup/infra/docker-compose.yaml) (`registry.local.gardener.cloud:5001`). The registry is accessible from the host on `127.0.0.1:5001` and `[::1]:5001`.
`provider-local` configures this registry as mirror for the shoot by mutating the `OperatingSystemConfig` and using the [default contract for extending the `containerd` configuration](../usage/advanced/custom-containerd-config.md).

In order to bootstrap a seed cluster, the `gardenlet` deploys `PersistentVolumeClaim`s and `Service`s of type `LoadBalancer`.
Storage is supported in shoot clusters by using the [`local-path-provisioner`](https://github.com/rancher/local-path-provisioner), and load balancers are supported by [`cloud-controller-manager-local`](#cloud-controller-manager-local).

Also, please note that the `provider-local` extension only gets deployed because of the `Always` deployment policy in its corresponding `ControllerRegistration` and because the DNS provider type of the seed is set to `local`.

## Implementation Details

This section contains information about how the respective controllers and webhooks in `provider-local` are implemented and what their purpose is.

### Bootstrapping

The local setup includes a [BIND9](https://www.isc.org/bind/) DNS server running as a Docker container in the `kind` network (accessible from the host on `172.18.255.53:53` and `[fd00:ff::53]:53`).
This DNS server is authoritative for the `local.gardener.cloud` zone and accepts [RFC 2136](https://datatracker.ietf.org/doc/html/rfc2136) dynamic DNS updates.
It is responsible for hosting all DNS records of the local setup and enabling clients on the host and components running in the seed/kind and shoot clusters to resolve them.

The kind cluster nodes are configured to use the local DNS server as their DNS resolver (via a custom `/etc/resolv.conf`), so all nodes and pods of the cluster can resolve names in the `local.gardener.cloud` zone.
[Machine pods](#machine-controller-manager-provider-local) created by provider-local are configured to use the same DNS server as the kind nodes (`dnsPolicy=Default`), i.e., talk directly to the BIND9 server without going through the kind cluster's coredns.

Clients on the host machine can resolve names in the `local.gardener.cloud` zone by using conditional forwarding in their DNS configuration.
On macOS, this is achieved by creating a file `/etc/resolver/local.gardener.cloud` pointing to the local DNS server (see [this blog post](https://invisiblethreat.ca/technology/2025/04/12/macos-resolvers/)).
On Linux systems using `systemd-resolved`, this is achieved by creating a file in `/etc/systemd/resolved.conf.d/` including the `Domains=~local.gardener.cloud` directive.
In e2e tests running in CI (prow), this is achieved by running `dnsmasq` in the test pod and configuring it to forward requests for the `local.gardener.cloud` zone to the local DNS server.

![Architecture for local DNS setup](images/local-setup-dns-architecture.excalidraw.svg)

### Credentials

The provider-local requires a credential secret that contains a kubeconfig at the key `kubeconfig`.
It creates the infrastructure resources (most importantly machine Pods) in that cluster.
Usually, this cluster is the `gardener-local` cluster created with `make kind-up`, so regardless of the scenario or seed cluster, all machine pods will be in dedicated namespaces in that cluster.

In the dev-setup that `kubeconfig` as an admin kubeconfig, giving the controller full access.
While this is certainly not recommended it is accepted to keep the local setup simpler.

### Controllers

There are controllers for all resources in the `extensions.gardener.cloud/v1alpha1` API group except for `BackupBucket` and `BackupEntry`s.

#### `ControlPlane`

This controller is deploying the [local-path-provisioner](https://github.com/rancher/local-path-provisioner) as well as a related `StorageClass` in order to support `PersistentVolumeClaim`s in the local shoot cluster.
It also deploys the [`cloud-controller-manager-local`](#cloud-controller-manager-local) as a `Deployment` in the shoot cluster to support `LoadBalancer` services.
Additionally, it creates a few (currently unused) dummy secrets (CA, server and client certificate, basic auth credentials) for the sake of testing the secrets manager integration in the extensions library.

#### `DNSRecord`

The controller manages DNS records by sending [RFC 2136](https://datatracker.ietf.org/doc/html/rfc2136) dynamic DNS updates to the local BIND9 server (see [Bootstrapping](#bootstrapping)).
For each `DNSRecord`, it sends an UPDATE message that first removes any existing resource record set for the FQDN and record type and then inserts the new records based on `DnsRecord.spec.values`.

For example, for a shoot with API server domain `api.local.local.internal.local.gardener.cloud`, the controller sends an update adding A records pointing to the IP addresses specified in the `DNSRecord`'s values.

The controller supports A, AAAA, and CNAME record types.

#### `Infrastructure`

This controller creates the machine Pod namespace (`infra-<technical-id>`), an `IPPool` that the machine Pods will use, and `NetworkPolicies` for the machine pods.
These resources are created in cluster specified by the `kubeconfig` in the provider secret.

#### `Network`

This controller is not implemented anymore. In the initial version of `provider-local`, there was a `Network` controller deploying [kindnetd](https://github.com/kubernetes-sigs/kind/blob/main/images/kindnetd/README.md) (see [release v1.44.1](https://github.com/gardener/gardener/tree/v1.44.1/pkg/provider-local/controller/network)).
However, we decided to drop it because this setup prevented us from using `NetworkPolicy`s (kindnetd does not ship a `NetworkPolicy` controller).
In addition, we had issues with shoot clusters having more than one node (hence, we couldn't support rolling updates, see [PR #5666](https://github.com/gardener/gardener/pull/5666/commits/491b3cd16e40e5c20ef02367fda93a34ff9465eb)).

#### `OperatingSystemConfig`

This controller renders a simple cloud-init template which can later be executed by the shoot worker nodes.

The shoot worker nodes are `Pod`s with a container based on the `kindest/node` image. This is maintained in the [`pkg/provider-local/machine-provider/node`](../../pkg/provider-local/machine-provider/node) directory and has a special `run-userdata` systemd service which executes the cloud-init generated earlier by the `OperatingSystemConfig` controller.

#### `Worker`

This controller leverages the standard [generic `Worker` actuator](../../extensions/pkg/controller/worker/genericactuator) in order to generate the `MachineClasses` and the `MachineDeployments` based on the specification of the `Worker` resource.

Additionally, the controller deploys RBAC objects for granting machine-controller-manager additional permissions in the namespace of the machine pods.
This is needed because the [local machine provider](#machine-controller-manager-provider-local) creates Kubernetes objects for starting `Machines`, which is different to all other machine provider implementations.

#### `Bastion`

This controller implements the `Bastion.extensions.gardener.cloud` resource by deploying a pod with the local machine image along with a `LoadBalancer` service.
The Bastion "machine" is also a Pod that runs in the same namespace as the machine Pods.

Note that this controller does not respect the `Bastion.spec.ingress` configuration as there is no way to perform client IP restrictions in the local setup.

#### `SelfHostedShootExposure`

This controller implements the `SelfHostedShootExposure.extensions.gardener.cloud` resource for [self-hosted shoots with managed infrastructure](https://github.com/gardener/enhancements/tree/main/geps/0036-self-hosted-shoot-exposure).
Its purpose is to expose the self-hosted shoot's API server via a `LoadBalancer` Service backed by the control plane node addresses.

This controller runs inside the self-hosted shoot and creates two resources in the kind cluster (see [Credentials](#credentials)):

- A `Service` of type `LoadBalancer`, which causes `cloud-controller-manager-local` to provision an Envoy Proxy based load balancer in the kind network (see [cloud-controller-manager-local](#cloud-controller-manager-local)).
- One `EndpointSlice` per IP family configured in `Shoot.spec.networking.ipFamilies`, backed by the `InternalIP` addresses of the control plane nodes from `SelfHostedShootExposure.spec.endpoints`.

The controller waits until the `LoadBalancer` Service is assigned ingress IPs by `cloud-controller-manager-local` before reporting the `SelfHostedShootExposure` as ready and populating `.status.ingress`.

#### ETCD Backups

This controller reconciles the `BackupBucket` and `BackupEntry` of the shoot allowing the `etcd-backup-restore` to create and copy backups using the `local` provider functionality. The backups are stored on the host file system. This is achieved by mounting that directory to the `etcd-backup-restore` container.

#### Extension Seed

This controller reconciles `Extensions` of type `local-ext-seed`. It creates a single `serviceaccount` named `local-ext-seed` in the shoot's namespace in the seed. The extension is reconciled before the `kube-apiserver`. More on extension lifecycle strategies can be read in [Registering Extension Controllers](registration.md#extension-lifecycle).

#### Extension Shoot

This controller reconciles `Extensions` of type `local-ext-shoot`. It creates a single `serviceaccount` named `local-ext-shoot` in the `kube-system` namespace of the shoot. The extension is reconciled after the `kube-apiserver`. More on extension lifecycle strategies can be read [Registering Extension Controllers](registration.md#extension-lifecycle).

#### Extension Shoot After Worker

This controller reconciles `Extensions` of type `local-ext-shoot-after-worker`. It creates a `deployment` named `local-ext-shoot-after-worker` in the `kube-system` namespace of the shoot. The extension is reconciled after the workers and waits until the deployment is ready. More on extension lifecycle strategies can be read [Registering Extension Controllers](registration.md#extension-lifecycle).

#### Health Checks

The health check controller leverages the [health check library](healthcheck-library.md) in order to:

- check the health of the `ManagedResource/extension-controlplane-shoot-webhooks` and populate the `SystemComponentsHealthy` condition in the `ControlPlane` resource.
- check the health of the `ManagedResource/extension-networking-local` and populate the `SystemComponentsHealthy` condition in the `Network` resource.
- check the health of the `ManagedResource/extension-worker-mcm-shoot` and populate the `SystemComponentsHealthy` condition in the `Worker` resource.
- check the health of the `Deployment/machine-controller-manager` and populate the `ControlPlaneHealthy` condition in the `Worker` resource.
- check the health of the `Node`s and populate the `EveryNodeReady` condition in the `Worker` resource.

### Webhooks

#### Control Plane

This webhook reacts on the `OperatingSystemConfig` containing the configuration of the kubelet and sets the `failSwapOn` to `false` (independent of what is configured in the `Shoot` spec) ([ref](https://github.com/kubernetes-sigs/kind/blob/b6bc112522651d98c81823df56b7afa511459a3b/site/content/docs/design/node-image.md#design)).
For shoots with managed infrastructure, it also adds the `--cloud-provider=external` flag to the kubelet command line, so that nodes are registered with the `node.cloudprovider.kubernetes.io/uninitialized` taint and initialized by the node controller of [`cloud-controller-manager-local`](#cloud-controller-manager-local).

#### Node

This webhook reacts on updates to `nodes/status` in shoot clusters and sets the `.status.{allocatable,capacity}.cpu="100"` and `.status.{allocatable,capacity}.memory="100Gi"` fields.

Background: Typically, the `.status.{capacity,allocatable}` values are determined by the resources configured for the Docker daemon (see for example the [docker Quick Start Guide](https://docs.docker.com/desktop/mac/#resources) for Mac).
Since many of the `Pod`s deployed by Gardener have quite high `.spec.resources.requests`, the `Node`s easily get filled up and only a few `Pod`s can be scheduled (even if they barely consume any of their reserved resources).
In order to improve the user experience, the webhook increases the capacity of the `Node`s to allow all `Pod`s to be scheduled.
The `MutatingWebhookConfiguration` is reconciled by the `ControlPlane` controller and exists before the `Node` objects get registered.
For the kind cluster itself, the same is achieved by a `MutatingAdmissionPolicy` (see [`dev-setup/kind/node-status-capacity`](../../dev-setup/kind/node-status-capacity)).

#### Shoot

This webhook reacts on the `ConfigMap` used by the `kube-proxy` and sets the `maxPerCore` field to `0` since other values don't work well in conjunction with the `kindest/node` image which is used as base for the shoot worker machine pods ([ref](https://github.com/kubernetes-sigs/kind/blob/fa7d86470f4c0e924fc4c2e767ec8491c45f4304/pkg/cluster/internal/kubeadm/config.go#L283-L285)).

#### Calico Self-Hosted Shoot

This webhook is only active in self-hosted shoots with unmanaged infrastructure (gind).
It mutates the `calico-node` `DaemonSet` in `kube-system` to set `CALICO_IPV4POOL_CIDR=10.1.0.0/16`, restricting Calico's default IP pool to a `/16` subnet of the full pod network (`10.0.0.0/15`).

Background: The `Infrastructure` controller creates a dedicated Calico `IPPool` for shoot machine pods (e.g., `10.0.0.0/16`) that must not overlap with the seed's own pod CIDR.
On a kind cluster, this is achieved by patching Calico at installation time (see `dev-setup/kind/calico/components/default-ip4-pool`).
On a self-hosted shoot (where Calico is deployed by the networking-calico extension), this webhook achieves the same effect.
Without this, the default pool would span the full pod network and Calico would assign machine pods IPs from the wrong range, causing calico-node inside hosted shoots to fail IP autodetection.

### cloud-controller-manager-local

The cloud-controller-manager is used for both the kind cluster (started automatically during `make kind*-up`) and for the shoot clusters (deployed by provider-local's [`ControlPlane` controller](#controlplane)).
For the shoot clusters, the cloud-controller-manager is configured to talk to the shoot's API server using a shoot access secret.
Additionally, it also uses the in-cluster credentials (ServiceAccount in the seed cluster) to look up the machine pods corresponding to the shoot `Node` objects.
This is needed, because the shoot node IPs are pod IPs in the kind cluster, which are not directly reachable from load balancer containers in the `kind` network.
Therefore, cloud-controller-manager-local configures IP routes to the machine pod IPs via the kind nodes on which the machine pods are running.
This way, creating a `Service` of type `LoadBalancer` works even in shoots.

The infrastructure cluster of provider-local (the kind cluster hosting the machine pods) is not necessarily the runtime/seed cluster (e.g., for shoots on in the second seed).
Hence, the `ControlPlane` controller deploys the `allow-to-kind-network` `NetworkPolicy` to the shoot's control plane namespace, which allows the cloud-controller-manager and machine-controller-manager pods (labeled with `networking.gardener.cloud/to-kind-network=allowed`) to talk to the API server of the infrastructure cluster.
The policy allows egress to the `kind` network and to the "load balancer" IPs bound on the host (`172.18.255.0/24`, `fd00:ff::/64`), as the API server of the infrastructure cluster might be exposed by the gind apiserver load balancer (`172.18.255.123`), e.g., if the seed is a self-hosted shoot with unmanaged infrastructure.

#### LoadBalancer

`Services` of type `LoadBalancer` in the local setup are handled by `cloud-controller-manager-local`, a dedicated cloud controller manager implementing the Kubernetes [`cloudprovider.LoadBalancer`](https://pkg.go.dev/k8s.io/cloud-provider#LoadBalancer) interface.

For each `LoadBalancer` service, the cloud controller manager creates a Docker container running [envoy](https://www.envoyproxy.io/) as a Layer 4 proxy.
The envoy container is connected to the `kind` Docker network and proxies traffic from external IPs to the Kubernetes node ports of the service.

Load balancer IPs are allocated from dedicated CIDR ranges:
- Internal IPs (within the `kind` network): `172.18.0.224/27` (IPv4), `fd00:10::e0/123` (IPv6)
- External IPs (bound on the host): `172.18.255.224/27` (IPv4), `fd00:ff::e0/123` (IPv6)

The external IPs are added to the loopback interface of the host machine by `dev-setup/kind.sh up`, making `LoadBalancer` services (e.g., `istio-ingressgateway` and bastion services) reachable from the host.

#### Instances

For shoot clusters with managed infrastructure, `cloud-controller-manager-local` additionally implements the [`cloudprovider.InstancesV2`](https://pkg.go.dev/k8s.io/cloud-provider#InstancesV2) interface, which enables the upstream `cloud-node` and `cloud-node-lifecycle` controllers.
A shoot `Node` is backed by the machine pod with the same name in the runtime cluster (see [machine-controller-manager-provider-local](#machine-controller-manager-provider-local)).
The node controller initializes new `Node`s (which are registered with the `node.cloudprovider.kubernetes.io/uninitialized` taint because kubelet runs with `--cloud-provider=external`) by setting `.spec.providerID` to the machine pod name (which is also what the machine provider reports for the `Machine`, as required by cluster-autoscaler), the node addresses (the machine pod IPs), and the `topology.kubernetes.io/{zone,region}` and `node.kubernetes.io/instance-type` labels.
Since there is no real concept of zones, regions, or instance types in the local setup, the machine provider stores the desired values (taken from the `nodeTemplate` of the `MachineClass`) as `local.provider.extensions.gardener.cloud/{zone,region,instance-type}` labels on the machine pod when creating it.
The well-known `topology.kubernetes.io/*` label keys cannot be used for this purpose, because the `kube-apiserver` overwrites them with the labels of the kind node the machine pod is scheduled to.
The node lifecycle controller deletes `Node` objects whose machine pod no longer exists.

The node controller is disabled when `cloud-controller-manager-local` runs for the kind cluster itself or for self-hosted shoots with unmanaged infrastructure (where nodes are docker containers).

#### Routes

To support shoot clusters running without overlay encapsulation that natively route packets using shoot pod IPs, provider-local implements the Kubernetes [cloudprovider.Routes](https://pkg.go.dev/k8s.io/cloud-provider#Routes) interface. 
The corresponding controller is activated when overlay networking is explicitly disabled in a shoot's network `providerConfig`.

The implementation programs the kernel inside the outer kind node container to route traffic destined for shoot pod CIDRs allocated for each shoot node (such as 10.3.0.0/24). To support multiple shoot clusters with overlapping pod CIDRs on the same host, the controller isolates routing logic using Linux IP rules and custom routing tables.
Each shoot cluster is assigned a dedicated routing table identified by a 24-bit hash of the shoot's UID. IP rules match packets based on their veth interface and direct them to the corresponding shoot's routing table. For example, packets arriving on the veth pair for machine shootA-1 are evaluated against shootA's dedicated routing table, where route entries map the shoot's pod CIDRs to the veth pairs of their respective machine pods.

![Architecture for single node kind cluster](images/provider-local-route-controller-single-node.excalidraw.svg)

Without overlay encapsulation, packets arriving at a machine pod's **veth** pair retain the inner pod's source IP address rather than the machine pod's IP.
By default, Calico enforces anti-spoofing rules and drops any packet arriving at a **veth** pair whose source IP does not match the machine pod's IP. To permit traffic from inner shoot pods, the route controller annotates all machine pods with [`allowedSourcePrefixes`](https://docs.tigera.io/calico/latest/networking/configuring/allowed-source-prefixes) set to the corresponding shoot pod CIDR.

##### Multi-Node kind Clusters

In multi-node kind clusters, machine pods for a single shoot may be scheduled across different kind node containers, preventing direct local veth routing. To route pod traffic across kind nodes, the controller establishes a VXLAN overlay between the kind node containers.

A dedicated VXLAN interface is created per shoot cluster on each kind node, reusing the 24-bit shoot UID hash (the routing table ID) as the VXLAN Network Identifier (VNI) to maintain traffic isolation for overlapping pod CIDRs. 
Each kind node container is assigned a VXLAN Tunnel Endpoint (VTEP) IP address on its loopback device. 
To ensure packets destined for pod IPs on remote machine pods are encapsulated and forwarded to the appropriate kind node, the controller populates the forwarding database (FDB) on each kind node container with the IP-to-MAC mappings of remote VTEPs.

![Architecture for multi node kind cluster](images/provider-local-route-controller-multi-node.excalidraw.svg)

### machine-controller-manager-provider-local

Out of tree (controller-based) implementation for `local` as a new provider.
The local out-of-tree provider implements the interface defined at [MCM OOT driver](https://github.com/gardener/machine-controller-manager/blob/master/pkg/util/provider/driver/driver.go).

For every `Machine` object, the [local machine provider](../../pkg/provider-local/machine-provider) creates a `Pod` in a dedicated machine namespace in the kubernetes cluster specified in the provider secret.
A machine pod uses an [image](../../pkg/provider-local/machine-provider/node) based on [kind's](https://github.com/kubernetes-sigs/kind) node image (`kindest/node`).
The machine's user data is deployed as a `Secret` in the machine namespace and mounted into the machine pod.
In contrast to kind, the local machine image doesn't directly run kubelet as a systemd unit. Instead, it has a unit for running the user data script at `/etc/machine/userdata`.

The local provider spec of the `MachineClass` supports the following fields:

```yaml
apiVersion: machine.sapcloud.io/v1alpha1
kind: MachineClass
metadata:
  name: shoot--garden-local--local-worker-06d11
  namespace: shoot--garden-local--local
provider: local
providerSpec:
  image: registry.local.gardener.cloud:5001/local-skaffold_gardener-extension-provider-local/node:...
  ipPoolNameV4: shoot-machine-pods-shoot--garden-local--local-ipv4
  ipPoolNameV6: shoot-machine-pods-shoot--garden-local--local-ipv6
  namespace: shoot--garden-local--local
```

The `image` field specifies the image reference for the `provider-local/node` image.
It is determined from the `CloudProfile.spec.providerConfig.machineImages` field.
The `ipPoolNameV{4,6}` fields specify the name of the calico `IPPool`s to allocate IP addresses for the machine pods from (which are created by the [`Infrastructure` controller](#infrastructure)).
The names are passed to the `cni.projectcalico.org/ipv{4,6}pools` annotations on the machine pods.
The `namespace` field specifies the namespace in which the machine pods are created.

Typically, machines running in a cloud infrastructure environment can resolve the hostnames of other machines in the same cluster/network.
To mimic this behavior in the local setup, the machine provider creates a `Service` for every `Machine` with the same name as the `Pod`.
With this, local `Nodes` and `Bastions` can connect to other `Nodes` via their hostname.

## Future Work

- Properly implement `.spec.machineTypes` in the `CloudProfile`s (i.e., configure `.spec.resources` properly for the created shoot worker machine pods).
