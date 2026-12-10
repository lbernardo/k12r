package controller

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

var _ = Describe("AccessReconciler", func() {
	It("resolves effective permissions and publishes RBAC, revoking on disable", func() {
		Expect(k8sClient.Create(ctx, &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "acc-dev", Labels: map[string]string{"env": "acc-dev"}}})).To(Succeed())
		Expect(k8sClient.Create(ctx, &v1alpha1.RolePermission{
			ObjectMeta: metav1.ObjectMeta{Name: "acc-dev-edit"},
			Spec: v1alpha1.RolePermissionSpec{
				Clusters:       v1alpha1.ClusterSelection{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "acc-dev"}}},
				Namespaces:     []string{"team-a"},
				ClusterRoleRef: "edit",
			},
		})).To(Succeed())
		Expect(k8sClient.Create(ctx, &v1alpha1.Group{
			ObjectMeta: metav1.ObjectMeta{Name: "acc-devs"},
			Spec:       v1alpha1.GroupSpec{Members: []string{"acc-alice"}, RolePermissions: []string{"acc-dev-edit"}},
		})).To(Succeed())
		Expect(k8sClient.Create(ctx, &v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "acc-alice"}, Spec: v1alpha1.UserSpec{Email: "alice@example.com"}})).To(Succeed())

		Eventually(func(g Gomega) {
			var u v1alpha1.User
			g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "acc-alice"}, &u)).To(Succeed())
			g.Expect(u.Status.Groups).To(Equal([]string{"acc-devs"}))
			g.Expect(u.Status.EffectivePermissions).To(Equal([]v1alpha1.EffectivePermission{
				{Cluster: "acc-dev", RolePermission: "acc-dev-edit", Source: "group:acc-devs"},
			}))
		}).Should(Succeed())

		Eventually(func(g Gomega) {
			var rp v1alpha1.RolePermission
			g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "acc-dev-edit"}, &rp)).To(Succeed())
			g.Expect(rp.Status.MatchedClusters).To(Equal([]string{"acc-dev"}))
			g.Expect(rp.Status.Conditions).To(ContainElement(And(
				HaveField("Type", "Ready"), HaveField("Status", metav1.ConditionTrue),
			)))
		}).Should(Succeed())

		Eventually(func(g Gomega) {
			objs := publisher.Get("acc-dev")
			g.Expect(objs).To(HaveLen(1))
			rb, ok := objs[0].(*rbacv1.RoleBinding)
			g.Expect(ok).To(BeTrue())
			g.Expect(rb.Namespace).To(Equal("team-a"))
			g.Expect(rb.RoleRef.Name).To(Equal("edit"))
			g.Expect(rb.Subjects).To(ConsistOf(HaveField("Name", "k12r:acc-alice")))
		}).Should(Succeed())

		Eventually(func() error {
			var u v1alpha1.User
			if err := k8sClient.Get(ctx, types.NamespacedName{Name: "acc-alice"}, &u); err != nil {
				return err
			}
			u.Spec.Disabled = true
			return k8sClient.Update(ctx, &u)
		}).Should(Succeed())

		Eventually(func() int { return len(publisher.Get("acc-dev")) }).Should(BeZero())
	})

	It("flags RolePermissions with an invalid selector", func() {
		Expect(k8sClient.Create(ctx, &v1alpha1.RolePermission{
			ObjectMeta: metav1.ObjectMeta{Name: "acc-bad-selector"},
			Spec: v1alpha1.RolePermissionSpec{
				Clusters: v1alpha1.ClusterSelection{Selector: &metav1.LabelSelector{
					MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "env", Operator: "Bogus"}},
				}},
				Namespaces:     []string{"*"},
				ClusterRoleRef: "view",
			},
		})).To(Succeed())

		Eventually(func(g Gomega) {
			var rp v1alpha1.RolePermission
			g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "acc-bad-selector"}, &rp)).To(Succeed())
			g.Expect(rp.Status.Conditions).To(ContainElement(And(
				HaveField("Type", "Ready"), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", "InvalidSelector"),
			)))
		}).Should(Succeed())
	})
})
