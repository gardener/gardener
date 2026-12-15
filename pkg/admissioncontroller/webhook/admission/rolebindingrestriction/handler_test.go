// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package rolebindingrestriction_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	admissionv1 "k8s.io/api/admission/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/managedfields"
	"k8s.io/apiserver/pkg/authentication/serviceaccount"
	clientauthorizationv1 "k8s.io/client-go/kubernetes/typed/authorization/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/gardener/gardener/pkg/admissioncontroller/webhook/admission/rolebindingrestriction"
	"github.com/gardener/gardener/pkg/apis/core"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	resourcesv1alpha1 "github.com/gardener/gardener/pkg/apis/resources/v1alpha1"
)

var _ = Describe("Handler", func() {
	var (
		ctx = context.Background()

		human  = rbacv1.Subject{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "alice"}
		group  = rbacv1.Subject{Kind: rbacv1.GroupKind, APIGroup: rbacv1.GroupName, Name: "developers"}
		sa     = rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-demo", Name: "controller"}
		saUser = rbacv1.Subject{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "system:serviceaccount:garden-demo:controller"}
		// Service account groups are treated like human subjects.
		saGroup = rbacv1.Subject{Kind: rbacv1.GroupKind, APIGroup: rbacv1.GroupName, Name: "system:serviceaccounts:garden-demo"}

		gcUsername = serviceaccount.MakeUsername(metav1.NamespaceSystem, "generic-garbage-collector")

		secretReaderRules = []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"get"}}}
	)

	for _, operation := range []admissionv1.Operation{admissionv1.Create, admissionv1.Update, admissionv1.Delete} {
		DescribeTable(string(operation)+" RoleBinding",
			func(subject rbacv1.Subject, allowed bool, expectedReviews int) {
				handler, reviewer := newTestHandler()
				oldBinding := testBinding("garden-demo", "Role", "reader")
				newBinding := oldBinding.DeepCopy()
				if operation == admissionv1.Delete {
					oldBinding.Subjects = []rbacv1.Subject{subject}
				} else {
					newBinding.Subjects = []rbacv1.Subject{subject}
				}

				response := handler.Handle(ctx, testRequest("rolebindings", operation, oldBinding, newBinding))
				Expect(response.Allowed).To(Equal(allowed))
				Expect(reviewer.calls).To(Equal(expectedReviews))
			},
			Entry("human", human, false, 1),
			Entry("group", group, false, 1),
			Entry("service account", sa, true, 0),
			Entry("service account username", saUser, true, 0),
			Entry("service account group", saGroup, false, 1),
		)

		DescribeTable(string(operation)+" Role",
			func(binding *rbacv1.RoleBinding, allowed bool) {
				handler, reviewer := newTestHandler(binding)
				oldRole := testRole()
				newRole := oldRole.DeepCopy()
				if operation == admissionv1.Update {
					newRole.Rules = secretReaderRules
				}

				// No TypeMeta: matching must not depend on a decoded Kind.
				response := handler.Handle(ctx, testRequest("roles", operation, oldRole, newRole))
				Expect(response.Allowed).To(Equal(allowed))
				Expect(reviewer.calls).To(Equal(1))
			},
			Entry("human binding", testBinding("garden-demo", "Role", "reader", human), false),
			Entry("service account binding", testBinding("garden-demo", "Role", "reader", sa), true),
			Entry("other namespace", testBinding("garden-other", "Role", "reader", human), true),
			Entry("other role", testBinding("garden-demo", "Role", "other", human), true),
			Entry("cluster role", testBinding("garden-demo", "ClusterRole", "reader", human), true),
			Entry("other API group", func() *rbacv1.RoleBinding {
				binding := testBinding("garden-demo", "Role", "reader", human)
				binding.RoleRef.APIGroup = "other.example"
				return binding
			}(), true),
		)
	}

	It("should require permission to remove humans", func() {
		handler, reviewer := newTestHandler()
		oldBinding := testBinding("garden-demo", "Role", "reader", human)
		newBinding := testBinding("garden-demo", "Role", "reader", sa)

		response := handler.Handle(ctx, testRequest("rolebindings", admissionv1.Update, oldBinding, newBinding))
		Expect(response.Allowed).To(BeFalse())
		Expect(reviewer.calls).To(Equal(1))
	})

	It("should not require permission for unchanged or reordered humans", func() {
		handler, reviewer := newTestHandler()
		oldBinding := testBinding("garden-demo", "Role", "reader", human, group)
		newBinding := testBinding("garden-demo", "Role", "reader", group, human, human, sa)

		response := handler.Handle(ctx, testRequest("rolebindings", admissionv1.Update, oldBinding, newBinding))
		Expect(response.Allowed).To(BeTrue())
		Expect(reviewer.calls).To(BeZero())
	})

	It("should skip authorization for metadata-only Role updates", func() {
		handler, reviewer := newTestHandler()
		oldRole := &rbacv1.Role{}
		newRole := oldRole.DeepCopy()
		newRole.Labels = map[string]string{"example": "value"}

		response := handler.Handle(ctx, testRequest("roles", admissionv1.Update, oldRole, newRole))
		Expect(response.Allowed).To(BeTrue())
		Expect(reviewer.calls).To(BeZero())
	})

	DescribeTable("authorization results",
		func(configure func(*rolebindingrestriction.Handler, *fakeSubjectAccessReviewer), allowed bool, code int) {
			handler, reviewer := newTestHandler()
			configure(handler, reviewer)

			response := handler.Handle(ctx, testRequest("roles", admissionv1.Create, nil, &rbacv1.Role{}))
			Expect(response.Allowed).To(Equal(allowed))
			Expect(response.Result.Code).To(BeEquivalentTo(code))
		},
		Entry("authorized", func(_ *rolebindingrestriction.Handler, r *fakeSubjectAccessReviewer) {
			r.allowed = true
		}, true, http.StatusOK),
		Entry("review failure", func(_ *rolebindingrestriction.Handler, r *fakeSubjectAccessReviewer) {
			r.createError = errors.New("review failed")
		}, false, http.StatusInternalServerError),
		Entry("evaluation failure", func(_ *rolebindingrestriction.Handler, r *fakeSubjectAccessReviewer) {
			r.evaluationError = "evaluation failed"
		}, false, http.StatusInternalServerError),
		Entry("missing Project label", func(h *rolebindingrestriction.Handler, _ *fakeSubjectAccessReviewer) {
			namespace := &corev1.Namespace{}
			Expect(h.APIReader.Get(ctx, client.ObjectKey{Name: "garden-demo"}, namespace)).To(Succeed())
			namespace.Labels = nil
			Expect(h.APIReader.(client.Client).Update(ctx, namespace)).To(Succeed())
		}, false, http.StatusInternalServerError),
	)

	It("should skip listing for authorized Role changes and preserve the review identity", func() {
		handler, reviewer := newTestHandler()
		reviewer.allowed = true
		handler.APIReader = interceptor.NewClient(handler.APIReader.(client.WithWatch), interceptor.Funcs{
			List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
				Fail("unexpected list")
				return nil
			},
		})

		response := handler.Handle(ctx, testRequest("roles", admissionv1.Create, nil, &rbacv1.Role{}))
		Expect(response.Allowed).To(BeTrue())
		Expect(reviewer.lastReview.Spec).To(Equal(authorizationv1.SubjectAccessReviewSpec{
			User:   "alice",
			UID:    "uid",
			Groups: []string{"developers"},
			Extra:  map[string]authorizationv1.ExtraValue{"example": {"value"}},
			ResourceAttributes: &authorizationv1.ResourceAttributes{
				Group:    core.GroupName,
				Resource: "projects",
				Name:     "demo",
				Verb:     core.CustomVerbProjectManageMembers,
			},
		}))
	})

	DescribeTable("CREATE Role with generateName",
		func(subject rbacv1.Subject, allowed bool) {
			handler, reviewer := newTestHandler(testBinding("garden-demo", "Role", "reader", subject))
			role := testRole()
			role.GenerateName = "read"
			req := testRequest("roles", admissionv1.Create, nil, role)
			// The generated name is only set in the object, not in the request.
			req.Name = ""

			response := handler.Handle(ctx, req)
			Expect(response.Allowed).To(Equal(allowed))
			Expect(reviewer.calls).To(Equal(1))
		},
		Entry("human binding", human, false),
		Entry("service account binding", sa, true),
	)

	It("should return an error if listing fails", func() {
		handler, _ := newTestHandler()
		handler.APIReader = interceptor.NewClient(handler.APIReader.(client.WithWatch), interceptor.Funcs{
			List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
				return errors.New("list failed")
			},
		})

		response := handler.Handle(ctx, testRequest("roles", admissionv1.Create, nil, &rbacv1.Role{}))
		Expect(response.Allowed).To(BeFalse())
		Expect(response.Result.Code).To(BeEquivalentTo(http.StatusInternalServerError))
	})

	for _, resource := range []string{"roles", "rolebindings"} {
		Context(resource, func() {
			DescribeTable("should reject malformed objects and unsupported operations",
				func(operation admissionv1.Operation) {
					handler, _ := newTestHandler()

					response := handler.Handle(ctx, testRequest(resource, operation, nil, nil))
					Expect(response.Allowed).To(BeFalse())
					Expect(response.Result.Code).To(BeEquivalentTo(http.StatusBadRequest))
				},
				Entry("create", admissionv1.Create),
				Entry("update", admissionv1.Update),
				Entry("delete", admissionv1.Delete),
				Entry("connect", admissionv1.Connect),
			)

			for _, key := range []string{
				resourcesv1alpha1.KeepObject,
				resourcesv1alpha1.DeleteOnInvalidUpdate,
				resourcesv1alpha1.DeletionPropagationOnInvalidUpdate,
				resourcesv1alpha1.FinalizeDeletionAfter,
			} {
				DescribeTableSubtree("GRM annotation "+key,
					func(subject rbacv1.Subject, authorized bool) {
						DescribeTable("change",
							func(oldAnnotations, newAnnotations map[string]string, changed bool) {
								binding := testBinding("garden-demo", "Role", "reader", subject)
								handler, reviewer := newTestHandler(binding)
								reviewer.allowed = authorized
								oldObject := objectFor(resource, binding)
								oldObject.SetAnnotations(oldAnnotations)
								newObject := oldObject.DeepCopyObject().(client.Object)
								newObject.SetAnnotations(newAnnotations)

								isServiceAccount := subject.Kind == rbacv1.ServiceAccountKind
								expectedReviews := 0
								if changed && (resource == "roles" || !isServiceAccount) {
									expectedReviews = 1
								}

								response := handler.Handle(ctx, testRequest(resource, admissionv1.Update, oldObject, newObject))
								Expect(response.Allowed).To(Equal(!changed || authorized || isServiceAccount))
								Expect(reviewer.calls).To(Equal(expectedReviews))
							},
							Entry("added", nil, map[string]string{key: "true"}, true),
							Entry("modified", map[string]string{key: "true"}, map[string]string{key: "false"}, true),
							Entry("removed", map[string]string{key: "true"}, nil, true),
							Entry("added empty", nil, map[string]string{key: ""}, true),
							Entry("removed empty", map[string]string{key: ""}, nil, true),
							Entry("unchanged", map[string]string{key: "true"}, map[string]string{key: "true"}, false),
							Entry("unrelated", map[string]string{key: "true"}, map[string]string{key: "true", "example.com/unrelated": "value"}, false),
						)
					},
					Entry("human denied", human, false),
					Entry("human authorized", human, true),
					Entry("service account", sa, false),
				)
			}

			DescribeTable("lifecycle-relevant metadata changes",
				func(subject rbacv1.Subject, authorized bool, mutate func(client.Object)) {
					binding := testBinding("garden-demo", "Role", "reader", subject)
					handler, reviewer := newTestHandler(binding)
					reviewer.allowed = authorized
					oldObject := objectFor(resource, binding)
					newObject := oldObject.DeepCopyObject().(client.Object)
					mutate(newObject)

					isServiceAccount := subject.Kind == rbacv1.ServiceAccountKind
					expectedReviews := 0
					if resource == "roles" || !isServiceAccount {
						expectedReviews = 1
					}

					response := handler.Handle(ctx, testRequest(resource, admissionv1.Update, oldObject, newObject))
					Expect(response.Allowed).To(Equal(authorized || isServiceAccount))
					Expect(reviewer.calls).To(Equal(expectedReviews))
				},
				Entry("finalizers, human denied", human, false, func(o client.Object) { o.SetFinalizers([]string{"example.com/finalizer"}) }),
				Entry("finalizers, human authorized", human, true, func(o client.Object) { o.SetFinalizers([]string{"example.com/finalizer"}) }),
				Entry("finalizers, service account", sa, false, func(o client.Object) { o.SetFinalizers([]string{"example.com/finalizer"}) }),
				Entry("garden role label, human denied", human, false, func(o client.Object) { o.SetLabels(map[string]string{v1beta1constants.GardenRole: v1beta1constants.LabelExtensionProjectRole}) }),
				Entry("garden role label, human authorized", human, true, func(o client.Object) { o.SetLabels(map[string]string{v1beta1constants.GardenRole: v1beta1constants.LabelExtensionProjectRole}) }),
				Entry("garden role label, service account", sa, false, func(o client.Object) { o.SetLabels(map[string]string{v1beta1constants.GardenRole: v1beta1constants.LabelExtensionProjectRole}) }),
				Entry("project name label, human denied", human, false, func(o client.Object) { o.SetLabels(map[string]string{v1beta1constants.ProjectName: "demo"}) }),
				Entry("project name label, human authorized", human, true, func(o client.Object) { o.SetLabels(map[string]string{v1beta1constants.ProjectName: "demo"}) }),
				Entry("project name label, service account", sa, false, func(o client.Object) { o.SetLabels(map[string]string{v1beta1constants.ProjectName: "demo"}) }),
			)

			DescribeTable("DELETECOLLECTION",
				func(subject rbacv1.Subject, authorized, allowed bool) {
					binding := testBinding("garden-demo", "Role", "reader", subject)
					handler, reviewer := newTestHandler(binding)
					reviewer.allowed = authorized
					req := testRequest(resource, admissionv1.Delete, objectFor(resource, binding), nil)
					// DELETECOLLECTION retains the collection request's empty name for each object.
					req.Name = ""

					expectedReviews := 1
					if resource == "rolebindings" && subject.Kind == rbacv1.ServiceAccountKind {
						expectedReviews = 0
					}

					response := handler.Handle(ctx, req)
					Expect(response.Allowed).To(Equal(allowed))
					if !allowed {
						Expect(response.Result.Code).To(BeEquivalentTo(http.StatusForbidden))
					}
					Expect(reviewer.calls).To(Equal(expectedReviews))
				},
				Entry("human", human, false, false),
				Entry("group", group, false, false),
				Entry("service account", sa, false, true),
				Entry("authorized human", human, true, true),
			)

			DescribeTable("garbage collector owner reference and finalizer updates",
				func(username string, mutate func(client.Object), allowed bool) {
					binding := testBinding("garden-demo", "Role", "reader", human)
					oldObject := objectFor(resource, binding)
					var emptyObject client.Object = &rbacv1.RoleBinding{}
					kind := "RoleBinding"
					if resource == "roles" {
						emptyObject = &rbacv1.Role{}
						kind = "Role"
					}
					gvk := rbacv1.SchemeGroupVersion.WithKind(kind)
					oldObject.GetObjectKind().SetGroupVersionKind(gvk)
					emptyObject.GetObjectKind().SetGroupVersionKind(gvk)
					oldObject.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: "v1", Kind: "ConfigMap", Name: "owner", UID: "owner-uid"}})
					oldObject.SetFinalizers([]string{metav1.FinalizerDeleteDependents})

					scheme := runtime.NewScheme()
					Expect(rbacv1.AddToScheme(scheme)).To(Succeed())
					fieldManager, err := managedfields.NewDefaultFieldManager(
						managedfields.NewDeducedTypeConverter(), scheme, scheme, scheme,
						gvk, rbacv1.SchemeGroupVersion, "", nil,
					)
					Expect(err).NotTo(HaveOccurred())
					createdObject, err := fieldManager.Update(emptyObject, oldObject, "creator")
					Expect(err).NotTo(HaveOccurred())
					oldObject = createdObject.(client.Object)
					newObject := oldObject.DeepCopyObject().(client.Object)
					if mutate != nil {
						mutate(newObject)
					} else {
						newObject.SetOwnerReferences(nil)
					}
					// The API server updates managed fields before validating the GC's patch.
					updatedObject, err := fieldManager.Update(oldObject, newObject, "kube-controller-manager")
					Expect(err).NotTo(HaveOccurred())
					newObject = updatedObject.(client.Object)
					Expect(oldObject.GetManagedFields()).NotTo(BeEmpty())
					Expect(newObject.GetManagedFields()).NotTo(Equal(oldObject.GetManagedFields()))

					handler, reviewer := newTestHandler(binding)
					req := testRequest(resource, admissionv1.Update, oldObject, newObject)
					req.UserInfo.Username = username
					// Membership in the GC's namespace group alone must not grant the exception.
					req.UserInfo.Groups = []string{serviceaccount.AllServiceAccountsGroup, serviceaccount.MakeNamespaceGroupName(metav1.NamespaceSystem), "system:authenticated"}

					response := handler.Handle(ctx, req)
					Expect(response.Allowed).To(Equal(allowed))
					if allowed {
						Expect(reviewer.calls).To(BeZero())
					} else {
						Expect(response.Result.Code).To(BeEquivalentTo(http.StatusForbidden))
						Expect(reviewer.calls).To(Equal(1))
					}
				},
				Entry("owner references only", gcUsername, nil, true),
				Entry("finalizers only", gcUsername, func(object client.Object) {
					object.SetFinalizers(nil)
				}, true),
				Entry("other namespace", serviceaccount.MakeUsername("garden-demo", "generic-garbage-collector"), nil, false),
				Entry("other service account", gcUsername+"-other", nil, false),
				Entry("namespace controller", serviceaccount.MakeUsername(metav1.NamespaceSystem, "namespace-controller"), nil, false),
				Entry("human", "alice", nil, false),
				Entry("also changes labels", gcUsername, func(object client.Object) {
					object.SetOwnerReferences(nil)
					object.SetLabels(map[string]string{"example": "value"})
				}, false),
				Entry("also changes annotations", gcUsername, func(object client.Object) {
					object.SetOwnerReferences(nil)
					object.SetAnnotations(map[string]string{"example": "value"})
				}, false),
				Entry("also changes rules or subjects", gcUsername, func(object client.Object) {
					object.SetOwnerReferences(nil)
					switch object := object.(type) {
					case *rbacv1.Role:
						object.Rules = secretReaderRules
					case *rbacv1.RoleBinding:
						object.Subjects = append(object.Subjects, rbacv1.Subject{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "bob"})
					}
				}, false),
			)

			for _, controller := range []string{"namespace-controller", "generic-garbage-collector"} {
				for _, operation := range []admissionv1.Operation{admissionv1.Create, admissionv1.Update, admissionv1.Delete} {
					DescribeTable(string(operation)+" cleanup exception for "+controller,
						func(username string, exempt bool) {
							binding := testBinding("garden-demo", "Role", "reader", human)
							handler, reviewer := newTestHandler(binding)

							var oldObject, newObject client.Object
							if resource == "roles" {
								newRole := testRole()
								newRole.Rules = secretReaderRules
								oldObject, newObject = testRole(), newRole
							} else {
								oldBinding := binding.DeepCopy()
								if operation != admissionv1.Delete {
									oldBinding.Subjects = nil
								}
								oldObject, newObject = oldBinding, binding
							}
							req := testRequest(resource, operation, oldObject, newObject)
							req.UserInfo.Username = username
							// Sharing the controllers' namespace group must not grant an exemption.
							req.UserInfo.Groups = []string{serviceaccount.MakeNamespaceGroupName(metav1.NamespaceSystem)}

							allowed := exempt && operation == admissionv1.Delete
							expectedReviews := 1
							if allowed {
								expectedReviews = 0
							}

							response := handler.Handle(ctx, req)
							Expect(response.Allowed).To(Equal(allowed))
							Expect(reviewer.calls).To(Equal(expectedReviews))
						},
						Entry("controller", serviceaccount.MakeUsername(metav1.NamespaceSystem, controller), true),
						Entry("other namespace", serviceaccount.MakeUsername("garden-demo", controller), false),
						Entry("other service account", serviceaccount.MakeUsername(metav1.NamespaceSystem, controller+"-other"), false),
						Entry("human", controller, false),
					)
				}
			}
		})
	}
})

func testRole() *rbacv1.Role {
	return &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: "reader", Namespace: "garden-demo"}}
}

// objectFor returns a copy of the binding, or the Role it references if resource is "roles".
func objectFor(resource string, binding *rbacv1.RoleBinding) client.Object {
	if resource == "roles" {
		return testRole()
	}
	return binding.DeepCopy()
}

func newTestHandler(objects ...client.Object) (*rolebindingrestriction.Handler, *fakeSubjectAccessReviewer) {
	scheme := runtime.NewScheme()
	Expect(corev1.AddToScheme(scheme)).To(Succeed())
	Expect(rbacv1.AddToScheme(scheme)).To(Succeed())
	objects = append(objects, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name: "garden-demo", Labels: map[string]string{v1beta1constants.ProjectName: "demo"},
	}})
	reviewer := &fakeSubjectAccessReviewer{}
	return &rolebindingrestriction.Handler{
		Logger: logr.Discard(), Decoder: admission.NewDecoder(scheme),
		APIReader:             fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build(),
		SubjectAccessReviewer: reviewer,
	}, reviewer
}

func testBinding(namespace, kind, name string, subjects ...rbacv1.Subject) *rbacv1.RoleBinding {
	return &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "binding", Namespace: namespace},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: kind, Name: name},
		Subjects:   subjects,
	}
}

func testRequest(resource string, operation admissionv1.Operation, oldObject, newObject runtime.Object) admission.Request {
	req := admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
		Resource:  metav1.GroupVersionResource{Group: rbacv1.GroupName, Version: "v1", Resource: resource},
		Namespace: "garden-demo", Name: "reader", Operation: operation,
		UserInfo: authenticationv1.UserInfo{Username: "alice", UID: "uid", Groups: []string{"developers"}, Extra: map[string]authenticationv1.ExtraValue{"example": {"value"}}},
	}}
	encode := func(object runtime.Object) runtime.RawExtension {
		if object == nil {
			return runtime.RawExtension{}
		}
		raw, err := json.Marshal(object)
		Expect(err).NotTo(HaveOccurred())
		return runtime.RawExtension{Raw: raw}
	}
	if operation != admissionv1.Create {
		req.OldObject = encode(oldObject)
	}
	if operation != admissionv1.Delete {
		req.Object = encode(newObject)
	}
	return req
}

type fakeSubjectAccessReviewer struct {
	clientauthorizationv1.SubjectAccessReviewInterface

	allowed         bool
	evaluationError string
	createError     error
	lastReview      *authorizationv1.SubjectAccessReview
	calls           int
}

func (f *fakeSubjectAccessReviewer) Create(_ context.Context, review *authorizationv1.SubjectAccessReview, _ metav1.CreateOptions) (*authorizationv1.SubjectAccessReview, error) {
	f.calls++
	f.lastReview = review.DeepCopy()
	if f.createError != nil {
		return nil, f.createError
	}
	result := review.DeepCopy()
	result.Status = authorizationv1.SubjectAccessReviewStatus{Allowed: f.allowed, EvaluationError: f.evaluationError}
	return result, nil
}
