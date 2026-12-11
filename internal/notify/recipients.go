package notify

import (
	"context"
	"slices"

	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

// Resolver finds who an e-mail goes to.
type Resolver interface {
	// Recipients returns the e-mail addresses to tell about ev: the approvers
	// for a new request, the requester for everything else.
	Recipients(ctx context.Context, ev Event) ([]string, error)
}

// K8sResolver reads Users and RolePermissions.
type K8sResolver struct{ Reader client.Reader }

func (r K8sResolver) Recipients(ctx context.Context, ev Event) ([]string, error) {
	var users v1alpha1.UserList
	if err := r.Reader.List(ctx, &users); err != nil {
		return nil, err
	}
	byName := map[string]*v1alpha1.User{}
	for i := range users.Items {
		byName[users.Items[i].Name] = &users.Items[i]
	}
	emails := func(us ...*v1alpha1.User) []string {
		var out []string
		for _, u := range us {
			if u != nil && !u.Spec.Disabled && u.Spec.Email != "" && u.Name != ev.Request.User && !slices.Contains(out, u.Spec.Email) {
				out = append(out, u.Spec.Email)
			}
		}
		return out
	}
	if EventType(ev.Type) != EventCreated {
		if ev.Actor == ev.Request.User { // a cancellation does not need to tell its author
			return nil, nil
		}
		u := byName[ev.Request.User]
		if u == nil || u.Spec.Disabled || u.Spec.Email == "" {
			return nil, nil
		}
		return []string{u.Spec.Email}, nil
	}

	var rp v1alpha1.RolePermission
	var approvers []*v1alpha1.User
	if err := r.Reader.Get(ctx, client.ObjectKey{Name: ev.Request.RolePermission}, &rp); err == nil {
		for _, name := range rp.Spec.Approvers.Users {
			approvers = append(approvers, byName[name])
		}
		for _, u := range byName {
			if slices.ContainsFunc(u.Status.Groups, func(g string) bool { return slices.Contains(rp.Spec.Approvers.Groups, g) }) {
				approvers = append(approvers, u)
			}
		}
	}
	if out := emails(approvers...); len(out) > 0 {
		slices.Sort(out)
		return out, nil
	}
	// Nobody is named: admins can still decide the request.
	var admins []*v1alpha1.User
	for _, u := range byName {
		if slices.Contains(u.Spec.Roles, v1alpha1.RoleAdmin) {
			admins = append(admins, u)
		}
	}
	out := emails(admins...)
	slices.Sort(out)
	return out, nil
}
