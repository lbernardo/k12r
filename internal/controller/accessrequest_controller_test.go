package controller

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

func getAR(name string) func(Gomega) v1alpha1.AccessRequestStatus {
	return func(g Gomega) v1alpha1.AccessRequestStatus {
		var ar v1alpha1.AccessRequest
		g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name}, &ar)).To(Succeed())
		return ar.Status
	}
}

func newAR(name, userName, rp string, d time.Duration) *v1alpha1.AccessRequest {
	return &v1alpha1.AccessRequest{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       v1alpha1.AccessRequestSpec{User: userName, RolePermission: rp, Duration: metav1.Duration{Duration: d}, Reason: "INC-1"},
	}
}

var _ = Describe("AccessRequestReconciler", func() {
	BeforeEach(func() {
		createIgnoreExists(&v1alpha1.RolePermission{
			ObjectMeta: metav1.ObjectMeta{Name: "ar-prod-view"},
			Spec: v1alpha1.RolePermissionSpec{
				Clusters: v1alpha1.ClusterSelection{Names: []string{"ar-prod"}}, Namespaces: []string{"*"}, ClusterRoleRef: "view",
				Requestable: true, MaxRequestDuration: &metav1.Duration{Duration: time.Hour},
			},
		})
		createIgnoreExists(&v1alpha1.RolePermission{
			ObjectMeta: metav1.ObjectMeta{Name: "ar-not-requestable"},
			Spec:       v1alpha1.RolePermissionSpec{Clusters: v1alpha1.ClusterSelection{Names: []string{"ar-prod"}}, Namespaces: []string{"*"}, ClusterRoleRef: "admin"},
		})
		createIgnoreExists(&v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "ar-alice"}, Spec: v1alpha1.UserSpec{Email: "alice@example.com"}})
	})

	It("marks a valid request Pending", func() {
		Expect(k8sClient.Create(ctx, newAR("ar-valid", "ar-alice", "ar-prod-view", 30*time.Minute))).To(Succeed())
		Eventually(getAR("ar-valid")).Should(HaveField("State", v1alpha1.AccessRequestPending))
	})

	It("denies a request longer than maxRequestDuration", func() {
		Expect(k8sClient.Create(ctx, newAR("ar-too-long", "ar-alice", "ar-prod-view", 2*time.Hour))).To(Succeed())
		Eventually(getAR("ar-too-long")).Should(And(
			HaveField("State", v1alpha1.AccessRequestDenied),
			HaveField("Message", ContainSubstring("exceeds maximum")),
		))
	})

	It("denies a request for a non-requestable permission", func() {
		Expect(k8sClient.Create(ctx, newAR("ar-not-req", "ar-alice", "ar-not-requestable", time.Minute))).To(Succeed())
		Eventually(getAR("ar-not-req")).Should(HaveField("Message", ContainSubstring("not requestable")))
	})

	It("denies a request for an unknown user once the grace period ends", func() {
		Expect(k8sClient.Create(ctx, newAR("ar-ghost", "ghost", "ar-prod-view", time.Minute))).To(Succeed())
		Eventually(getAR("ar-ghost")).Should(And(
			HaveField("State", BeEmpty()),
			HaveField("Message", ContainSubstring("waiting")),
		))
		Eventually(getAR("ar-ghost")).Should(And(
			HaveField("State", v1alpha1.AccessRequestDenied),
			HaveField("Message", ContainSubstring(`user "ghost" not found`)),
		))
	})

	It("waits for a RolePermission created after the request", func() {
		Expect(k8sClient.Create(ctx, newAR("ar-late", "ar-alice", "ar-late-view", time.Minute))).To(Succeed())
		Eventually(getAR("ar-late")).Should(HaveField("Message", ContainSubstring(`rolePermission "ar-late-view" not found`)))
		Expect(k8sClient.Create(ctx, &v1alpha1.RolePermission{
			ObjectMeta: metav1.ObjectMeta{Name: "ar-late-view"},
			Spec: v1alpha1.RolePermissionSpec{
				Clusters: v1alpha1.ClusterSelection{Names: []string{"ar-prod"}}, Namespaces: []string{"*"}, ClusterRoleRef: "view",
				Requestable: true, MaxRequestDuration: &metav1.Duration{Duration: time.Hour},
			},
		})).To(Succeed())
		Eventually(getAR("ar-late")).Should(And(
			HaveField("State", v1alpha1.AccessRequestPending),
			HaveField("Message", BeEmpty()),
		))
	})

	It("sets expiresAt on approval and expires the request", func() {
		Expect(k8sClient.Create(ctx, newAR("ar-short", "ar-alice", "ar-prod-view", 2*time.Second))).To(Succeed())
		Eventually(getAR("ar-short")).Should(HaveField("State", v1alpha1.AccessRequestPending))

		Eventually(func() error {
			var ar v1alpha1.AccessRequest
			if err := k8sClient.Get(ctx, types.NamespacedName{Name: "ar-short"}, &ar); err != nil {
				return err
			}
			ar.Status.State = v1alpha1.AccessRequestApproved
			ar.Status.ReviewedBy = "bob"
			return k8sClient.Status().Update(ctx, &ar)
		}).Should(Succeed())

		Eventually(getAR("ar-short")).Should(HaveField("ExpiresAt", Not(BeNil())))
		Eventually(getAR("ar-short")).Should(And(
			HaveField("State", v1alpha1.AccessRequestExpired),
			HaveField("Message", "access expired"),
		))
	})
})
