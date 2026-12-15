package backup_test

import (
	"bytes"
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/backup"
)

const ns = "k12r-system"

func TestEncryptRoundTrip(t *testing.T) {
	for _, size := range []int{0, 1, 64*1024 - 1, 64 * 1024, 64*1024 + 1, 300 * 1024} {
		plain := bytes.Repeat([]byte("k"), size)
		var enc bytes.Buffer
		w, err := backup.NewEncryptWriter(&enc, "s3cret")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(plain); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		r, err := backup.NewDecryptReader(bytes.NewReader(enc.Bytes()), "s3cret")
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(got, plain) {
			t.Fatalf("size %d: round trip failed: %v", size, err)
		}
		if size > 64*1024 {
			// Truncation at a chunk boundary must be detected.
			cut := enc.Bytes()[:len(enc.Bytes())-(size%(64*1024)+16)]
			r, _ := backup.NewDecryptReader(bytes.NewReader(cut), "s3cret")
			if _, err := io.ReadAll(r); err == nil {
				t.Fatalf("size %d: truncated archive was accepted", size)
			}
		}
		r, _ = backup.NewDecryptReader(bytes.NewReader(enc.Bytes()), "wrong")
		if _, err := io.ReadAll(r); err == nil {
			t.Fatalf("size %d: wrong passphrase accepted", size)
		}
	}
}

func TestSchedule(t *testing.T) {
	at := func(s string) time.Time { v, _ := time.Parse("2006-01-02 15:04", s); return v }
	cases := []struct {
		expr string
		when string
		want bool
	}{
		{"0 3 * * *", "2026-12-11 03:00", true},
		{"0 3 * * *", "2026-12-11 03:01", false},
		{"*/15 * * * *", "2026-12-11 10:45", true},
		{"*/15 * * * *", "2026-12-11 10:50", false},
		{"30 2 * * 1-5", "2026-12-11 02:30", true},  // Friday
		{"30 2 * * 1-5", "2026-12-12 02:30", false}, // Saturday
		{"0 0 1 * 0", "2026-12-13 00:00", true},     // Sunday, not the 1st: either day matches
		{"0 0 * * 7", "2026-12-13 00:00", true},
	}
	for _, c := range cases {
		s, err := backup.ParseSchedule(c.expr)
		if err != nil {
			t.Fatalf("%s: %v", c.expr, err)
		}
		if got := s.Matches(at(c.when)); got != c.want {
			t.Errorf("%q at %s = %v, want %v", c.expr, c.when, got, c.want)
		}
	}
	for _, bad := range []string{"", "* * * *", "60 * * * *", "* 24 * * *", "a * * * *", "*/0 * * * *", "5-1 * * * *"} {
		if _, err := backup.ParseSchedule(bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

// fakeS3 starts an in-memory S3 and returns its config.
func fakeS3(t *testing.T) (backup.S3Config, backup.Storage) {
	t.Helper()
	be := s3mem.New()
	if err := be.CreateBucket("backups"); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(gofakes3.New(be).Server())
	t.Cleanup(ts.Close)
	cfg := backup.S3Config{Endpoint: ts.URL, Region: "us-east-1", Bucket: "backups", Prefix: "k12r/prod", UsePathStyle: true}
	st, err := backup.NewS3(cfg, backup.Credentials{AccessKeyID: "AK", SecretAccessKey: "SK"})
	if err != nil {
		t.Fatal(err)
	}
	return cfg, st
}

func put(t *testing.T, st backup.Storage, key string) {
	t.Helper()
	if err := st.Put(context.Background(), key, strings.NewReader("x"), 1); err != nil {
		t.Fatal(err)
	}
}

func TestPruneOnlyTouchesArchivesUnderPrefix(t *testing.T) {
	_, st := fakeS3(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	var keys []string
	for i := range 5 {
		k := backup.ObjectKey("k12r/prod", base.AddDate(0, 0, i), i%2 == 0)
		keys = append(keys, k)
		put(t, st, k)
	}
	keepers := []string{
		"k12r/prod/notes.txt",                                   // not an archive name
		"k12r/prod/sub/k12r-backup-20200101T000000Z.tar.gz",     // nested
		"k12r/other/k12r-backup-20200101T000000Z.tar.gz",        // another prefix
		"k12r/prod2/k12r-backup-20200101T000000Z.tar.gz",        // sibling prefix sharing the string
		"k12r-backup-20200101T000000Z.tar.gz",                   // bucket root
		"k12r/prod/k12r-backup-20200101T000000Z.tar.gz.partial", // not an archive name
	}
	for _, k := range keepers {
		put(t, st, k)
	}
	n, err := backup.Prune(ctx, st, "/k12r/prod/", 2)
	if err != nil || n != 3 {
		t.Fatalf("pruned %d, err %v; want 3", n, err)
	}
	got := map[string]bool{}
	for _, dir := range []string{"", "k12r/prod/", "k12r/prod/sub/", "k12r/other/", "k12r/prod2/"} {
		left, err := st.List(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range left {
			got[o.Key] = true
		}
	}
	for _, k := range keys[3:] {
		if !got[k] {
			t.Errorf("newest %s was deleted", k)
		}
	}
	for _, k := range keys[:3] {
		if got[k] {
			t.Errorf("old %s was kept", k)
		}
	}
	for _, k := range keepers {
		if !got[k] {
			t.Errorf("%s is outside the retention scope but was deleted", k)
		}
	}
	if _, err := backup.Prune(ctx, st, "k12r/prod", 0); err == nil {
		t.Error("retention 0 must be refused")
	}
}

type recorder struct{ events []audit.Event }

func (r *recorder) Record(e audit.Event) { r.events = append(r.events, e) }

type memStore struct {
	st  backup.Settings
	res *apitypes.BackupResult
}

func (m *memStore) Load(context.Context) (backup.Settings, *apitypes.BackupResult, error) {
	return m.st, m.res, nil
}
func (m *memStore) Save(_ context.Context, s backup.Settings) error { m.st = s; return nil }
func (m *memStore) SaveResult(_ context.Context, r apitypes.BackupResult) error {
	m.res = &r
	return nil
}

func scheme() *runtime.Scheme {
	s := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(s)
	_ = v1alpha1.AddToScheme(s)
	return s
}

func seededClient(t *testing.T) client.Client {
	t.Helper()
	c := fake.NewClientBuilder().WithScheme(scheme()).
		WithStatusSubresource(&v1alpha1.AccessRequest{}, &v1alpha1.Cluster{}, &v1alpha1.User{}, &v1alpha1.RolePermission{}).Build()
	ctx := context.Background()
	alice := &v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "alice"}, Spec: v1alpha1.UserSpec{Email: "alice@example.com"}}
	for _, o := range []client.Object{
		&v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "prod"}},
		&v1alpha1.Group{ObjectMeta: metav1.ObjectMeta{Name: "devs"}},
		alice,
	} {
		if err := c.Create(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	secrets := []*corev1.Secret{
		{ObjectMeta: metav1.ObjectMeta{Name: "user-alice", Namespace: ns, Labels: map[string]string{auth.UserLabel: "alice"},
			OwnerReferences: []metav1.OwnerReference{{APIVersion: "k12r.io/v1alpha1", Kind: "User", Name: "alice", UID: alice.UID}}},
			Data: map[string][]byte{"passwordHash": []byte("$2a$hash")}},
		{ObjectMeta: metav1.ObjectMeta{Name: "k12r-ca", Namespace: ns}, Data: map[string][]byte{"tls.key": []byte("KEY")}},
		{ObjectMeta: metav1.ObjectMeta{Name: "prod-agent-token", Namespace: ns}, Data: map[string][]byte{"token": []byte("tok")}},
		{ObjectMeta: metav1.ObjectMeta{Name: "unrelated", Namespace: ns}, Data: map[string][]byte{"a": []byte("b")}},
		{ObjectMeta: metav1.ObjectMeta{Name: backup.SecretName, Namespace: ns}, Data: map[string][]byte{"secret-access-key": []byte("SK")}},
	}
	for _, s := range secrets {
		if err := c.Create(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func TestKubeExportRoundTrip(t *testing.T) {
	ctx := context.Background()
	src := seededClient(t)
	var buf bytes.Buffer
	m, err := backup.Build(ctx, backup.Source{Reader: src, Namespace: ns}, "pw", time.Now(), &buf)
	if err != nil {
		t.Fatal(err)
	}
	if m.Objects["User"] != 1 || m.Objects["Secret"] != 3 {
		t.Fatalf("unexpected manifest: %+v", m.Objects)
	}
	if _, err := backup.Open(bytes.NewReader(buf.Bytes()), ""); err == nil {
		t.Fatal("encrypted archive opened without passphrase")
	}
	a, err := backup.Open(bytes.NewReader(buf.Bytes()), "pw")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()

	dst := fake.NewClientBuilder().WithScheme(scheme()).
		WithStatusSubresource(&v1alpha1.AccessRequest{}, &v1alpha1.Cluster{}, &v1alpha1.User{}, &v1alpha1.RolePermission{}).Build()
	// Running the restore twice must be idempotent.
	for range 2 {
		if err := backup.Restore(ctx, a, backup.RestoreOptions{Client: dst, Namespace: ns}); err != nil {
			t.Fatal(err)
		}
	}
	var u v1alpha1.User
	if err := dst.Get(ctx, client.ObjectKey{Name: "alice"}, &u); err != nil || u.Spec.Email != "alice@example.com" {
		t.Fatalf("user not restored: %v %+v", err, u.Spec)
	}
	for _, name := range []string{"prod", "devs"} {
		var o v1alpha1.Group
		var c v1alpha1.Cluster
		if dst.Get(ctx, client.ObjectKey{Name: name}, &o) != nil && dst.Get(ctx, client.ObjectKey{Name: name}, &c) != nil {
			t.Errorf("%s not restored", name)
		}
	}
	var sec corev1.Secret
	if err := dst.Get(ctx, client.ObjectKey{Namespace: ns, Name: "user-alice"}, &sec); err != nil {
		t.Fatal(err)
	}
	if string(sec.Data["passwordHash"]) != "$2a$hash" || len(sec.OwnerReferences) != 1 || sec.OwnerReferences[0].UID != u.UID {
		t.Errorf("credential Secret not restored and re-owned: %+v", sec)
	}
	for _, name := range []string{"unrelated", backup.SecretName} {
		if err := dst.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &sec); err == nil {
			t.Errorf("Secret %s must not be part of the archive", name)
		}
	}
}

func TestServiceRunStoresAuditsAndPrunes(t *testing.T) {
	ctx := context.Background()
	cfg, st := fakeS3(t)
	rec := &recorder{}
	ms := &memStore{}
	clock := time.Date(2026, 12, 11, 3, 0, 0, 0, time.UTC)
	svc := &backup.Service{Store: ms, Reader: seededClient(t), Namespace: ns, Audit: rec, Log: logr.Discard(),
		Now: func() time.Time { clock = clock.Add(time.Second); return clock }}

	upd := apitypes.BackupUpdate{Enabled: true, Retention: 2, S3: apitypes.BackupS3{Endpoint: cfg.Endpoint, Region: cfg.Region,
		Bucket: cfg.Bucket, Prefix: cfg.Prefix, UsePathStyle: true, AccessKeyID: "AK"}, SecretAccessKey: "SK"}
	if err := svc.Update(ctx, upd); err != nil {
		t.Fatal(err)
	}
	// Secrets stay when later updates leave them empty.
	upd.SecretAccessKey = ""
	if err := svc.Update(ctx, upd); err != nil || ms.st.Credentials.SecretAccessKey != "SK" {
		t.Fatalf("secret key was lost: %v", err)
	}
	view, _ := svc.Get(ctx)
	if !view.SecretKey || view.ReadOnly {
		t.Fatalf("bad view %+v", view)
	}
	if err := svc.Test(ctx, nil); err != nil {
		t.Fatalf("test connection: %v", err)
	}

	for range 3 {
		clock = clock.Add(time.Minute)
		res, err := svc.Run(ctx, "manual", "alice")
		if err != nil || !res.OK || res.Size == 0 {
			t.Fatalf("run: %+v %v", res, err)
		}
	}
	list, err := svc.List(ctx)
	if err != nil || len(list) != 2 || !list[0].CreatedAt.After(list[1].CreatedAt) {
		t.Fatalf("expected the 2 newest archives, got %+v (%v)", list, err)
	}
	if ev := rec.events[len(rec.events)-1]; ev.Type != backup.AuditCompleted || ev.Username != "alice" {
		t.Errorf("last audit event: %+v", ev)
	}
	if ms.res == nil || !ms.res.OK {
		t.Errorf("result not stored: %+v", ms.res)
	}
	// The archive downloaded from the bucket opens.
	rc, err := st.Get(ctx, list[0].Key)
	if err != nil {
		t.Fatal(err)
	}
	a, err := backup.Open(rc, "")
	_ = rc.Close()
	if err != nil {
		t.Fatal(err)
	}
	_ = a.Close()

	// A failing run is audited without leaking secrets.
	ms.st.S3.Bucket = "missing"
	if _, err := svc.Run(ctx, "schedule", ""); err == nil {
		t.Fatal("expected a failure")
	}
	last := rec.events[len(rec.events)-1]
	if last.Type != backup.AuditFailed || last.Username != "system" || ms.res.OK {
		t.Errorf("failure not recorded: %+v", last)
	}
	for _, v := range last.Details {
		if s, ok := v.(string); ok && (strings.Contains(s, "SK") && !strings.Contains(s, "key") || strings.Contains(s, "secret-value")) {
			t.Errorf("suspicious detail %q", s)
		}
	}
}

func TestStaticSettingsAreReadOnly(t *testing.T) {
	svc := &backup.Service{Store: &memStore{}, Static: &backup.Settings{Enabled: true, Schedule: "0 3 * * *", Retention: 3}, Log: logr.Discard()}
	if err := svc.Update(context.Background(), apitypes.BackupUpdate{}); err != backup.ErrReadOnly {
		t.Fatalf("got %v", err)
	}
	v, _ := svc.Get(context.Background())
	if !v.ReadOnly || !v.Enabled || v.Retention != 3 {
		t.Fatalf("%+v", v)
	}
}
