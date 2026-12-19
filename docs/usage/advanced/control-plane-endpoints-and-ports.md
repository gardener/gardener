# Endpoints and Ports of a Shoot Control-Plane

With the [reversed VPN](../../development/reversed-vpn-tunnel.md) tunnel, there are no endpoints with open ports in the shoot cluster required by Gardener.
In order to allow communication to the shoots control-plane in the seed cluster, there are endpoints shared by multiple shoots of a seed cluster.
Depending on the configured zones or [exposure classes](../networking/exposureclasses.md), there are different endpoints in a seed cluster. The IP address(es) can be determined by a DNS query for the API Server URL.
The main entry-point into the seed cluster is the load balancer of the Istio ingress-gateway service. Depending on the infrastructure provider, there can be one IP address per zone.

The load balancer of the Istio ingress-gateway service exposes the following TCP ports:

* **443** for requests to the shoot API Server. The request is dispatched according to the set TLS SNI extension.
* **8443** for requests to the shoot API Server via `api-server-proxy`, dispatched based on the proxy protocol target, which is the IP address of `kubernetes.default.svc.cluster.local` in the shoot.
* **8132** to establish the reversed VPN connection. It's dispatched according to an HTTP header value.

## Load-Balancing Modes

Requests to the shoot API Server via ports `443` and `8443` are load-balanced by the Istio ingress-gateway in one of two modes, configured via `spec.controlPlane.exposure.loadBalancingMode`:

* **`l7`** (default): TLS is terminated at the Istio ingress-gateway and individual HTTP requests are distributed among the API Server instances.
* **`l4`**: TLS is passed through and whole TCP connections are forwarded to an API Server instance. TLS is terminated at the API Server.

Self-hosted shoots support `l4` only.
Details, including the defaulting rules, can be found in [Kube API server load balancing](../../operations/kube_apiserver_loadbalancing.md).

## `kube-apiserver` via SNI

![kube-apiserver via SNI](./images/api-server-sni.png)

DNS entries for `api.<external-domain>` and `api.<shoot>.<project>.<internal-domain>` point to the load balancer of an Istio ingress-gateway service.
The Kubernetes client sets the server name to `api.<external-domain>` or `api.<shoot>.<project>.<internal-domain>`.
The certificate authority and authentication are defined in the corresponding `kubeconfig`.

With L4 load balancing, the connection is forwarded to the respective API Server at TCP layer based on SNI. There is no TLS termination at the Istio ingress-gateway.
TLS termination happens on the shoots API Server. Traffic is end-to-end encrypted between the client and the API Server.
All requests of a connection are processed by the same API Server instance.

With L7 load balancing, the Istio ingress-gateway selects the server certificate of the respective API Server based on SNI and terminates TLS.
It validates optional client certificates and forwards each request to the API Server instance with the fewest outstanding requests.
The connection from the Istio ingress-gateway to the API Server is TLS encrypted again.
Requests authenticated by a client certificate are forwarded via mTLS with [authenticating proxy headers](https://kubernetes.io/docs/reference/access-authn-authz/authentication/#authenticating-proxy), other requests are authenticated by the API Server itself.

Details can be found in [GEP-0008](https://github.com/gardener/enhancements/tree/main/geps/0008-shoot-apiserver-via-sni) and [Kube API server load balancing](../../operations/kube_apiserver_loadbalancing.md).

## `kube-apiserver` via `apiserver-proxy`

![apiserver-proxy](./images/api-server-proxy.png)

Inside the shoot cluster, the API Server can also be reached by the cluster internal name `kubernetes.default.svc.cluster.local`.
The pods `apiserver-proxy` are deployed in the host network as daemonset and intercept connections to the Kubernetes service IP address.
The destination address is changed to the cluster IP address of the service `kube-apiserver.<shoot-namespace>.svc.cluster.local` in the seed cluster.
The connections are forwarded via the [HaProxy Proxy Protocol](https://www.envoyproxy.io/docs/envoy/latest/configuration/listeners/listener_filters/proxy_protocol) to the Istio ingress-gateway in the seed cluster.
The Istio ingress-gateway identifies the respective shoot API Server by its cluster IP address.
Depending on the load-balancing mode, the connection is handled the same way as with SNI:
with L4 load balancing, it is forwarded at TCP layer and TLS is terminated at the API Server;
with L7 load balancing, TLS is terminated at the Istio ingress-gateway and individual requests are distributed among the API Server instances.

Details can be found in [GEP-0008](https://github.com/gardener/enhancements/tree/main/geps/0008-shoot-apiserver-via-sni) and [Kube API server load balancing](../../operations/kube_apiserver_loadbalancing.md).

## Reversed VPN Tunnel

![Reversed VPN](./images/reversed-vpn.png)

As the API Server has to be able to connect to endpoints in the shoot cluster, a VPN connection is established.
This VPN connection is initiated from a VPN client in the shoot cluster.
The VPN client connects to the Istio ingress-gateway and is forwarded to the VPN server in the control-plane namespace of the shoot.
Once the VPN tunnel between the VPN client in the shoot and the VPN server in the seed cluster is established, the API Server can connect to nodes, services and pods in the shoot cluster.

More details can be found in the [usage document](../../development/reversed-vpn-tunnel.md) and [GEP-0014](https://github.com/gardener/enhancements/tree/main/geps/0014-reversed-cluster-vpn).
