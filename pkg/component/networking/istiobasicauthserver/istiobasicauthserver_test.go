// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package istiobasicauthserver_test

import (
	"context"
	"slices"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	istioapinetworkingv1beta1 "istio.io/api/networking/v1beta1"
	istionetworkingv1beta1 "istio.io/client-go/pkg/apis/networking/v1beta1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	resourcesv1alpha1 "github.com/gardener/gardener/pkg/apis/resources/v1alpha1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	comp "github.com/gardener/gardener/pkg/component"
	. "github.com/gardener/gardener/pkg/component/networking/istiobasicauthserver"
	"github.com/gardener/gardener/pkg/resourcemanager/controller/garbagecollector/references"
	"github.com/gardener/gardener/pkg/utils/retry"
	retryfake "github.com/gardener/gardener/pkg/utils/retry/fake"
	secretsmanager "github.com/gardener/gardener/pkg/utils/secrets/manager"
	fakesecretsmanager "github.com/gardener/gardener/pkg/utils/secrets/manager/fake"
	"github.com/gardener/gardener/pkg/utils/test"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("IstioBasicAuthServer", func() {
	var (
		ctx = context.Background()

		managedResourceName = "istio-basic-auth-server"
		namespace           = "some-namespace"
		image               = "some-image:some-tag"
		priorityClassName   = "some-priority-class"
		secret1             = "first-secret"
		secret2             = "second-secret"
		prefix1             = "first"
		prefix2             = "second"
		prefix3             = "third"
		host1               = prefix1 + ".long.domain.name"
		host2               = prefix2 + ".even.longer.domain.name"
		host3               = prefix3 + ".domain.name"

		c                 client.Client
		apiReader         client.Client
		component         comp.DeployWaiter
		fakeSecretManager secretsmanager.Interface
		values            Values

		managedResource       *resourcesv1alpha1.ManagedResource
		managedResourceSecret *corev1.Secret

		deployment = func(isGarden bool, prefixToSecret []prefixToSecretMapping) string {
			volumes := ""
			volumeMounts := ""

			slices.SortFunc(prefixToSecret, func(a, b prefixToSecretMapping) int {
				return strings.Compare(a.prefix, b.prefix)
			})

			for _, entry := range prefixToSecret {
				prefix := entry.prefix
				secret := entry.secret
				volumes += `      - name: ` + prefix + `
        secret:
          items:
          - key: auth
            path: ` + prefix + `
          secretName: ` + secret + `
`
				volumeMounts += `        - mountPath: /secrets/` + prefix + `
          name: ` + prefix + `
          subPath: ` + prefix + `
`
			}
			if len(volumes) == 0 {
				volumes += `      - emptyDir: {}
        name: empty-secrets-folder
`
				volumeMounts += `        - mountPath: /secrets
          name: empty-secrets-folder
`
			}
			prefix := ""
			if isGarden {
				prefix = "virtual-garden-"
			}
			return `apiVersion: apps/v1
kind: Deployment
metadata:
  labels:
    app: ` + prefix + `istio-basic-auth-server
  name: ` + prefix + `istio-basic-auth-server
  namespace: some-namespace
spec:
  replicas: 1
  revisionHistoryLimit: 2
  selector:
    matchLabels:
      app: ` + prefix + `istio-basic-auth-server
  strategy:
    type: RollingUpdate
  template:
    metadata:
      labels:
        app: ` + prefix + `istio-basic-auth-server
    spec:
      automountServiceAccountToken: false
      containers:
      - args:
        - --grpc-reflection
        image: some-image:some-tag
        imagePullPolicy: IfNotPresent
        livenessProbe:
          failureThreshold: 2
          periodSeconds: 10
          successThreshold: 1
          tcpSocket:
            port: 10000
          timeoutSeconds: 5
        name: istio-basic-auth-server
        ports:
        - containerPort: 10000
          name: grpc
        readinessProbe:
          failureThreshold: 2
          periodSeconds: 10
          successThreshold: 1
          tcpSocket:
            port: 10000
          timeoutSeconds: 5
        resources:
          requests:
            cpu: 5m
            memory: 16Mi
        securityContext:
          allowPrivilegeEscalation: false
          capabilities:
            drop:
            - ALL
        volumeMounts:
` + volumeMounts + `        - mountPath: /tls
          name: tls-server-certificate
          readOnly: true
      priorityClassName: some-priority-class
      securityContext:
        fsGroup: 65532
        runAsGroup: 65532
        runAsNonRoot: true
        runAsUser: 65532
      volumes:
` + volumes + `      - name: tls-server-certificate
        secret:
          secretName: ` + prefix + `istio-basic-auth-server
status: {}
`
		}
		destinationRule = func(isGarden bool) string {
			prefix := ""
			if isGarden {
				prefix = "virtual-garden-"
			}
			return `apiVersion: networking.istio.io/v1beta1
kind: DestinationRule
metadata:
  labels:
    app: ` + prefix + `istio-basic-auth-server
  name: ` + prefix + `istio-basic-auth-server
  namespace: some-namespace
spec:
  exportTo:
  - ` + prefix + `istio-ingress
  host: ` + prefix + `istio-basic-auth-server.some-namespace.svc.cluster.local
  trafficPolicy:
    connectionPool:
      tcp:
        maxConnectionDuration: 86400s
        tcpKeepalive:
          interval: 30s
          probes: 5
          time: 60s
    loadBalancer:
      simple: LEAST_REQUEST
    tls:
      credentialName: some-namespace-ca-` + prefix + `istio-basic-auth-server
      mode: SIMPLE
      sni: ` + prefix + `istio-basic-auth-server.some-namespace.svc.cluster.local
status: {}
`
		}
		envoyFilter = func(isGarden bool, hosts ...string) string {
			prefix := ""
			if isGarden {
				prefix = "virtual-garden-"
			}
			spec := ` {}
`
			if len(hosts) > 0 {
				spec = `
  configPatches:
`
				for _, host := range hosts {
					spec += `  - applyTo: HTTP_FILTER
    match:
      context: GATEWAY
      listener:
        filterChain:
          filter:
            name: envoy.filters.network.http_connection_manager
          sni: ` + host + `
        portNumber: 9443
    patch:
      filterClass: AUTHZ
      operation: INSERT_BEFORE
      value:
        name: envoy.filters.http.ext_authz
        typed_config:
          '@type': type.googleapis.com/envoy.extensions.filters.http.ext_authz.v3.ExtAuthz
          grpc_service:
            envoy_grpc:
              cluster_name: outbound|10000||` + prefix + `istio-basic-auth-server.some-namespace.svc.cluster.local
            timeout: 2s
          transport_api_version: V3
`
				}
			}
			return `apiVersion: networking.istio.io/v1alpha3
kind: EnvoyFilter
metadata:
  name: some-namespace-` + prefix + `istio-basic-auth-server
  namespace: ` + prefix + `istio-ingress
  ownerReferences:
  - apiVersion: v1
    blockOwnerDeletion: true
    controller: true
    kind: Namespace
    name: some-namespace
    uid: ""
spec:` + spec + `status: {}
`
		}
		service = func(isGarden bool) string {
			prefix := ""
			if isGarden {
				prefix = "virtual-garden-"
			}
			return `apiVersion: v1
kind: Service
metadata:
  annotations:
    networking.istio.io/exportTo: ` + prefix + `istio-ingress
    networking.resources.gardener.cloud/namespace-selectors: '[{"matchLabels":{"gardener.cloud/role":"istio-ingress"}}]'
  name: ` + prefix + `istio-basic-auth-server
  namespace: some-namespace
spec:
  ports:
  - name: grpc
    port: 10000
    targetPort: 10000
  selector:
    app: ` + prefix + `istio-basic-auth-server
status:
  loadBalancer: {}
`
		}
		vpa = func(isGarden bool) string {
			prefix := ""
			if isGarden {
				prefix = "virtual-garden-"
			}
			return `apiVersion: autoscaling.k8s.io/v1
kind: VerticalPodAutoscaler
metadata:
  labels:
    app: ` + prefix + `istio-basic-auth-server
  name: ` + prefix + `istio-basic-auth-server
  namespace: some-namespace
spec:
  resourcePolicy:
    containerPolicies:
    - containerName: istio-basic-auth-server
      controlledValues: RequestsOnly
  targetRef:
    apiVersion: apps/v1
    kind: Deployment
    name: ` + prefix + `istio-basic-auth-server
  updatePolicy:
    updateMode: InPlaceOrRecreate
status: {}
`
		}
		tlsSecretInIstioNamespaceMeta = func(isGarden bool) metav1.ObjectMeta {
			prefix := ""
			if isGarden {
				prefix = "virtual-garden-"
			}
			return metav1.ObjectMeta{
				Name:      "some-namespace-ca-" + prefix + "istio-basic-auth-server",
				Namespace: prefix + "istio-ingress",
				Labels: map[string]string{
					"app": prefix + "istio-basic-auth-server",
				},
				OwnerReferences: []metav1.OwnerReference{{
					APIVersion:         "v1",
					BlockOwnerDeletion: new(true),
					Controller:         new(true),
					Kind:               "Namespace",
					Name:               "some-namespace",
					UID:                "",
				}},
			}
		}
		dummyVirtualService = &istionetworkingv1beta1.VirtualService{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "dummy-virtual-service",
				Namespace: namespace,
				Labels:    map[string]string{"app": "dummy"},
			},
		}
		virtualServiceWithManagedSecret = &istionetworkingv1beta1.VirtualService{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "vs-with-managed-secret",
				Namespace: namespace,
				Labels: map[string]string{
					"app": "dummy",
					"reference.gardener.cloud/basic-auth-secret-name":    secret1,
					"reference.gardener.cloud/basic-auth-secret-managed": "true",
				},
			},
			Spec: istioapinetworkingv1beta1.VirtualService{
				Hosts: []string{host1},
			},
		}
		virtualServiceWithVerbatimSecret = &istionetworkingv1beta1.VirtualService{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "vs-with-verbatim-secret",
				Namespace: namespace,
				Labels: map[string]string{
					"app": "dummy",
					"reference.gardener.cloud/basic-auth-secret-name":    secret2,
					"reference.gardener.cloud/basic-auth-secret-managed": "false",
				},
			},
			Spec: istioapinetworkingv1beta1.VirtualService{
				Hosts: []string{host2, host3},
			},
		}
	)

	BeforeEach(func() {
		c = fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).Build()
		fakeSecretManager = fakesecretsmanager.New(c, namespace)
		Expect(c.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "ca-istio-basic-auth-server", Namespace: namespace}})).To(Succeed())
		Expect(c.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "ca-virtual-garden-istio-basic-auth-server", Namespace: namespace}})).To(Succeed())

		apiReader = fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).Build()

		values = Values{
			Image:                        image,
			PriorityClassName:            priorityClassName,
			Replicas:                     int32(1),
			SigningCA:                    "ca-istio-basic-auth-server",
			IstioIngressGatewayNamespace: "istio-ingress",
		}
		component = New(c, apiReader, namespace, fakeSecretManager, values)

		managedResource = &resourcesv1alpha1.ManagedResource{
			ObjectMeta: metav1.ObjectMeta{
				Name:      managedResourceName,
				Namespace: namespace,
			},
		}
		managedResourceSecret = &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "managedresource-" + managedResource.Name,
				Namespace: namespace,
			},
		}
	})

	Describe("#Deploy", func() {
		var (
			nonSecretManifests []string
			secretManifests    []*corev1.Secret
		)

		JustBeforeEach(func() {
			if values.IsGardenCluster {
				managedResource.Name = "virtual-garden-" + managedResourceName
				managedResourceSecret.Name = "managedresource-" + managedResource.Name
			}
			Expect(c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}})).To(Succeed())
			Expect(c.Get(ctx, client.ObjectKeyFromObject(managedResource), managedResource)).To(BeNotFoundError())
			Expect(component.Deploy(ctx)).To(Succeed())

			Expect(c.Get(ctx, client.ObjectKeyFromObject(managedResource), managedResource)).To(Succeed())
			expectedMr := &resourcesv1alpha1.ManagedResource{
				ObjectMeta: metav1.ObjectMeta{
					Name:            managedResource.Name,
					Namespace:       managedResource.Namespace,
					Labels:          map[string]string{"gardener.cloud/role": "seed-system-component"},
					ResourceVersion: "1",
				},
				Spec: resourcesv1alpha1.ManagedResourceSpec{
					Class: new("seed"),
					SecretRefs: []corev1.LocalObjectReference{{
						Name: managedResource.Spec.SecretRefs[0].Name,
					}},
					KeepObjects: new(false),
				},
			}
			utilruntime.Must(references.InjectAnnotations(expectedMr))
			Expect(managedResource).To(DeepEqual(expectedMr))

			managedResourceSecret.Name = managedResource.Spec.SecretRefs[0].Name
			Expect(c.Get(ctx, client.ObjectKeyFromObject(managedResourceSecret), managedResourceSecret)).To(Succeed())
			Expect(managedResourceSecret.Type).To(Equal(corev1.SecretTypeOpaque))
			Expect(managedResourceSecret.Immutable).To(Equal(new(true)))
			Expect(managedResourceSecret.Labels["resources.gardener.cloud/garbage-collectable-reference"]).To(Equal("true"))

			manifests, err := test.ExtractManifestsFromManagedResourceData(managedResourceSecret.Data)
			Expect(err).NotTo(HaveOccurred())
			nonSecretManifests, secretManifests = filterManifests(manifests)
		})

		testManifests := func(isGarden bool, prefixToSecret []prefixToSecretMapping, hosts ...string) {
			expectedManifests := []string{
				deployment(isGarden, prefixToSecret),
				destinationRule(isGarden),
				envoyFilter(isGarden, hosts...),
				service(isGarden),
				vpa(isGarden),
			}
			Expect(nonSecretManifests).To(ConsistOf(expectedManifests))
			Expect(secretManifests).To(HaveLen(1))
			Expect(secretManifests[0].ObjectMeta).To(Equal(tlsSecretInIstioNamespaceMeta(isGarden)))
		}

		Context("When no corresponding secrets exist", func() {
			Context("Shoot or Seed", func() {
				It("should successfully deploy the resources", func() {
					testManifests(false, []prefixToSecretMapping{})
				})
			})

			Context("Garden", func() {
				BeforeEach(func() {
					values.IsGardenCluster = true
					values.SigningCA = "ca-virtual-garden-istio-basic-auth-server"
					values.IstioIngressGatewayNamespace = "virtual-garden-istio-ingress"
					component = New(c, apiReader, namespace, fakeSecretManager, values)
				})

				It("should successfully deploy the resources", func() {
					testManifests(true, []prefixToSecretMapping{})
				})
			})
		})

		Context("With secrets present", func() {
			createVirtualServices := func(basicAuthServerName string) {
				create := func(vs *istionetworkingv1beta1.VirtualService) {
					vs.Labels["reference.gardener.cloud/basic-auth-server-name"] = basicAuthServerName
					Expect(c.Create(ctx, vs.DeepCopy())).To(Succeed())
					Expect(apiReader.Create(ctx, vs.DeepCopy())).To(Succeed())
				}

				Expect(c.Create(ctx, dummyVirtualService.DeepCopy())).To(Succeed())
				Expect(c.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: secret1, Namespace: namespace}})).To(Succeed())

				create(virtualServiceWithManagedSecret.DeepCopy())
				create(virtualServiceWithVerbatimSecret.DeepCopy())
			}

			Context("Shoot or Seed", func() {
				BeforeEach(func() {
					createVirtualServices("istio-basic-auth-server")
				})

				It("should successfully deploy the resources", func() {
					testManifests(false, []prefixToSecretMapping{
						{prefix1, secret1},
						{prefix2, secret2},
						{prefix3, secret2},
					}, host1, host2, host3)
				})
			})

			Context("Garden", func() {
				BeforeEach(func() {
					createVirtualServices("virtual-garden-istio-basic-auth-server")
					values.IsGardenCluster = true
					values.SigningCA = "ca-virtual-garden-istio-basic-auth-server"
					values.IstioIngressGatewayNamespace = "virtual-garden-istio-ingress"
					component = New(c, apiReader, namespace, fakeSecretManager, values)
				})

				It("should successfully deploy the resources", func() {
					testManifests(true, []prefixToSecretMapping{
						{prefix1, secret1},
						{prefix2, secret2},
						{prefix3, secret2},
					}, host1, host2, host3)
				})
			})
		})

		Context("With stale secret references", func() {
			Context("unmanaged secret", func() {
				BeforeEach(func() {
					staleVS := virtualServiceWithVerbatimSecret.DeepCopy()
					staleVS.Labels["reference.gardener.cloud/basic-auth-server-name"] = "istio-basic-auth-server"
					staleVS.Labels["reference.gardener.cloud/basic-auth-secret-name"] = "stale-secret"
					Expect(c.Create(ctx, staleVS)).To(Succeed())

					updatedVS := virtualServiceWithVerbatimSecret.DeepCopy()
					updatedVS.Labels["reference.gardener.cloud/basic-auth-server-name"] = "istio-basic-auth-server"
					updatedVS.Labels["reference.gardener.cloud/basic-auth-secret-name"] = "correct-secret-from-api-reader"
					Expect(apiReader.Create(ctx, updatedVS)).To(Succeed())

					component = New(c, apiReader, namespace, fakeSecretManager, values)
				})

				It("should resolve the secret name from the api reader instead of the stale cached label", func() {
					testManifests(false, []prefixToSecretMapping{
						{prefix2, "correct-secret-from-api-reader"},
						{prefix3, "correct-secret-from-api-reader"},
					}, host2, host3)
				})
			})

			Context("managed secret", func() {
				BeforeEach(func() {
					Expect(c.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: secret1, Namespace: namespace}})).To(Succeed())

					managedVS := virtualServiceWithManagedSecret.DeepCopy()
					managedVS.Labels["reference.gardener.cloud/basic-auth-server-name"] = "istio-basic-auth-server"
					Expect(c.Create(ctx, managedVS)).To(Succeed())

					unmanagedVS := virtualServiceWithManagedSecret.DeepCopy()
					unmanagedVS.Labels["reference.gardener.cloud/basic-auth-server-name"] = "istio-basic-auth-server"
					unmanagedVS.Labels["reference.gardener.cloud/basic-auth-secret-name"] = "wrong-secret-from-api-reader"
					Expect(apiReader.Create(ctx, unmanagedVS)).To(Succeed())

					component = New(c, apiReader, namespace, fakeSecretManager, values)
				})

				It("should resolve the secret name from the secrets manager and ignore the api reader", func() {
					testManifests(false, []prefixToSecretMapping{
						{prefix1, secret1},
					}, host1)
				})
			})
		})
	})

	Context("When secret references are misconfigured", func() {
		BeforeEach(func() {
			Expect(c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}})).To(Succeed())
		})

		It("should fail when the managed label has a non-boolean value", func() {
			vs := virtualServiceWithManagedSecret.DeepCopy()
			vs.Labels["reference.gardener.cloud/basic-auth-server-name"] = "istio-basic-auth-server"
			vs.Labels["reference.gardener.cloud/basic-auth-secret-managed"] = "invalid"
			Expect(c.Create(ctx, vs)).To(Succeed())

			Expect(component.Deploy(ctx)).To(MatchError(`failed to calculate configuration for istio-basic-auth-server: failed to parse label "reference.gardener.cloud/basic-auth-secret-managed" of virtual service "vs-with-managed-secret": strconv.ParseBool: parsing "invalid": invalid syntax`))
		})

		It("should fail when the secret is managed but not found in the secrets manager", func() {
			vs := virtualServiceWithManagedSecret.DeepCopy()
			vs.Labels["reference.gardener.cloud/basic-auth-server-name"] = "istio-basic-auth-server"
			vs.Labels["reference.gardener.cloud/basic-auth-secret-name"] = "nonexistent-secret"
			Expect(c.Create(ctx, vs)).To(Succeed())

			Expect(component.Deploy(ctx)).To(MatchError(`failed to calculate configuration for istio-basic-auth-server: failed to find secret "nonexistent-secret" referenced by virtual service "vs-with-managed-secret" in the secrets manager`))
		})

		It("should fail when the secret is unmanaged but the virtual service is not found by the api reader", func() {
			vs := virtualServiceWithVerbatimSecret.DeepCopy()
			vs.Labels["reference.gardener.cloud/basic-auth-server-name"] = "istio-basic-auth-server"
			Expect(c.Create(ctx, vs)).To(Succeed())

			Expect(component.Deploy(ctx)).To(MatchError(`failed to calculate configuration for istio-basic-auth-server: failed to get virtual service "vs-with-verbatim-secret": virtualservices.networking.istio.io "vs-with-verbatim-secret" not found`))
		})
	})

	Describe("#Destroy", func() {
		It("should successfully destroy all resources", func() {
			Expect(c.Create(ctx, managedResource)).To(Succeed())
			Expect(c.Create(ctx, managedResourceSecret)).To(Succeed())

			Expect(c.Get(ctx, client.ObjectKeyFromObject(managedResource), managedResource)).To(Succeed())
			Expect(c.Get(ctx, client.ObjectKeyFromObject(managedResourceSecret), managedResourceSecret)).To(Succeed())

			Expect(component.Destroy(ctx)).To(Succeed())

			Expect(c.Get(ctx, client.ObjectKeyFromObject(managedResource), managedResource)).To(BeNotFoundError())
			Expect(c.Get(ctx, client.ObjectKeyFromObject(managedResourceSecret), managedResourceSecret)).To(BeNotFoundError())
		})
	})

	Context("waiting functions", func() {
		var fakeOps *retryfake.Ops

		BeforeEach(func() {
			component = New(c, apiReader, namespace, fakeSecretManager, values)
			fakeOps = &retryfake.Ops{MaxAttempts: 1}
			DeferCleanup(test.WithVars(
				&retry.Until, fakeOps.Until,
				&retry.UntilTimeout, fakeOps.UntilTimeout,
			))
		})

		Describe("#Wait", func() {
			It("should fail because reading the ManagedResource fails", func() {
				Expect(component.Wait(ctx)).To(MatchError(ContainSubstring("not found")))
			})

			It("should fail because the ManagedResource doesn't become healthy", func() {
				fakeOps.MaxAttempts = 2

				Expect(c.Create(ctx, &resourcesv1alpha1.ManagedResource{
					ObjectMeta: metav1.ObjectMeta{
						Name:       managedResourceName,
						Namespace:  namespace,
						Generation: 1,
					},
					Status: resourcesv1alpha1.ManagedResourceStatus{
						ObservedGeneration: 1,
						Conditions: []gardencorev1beta1.Condition{
							{
								Type:   resourcesv1alpha1.ResourcesApplied,
								Status: gardencorev1beta1.ConditionFalse,
							},
							{
								Type:   resourcesv1alpha1.ResourcesHealthy,
								Status: gardencorev1beta1.ConditionFalse,
							},
						},
					},
				})).To(Succeed())

				Expect(component.Wait(ctx)).To(MatchError(ContainSubstring("is not healthy")))
			})

			It("should fail because the ManagedResource is still progressing", func() {
				fakeOps.MaxAttempts = 2

				Expect(c.Create(ctx, &resourcesv1alpha1.ManagedResource{
					ObjectMeta: metav1.ObjectMeta{
						Name:       managedResourceName,
						Namespace:  namespace,
						Generation: 1,
					},
					Status: resourcesv1alpha1.ManagedResourceStatus{
						ObservedGeneration: 1,
						Conditions: []gardencorev1beta1.Condition{
							{
								Type:   resourcesv1alpha1.ResourcesApplied,
								Status: gardencorev1beta1.ConditionTrue,
							},
							{
								Type:   resourcesv1alpha1.ResourcesHealthy,
								Status: gardencorev1beta1.ConditionTrue,
							},
							{
								Type:   resourcesv1alpha1.ResourcesProgressing,
								Status: gardencorev1beta1.ConditionTrue,
							},
						},
					},
				})).To(Succeed())

				Expect(component.Wait(ctx)).To(MatchError(ContainSubstring("still progressing")))
			})

			It("should successfully wait for the managed resource to become healthy and not progressing", func() {
				fakeOps.MaxAttempts = 2

				Expect(c.Create(ctx, &resourcesv1alpha1.ManagedResource{
					ObjectMeta: metav1.ObjectMeta{
						Name:       managedResourceName,
						Namespace:  namespace,
						Generation: 1,
					},
					Status: resourcesv1alpha1.ManagedResourceStatus{
						ObservedGeneration: 1,
						Conditions: []gardencorev1beta1.Condition{
							{
								Type:   resourcesv1alpha1.ResourcesApplied,
								Status: gardencorev1beta1.ConditionTrue,
							},
							{
								Type:   resourcesv1alpha1.ResourcesHealthy,
								Status: gardencorev1beta1.ConditionTrue,
							},
							{
								Type:   resourcesv1alpha1.ResourcesProgressing,
								Status: gardencorev1beta1.ConditionFalse,
							},
						},
					},
				})).To(Succeed())

				Expect(component.Wait(ctx)).To(Succeed())
			})
		})

		Describe("#WaitCleanup", func() {
			It("should fail when the wait for the managed resource deletion times out", func() {
				fakeOps.MaxAttempts = 2

				Expect(c.Create(ctx, managedResource)).To(Succeed())

				Expect(component.WaitCleanup(ctx)).To(MatchError(ContainSubstring("still exists")))
			})

			It("should not return an error when it's already removed", func() {
				Expect(component.WaitCleanup(ctx)).To(Succeed())
			})
		})
	})
})

func filterManifests(manifests []string) (manifestsWithoutSecrets []string, secretManifests []*corev1.Secret) {
	for _, manifest := range manifests {
		secret, _, err := kubernetes.ShootCodec.UniversalDecoder().Decode([]byte(manifest), nil, &corev1.Secret{})
		if err != nil {
			manifestsWithoutSecrets = append(manifestsWithoutSecrets, manifest)
		} else {
			secretManifests = append(secretManifests, secret.(*corev1.Secret))
		}
	}
	return manifestsWithoutSecrets, secretManifests
}

type prefixToSecretMapping struct {
	prefix string
	secret string
}
