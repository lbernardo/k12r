package integration

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"strconv"
	"strings"
	"testing"
	"time"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/app"
	"github.com/lbernardo/k12r/internal/auth"
)

// web is a browser-like API client: a cookie jar and the CSRF header.
type web struct {
	t    *testing.T
	c    *http.Client
	base string
	csrf string
}

func (s *stack) web(t *testing.T) *web {
	jar, _ := cookiejar.New(nil)
	return &web{t: t, base: s.url.String(), c: &http.Client{
		Jar: jar, Timeout: 10 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: s.comps.CA.CertPool(), MinVersion: tls.VersionTLS12}},
	}}
}

// call sends JSON and decodes a successful JSON answer into out.
func (w *web) call(method, path string, in, out any) int {
	w.t.Helper()
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			w.t.Fatal(err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, w.base+path, body)
	if err != nil {
		w.t.Fatal(err)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if w.csrf != "" {
		req.Header.Set(apitypes.CSRFHeader, w.csrf)
	}
	resp, err := w.c.Do(req)
	if err != nil {
		w.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		w.t.Logf("%s %s -> %d %s", method, path, resp.StatusCode, raw)
	} else if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			w.t.Fatalf("%s %s: decode %s: %v", method, path, raw, err)
		}
	}
	return resp.StatusCode
}

// signIn logs in through the JSON API, enrolling TOTP when asked.
func (w *web) signIn(username, password string) {
	w.t.Helper()
	var resp apitypes.LoginResponse
	if st := w.call("POST", "/api/v1/auth/login", apitypes.LoginRequest{Username: username, Password: password}, &resp); st != http.StatusOK {
		w.t.Fatalf("login %s: %d", username, st)
	}
	switch resp.Status {
	case apitypes.LoginOK:
	case apitypes.LoginMFAEnrollmentRequired:
		code, err := auth.TOTPCode(resp.Enrollment.Secret, time.Now())
		if err != nil {
			w.t.Fatal(err)
		}
		if st := w.call("POST", "/api/v1/auth/mfa", apitypes.MFACode{Code: code}, &resp); st != http.StatusOK || resp.Status != apitypes.LoginOK {
			w.t.Fatalf("TOTP enrollment of %s: %d %+v", username, st, resp)
		}
	default:
		w.t.Fatalf("login %s: unexpected status %q", username, resp.Status)
	}
	var me apitypes.Me
	if st := w.call("GET", "/api/v1/me", nil, &me); st != http.StatusOK || me.Username != username {
		w.t.Fatalf("me after login: %d %+v", st, me)
	}
	w.csrf = me.CSRFToken
}

func TestManagementAPI(t *testing.T) {
	ctx := t.Context()
	s := startManager(ctx, t, func(o *app.Options) { o.RequireAdminMFA = true })

	// Unique names keep the test repeatable (-count=N) against one API server.
	sfx := strconv.FormatInt(time.Now().UnixNano()%1_000_000_000, 36)
	cluster, rp, alice, group := "mgmt-dev-"+sfx, "mgmt-view-"+sfx, "mgmt-alice-"+sfx, "mgmt-devs-"+sfx

	// An admin without TOTP must enroll at sign-in.
	admin := &v1alpha1.User{
		ObjectMeta: metav1.ObjectMeta{Name: "mgmt-admin"},
		Spec:       v1alpha1.UserSpec{Email: "mgmt-admin@acme.com", Roles: []v1alpha1.PlatformRole{v1alpha1.RoleAdmin}},
	}
	upsert(ctx, t, s.k8s, admin)
	creds := &auth.Credentials{Client: s.k8s, Namespace: ns}
	if err := creds.SetPassword(ctx, admin, testPassword); err != nil {
		t.Fatal(err)
	}
	if err := creds.DisableTOTP(ctx, admin); err != nil {
		t.Fatal(err)
	}
	aw := s.web(t)
	aw.signIn("mgmt-admin", testPassword)

	// Create everything the way the web UI will.
	for _, c := range []struct {
		path string
		obj  any
	}{
		{"/api/v1/clusters", v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: cluster, Labels: map[string]string{"mgmt": sfx}}}},
		{"/api/v1/rolepermissions", v1alpha1.RolePermission{
			ObjectMeta: metav1.ObjectMeta{Name: rp},
			Spec: v1alpha1.RolePermissionSpec{
				Clusters:   v1alpha1.ClusterSelection{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"mgmt": sfx}}},
				Namespaces: []string{"default"},
				Rules:      []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get", "list"}}},
			},
		}},
		{"/api/v1/users", v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: alice}, Spec: v1alpha1.UserSpec{Email: alice + "@acme.com"}}},
		{"/api/v1/groups", v1alpha1.Group{
			ObjectMeta: metav1.ObjectMeta{Name: group},
			Spec:       v1alpha1.GroupSpec{Members: []string{alice}, RolePermissions: []string{rp}},
		}},
	} {
		if st := aw.call("POST", c.path, c.obj, nil); st != http.StatusCreated {
			t.Fatalf("POST %s: %d", c.path, st)
		}
	}
	if st := aw.call("PUT", "/api/v1/users/"+alice+"/password", apitypes.PasswordChange{Password: testPassword}, nil); st != http.StatusNoContent {
		t.Fatalf("set password: %d", st)
	}

	// The controllers grant alice the RolePermission on the cluster.
	waitUntil(t, 20*time.Second, "access of "+alice, func() error {
		var list apitypes.ClusterAccessList
		if st := aw.call("GET", "/api/v1/clusters/"+cluster+"/access", nil, &list); st != http.StatusOK {
			return fmt.Errorf("status %d", st)
		}
		for _, a := range list.Items {
			if a.User == alice && a.RolePermission == rp && a.Source == "group:"+group {
				return nil
			}
		}
		return fmt.Errorf("access = %+v", list.Items)
	})

	// The preview agrees with the controller.
	var preview apitypes.RolePermissionPreview
	var stored v1alpha1.RolePermission
	if st := aw.call("GET", "/api/v1/rolepermissions/"+rp, nil, &stored); st != http.StatusOK {
		t.Fatalf("get rolepermission: %d", st)
	}
	if st := aw.call("POST", "/api/v1/rolepermissions/preview", stored, &preview); st != http.StatusOK ||
		len(preview.MatchedClusters) != 1 || preview.MatchedClusters[0] != cluster || len(preview.Grants) != 1 || preview.Grants[0].User != alice {
		t.Fatalf("preview: %d %+v", st, preview)
	}

	// The agent install info shows up once the controller made the token.
	var install apitypes.AgentInstall
	waitUntil(t, 15*time.Second, "agent token of "+cluster, func() error {
		if st := aw.call("GET", "/api/v1/clusters/"+cluster+"/agent", nil, &install); st != http.StatusOK {
			return fmt.Errorf("status %d", st)
		}
		return nil
	})
	_, tunnelPort, _ := net.SplitHostPort(s.tunnel)
	if install.Token == "" || !strings.Contains(install.CACert, "BEGIN CERTIFICATE") || !strings.HasSuffix(install.TunnelAddress, ":"+tunnelPort) {
		t.Fatalf("install = %+v", install)
	}

	// alice (no role, no MFA) signs in and sees only what she can reach.
	uw := s.web(t)
	uw.signIn(alice, testPassword)
	var clusters apitypes.ClusterList
	if st := uw.call("GET", "/api/v1/clusters", nil, &clusters); st != http.StatusOK {
		t.Fatalf("alice clusters: %d", st)
	}
	found := false
	for _, c := range clusters.Items {
		if !c.Accessible {
			t.Fatalf("alice sees an inaccessible cluster: %+v", c)
		}
		found = found || c.Name == cluster
	}
	if !found {
		t.Fatalf("alice does not see %s: %+v", cluster, clusters.Items)
	}
	if st := uw.call("GET", "/api/v1/users", nil, nil); st != http.StatusForbidden {
		t.Fatalf("alice listing users: %d", st)
	}

	// Every mutation reached the audit log.
	waitUntil(t, 15*time.Second, "audit of the mutations", func() error {
		var page apitypes.AuditPage
		if st := aw.call("GET", "/api/v1/audit?type=crd.create&user=mgmt-admin&limit=200", nil, &page); st != http.StatusOK {
			return fmt.Errorf("status %d", st)
		}
		want := map[string]bool{"clusters/" + cluster: false, "rolepermissions/" + rp: false, "users/" + alice: false, "groups/" + group: false}
		for _, e := range page.Items {
			if _, ok := want[e.Resource+"/"+e.Name]; ok {
				want[e.Resource+"/"+e.Name] = true
			}
		}
		for k, seen := range want {
			if !seen {
				return fmt.Errorf("no crd.create for %s", k)
			}
		}
		return nil
	})

	// Disabling alice ends her session at once.
	var u v1alpha1.User
	if st := aw.call("GET", "/api/v1/users/"+alice, nil, &u); st != http.StatusOK {
		t.Fatalf("get alice: %d", st)
	}
	u.Spec.Disabled = true
	if st := aw.call("PUT", "/api/v1/users/"+alice, u, nil); st != http.StatusOK {
		t.Fatalf("disable alice: %d", st)
	}
	if st := uw.call("GET", "/api/v1/me", nil, nil); st != http.StatusUnauthorized {
		t.Fatalf("alice's session after disable: %d, want 401", st)
	}
}

// testPassword satisfies the password policy, which rejects passwords containing the user name.
const testPassword = "Tulip-Granite-Pocket-5512"
