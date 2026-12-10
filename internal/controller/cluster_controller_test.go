package controller

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

var _ = Describe("ClusterReconciler", func() {
	It("generates an agent token secret and marks the cluster Pending", func() {
		c := &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "token-test"}}
		Expect(k8sClient.Create(ctx, c)).To(Succeed())

		var s corev1.Secret
		Eventually(func() error {
			return k8sClient.Get(ctx, types.NamespacedName{Namespace: testNamespace, Name: "token-test-agent-token"}, &s)
		}).Should(Succeed())
		Expect(s.Data["token"]).To(HaveLen(64))
		Expect(s.Labels).To(HaveKeyWithValue("k12r.io/cluster", "token-test"))
		Expect(s.OwnerReferences).To(ConsistOf(HaveField("Name", "token-test")))

		Eventually(func(g Gomega) {
			var got v1alpha1.Cluster
			g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "token-test"}, &got)).To(Succeed())
			g.Expect(got.Status.Phase).To(Equal(v1alpha1.ClusterPhasePending))
			g.Expect(got.Status.AgentTokenSecretRef).NotTo(BeNil())
			g.Expect(got.Status.AgentTokenSecretRef.Name).To(Equal("token-test-agent-token"))
		}).Should(Succeed())
	})

	It("uses a provided secret without overwriting or owning it", func() {
		byo := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "byo-token", Namespace: testNamespace},
			Data:       map[string][]byte{"token": []byte("preexisting")},
		}
		Expect(k8sClient.Create(ctx, byo)).To(Succeed())
		c := &v1alpha1.Cluster{
			ObjectMeta: metav1.ObjectMeta{Name: "byo-test"},
			Spec:       v1alpha1.ClusterSpec{AgentTokenSecretRef: &corev1.LocalObjectReference{Name: "byo-token"}},
		}
		Expect(k8sClient.Create(ctx, c)).To(Succeed())

		Eventually(func(g Gomega) {
			var got v1alpha1.Cluster
			g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "byo-test"}, &got)).To(Succeed())
			g.Expect(got.Status.AgentTokenSecretRef).NotTo(BeNil())
			g.Expect(got.Status.AgentTokenSecretRef.Name).To(Equal("byo-token"))
		}).Should(Succeed())

		var s corev1.Secret
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: testNamespace, Name: "byo-token"}, &s)).To(Succeed())
		Expect(string(s.Data["token"])).To(Equal("preexisting"))
		Expect(s.OwnerReferences).To(BeEmpty())
	})
})
