package rbac

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

func TestUserGroups(t *testing.T) {
	sre := group("sre", []string{"bob"})
	devs := group("devs", []string{"alice"})
	eng := group("eng", nil)
	eng.Spec.OIDCGroups = []string{"acme:engineering"}
	both := group("both", []string{"alice"})
	both.Spec.OIDCGroups = []string{"acme:engineering"}
	all := []v1alpha1.Group{sre, devs, eng, both}

	alice := user("alice")
	alice.Status.IdPGroups = []string{"acme:engineering", "acme:other"}
	carol := user("carol")

	cases := []struct {
		name string
		user v1alpha1.User
		want []string
	}{
		{"members and oidc mapping, sorted and deduplicated", alice, []string{"both", "devs", "eng"}},
		{"no groups", carol, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := UserGroups(&tc.user, all)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("UserGroups mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
