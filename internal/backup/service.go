package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"github.com/jackc/pgx/v5/pgxpool"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
)

// Audit event types.
const (
	AuditCompleted = audit.TypeBackupCompleted
	AuditFailed    = audit.TypeBackupFailed
)

// ErrReadOnly is returned when Helm values own the configuration.
var ErrReadOnly = errors.New("backup is configured through Helm values and cannot be changed here")

// ErrBusy is returned when a backup is already running.
var ErrBusy = errors.New("a backup is already running")

// Service runs backups on a schedule and on demand.
type Service struct {
	// Static, when set, is the configuration from Helm values: it wins over
	// the Store and cannot be edited at runtime.
	Static    *Settings
	Store     Store
	DB        *pgxpool.Pool
	Reader    client.Reader // not cache-backed
	Namespace string
	Audit     audit.Recorder
	Log       logr.Logger
	Now       func() time.Time
	// NewStorage opens the bucket; default NewS3.
	NewStorage func(S3Config, Credentials) (Storage, error)

	mu      sync.Mutex
	running bool
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) openStorage(cfg S3Config, c Credentials) (Storage, error) {
	if s.NewStorage != nil {
		return s.NewStorage(cfg, c)
	}
	return NewS3(cfg, c)
}

func (s *Service) load(ctx context.Context) (Settings, *apitypes.BackupResult, error) {
	st, res, err := s.Store.Load(ctx)
	if err != nil {
		return st, res, err
	}
	if s.Static != nil {
		st = *s.Static
	}
	return st, res, nil
}

// Get returns the settings without secrets.
func (s *Service) Get(ctx context.Context) (apitypes.BackupSettings, error) {
	st, res, err := s.load(ctx)
	if err != nil {
		return apitypes.BackupSettings{}, err
	}
	s.mu.Lock()
	running := s.running
	s.mu.Unlock()
	return apitypes.BackupSettings{
		ReadOnly: s.Static != nil, Enabled: st.Enabled, Schedule: st.Schedule, Retention: st.Retention,
		S3: apitypes.BackupS3{Endpoint: st.S3.Endpoint, Region: st.S3.Region, Bucket: st.S3.Bucket,
			Prefix: st.S3.Prefix, UsePathStyle: st.S3.UsePathStyle, AccessKeyID: st.Credentials.AccessKeyID},
		SecretKey: st.Credentials.SecretAccessKey != "", Encrypted: st.Credentials.Passphrase != "",
		LastResult: res, Running: running,
	}, nil
}

// merge applies an update on top of the stored settings.
func merge(cur Settings, u apitypes.BackupUpdate) Settings {
	out := Settings{Enabled: u.Enabled, Schedule: strings.TrimSpace(u.Schedule), Retention: u.Retention,
		S3: S3Config{Endpoint: strings.TrimSpace(u.S3.Endpoint), Region: strings.TrimSpace(u.S3.Region),
			Bucket: strings.TrimSpace(u.S3.Bucket), Prefix: strings.TrimSpace(u.S3.Prefix), UsePathStyle: u.S3.UsePathStyle},
		Credentials: cur.Credentials}
	if out.Schedule == "" {
		out.Schedule = DefaultSchedule
	}
	if out.Retention == 0 {
		out.Retention = DefaultRetention
	}
	if id := strings.TrimSpace(u.S3.AccessKeyID); id != "" {
		out.Credentials.AccessKeyID = id
	}
	if u.SecretAccessKey != "" {
		out.Credentials.SecretAccessKey = u.SecretAccessKey
	}
	if u.Passphrase != "" {
		out.Credentials.Passphrase = u.Passphrase
	}
	if u.ClearPassphrase {
		out.Credentials.Passphrase = ""
	}
	return out
}

// Update validates and stores new settings.
func (s *Service) Update(ctx context.Context, u apitypes.BackupUpdate) error {
	if s.Static != nil {
		return ErrReadOnly
	}
	cur, _, err := s.Store.Load(ctx)
	if err != nil {
		return err
	}
	next := merge(cur, u)
	if next.Enabled {
		if err := next.Validate(); err != nil {
			return err
		}
	} else if _, err := ParseSchedule(next.Schedule); err != nil {
		return err
	} else if next.Retention < 1 || next.Retention > MaxRetention {
		return fmt.Errorf("retention must be between 1 and %d archives", MaxRetention)
	}
	return s.Store.Save(ctx, next)
}

// Test writes and removes a probe object with the given (or stored) settings.
func (s *Service) Test(ctx context.Context, u *apitypes.BackupUpdate) error {
	st, _, err := s.load(ctx)
	if err != nil {
		return err
	}
	if u != nil && s.Static == nil {
		st = merge(st, *u)
	}
	if err := st.Validate(); err != nil {
		return err
	}
	store, err := s.openStorage(st.S3, st.Credentials)
	if err != nil {
		return err
	}
	probe := normalizePrefix(st.S3.Prefix) + ".k12r-probe-" + s.now().UTC().Format("20060102T150405Z")
	if err := store.Put(ctx, probe, strings.NewReader("k12r"), 4); err != nil {
		return fmt.Errorf("write to bucket: %w", err)
	}
	if err := store.Delete(ctx, probe); err != nil {
		return fmt.Errorf("delete from bucket: %w", err)
	}
	if _, err := store.List(ctx, normalizePrefix(st.S3.Prefix)); err != nil {
		return fmt.Errorf("list bucket: %w", err)
	}
	return nil
}

// List returns the archives under the prefix, newest first.
func (s *Service) List(ctx context.Context) ([]apitypes.BackupObject, error) {
	st, _, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	if st.Credentials.AccessKeyID == "" || st.S3.Bucket == "" {
		return []apitypes.BackupObject{}, nil
	}
	store, err := s.openStorage(st.S3, st.Credentials)
	if err != nil {
		return nil, err
	}
	objs, err := store.List(ctx, normalizePrefix(st.S3.Prefix))
	if err != nil {
		return nil, err
	}
	out := []apitypes.BackupObject{}
	for _, o := range objs {
		t, ok := archiveTime(st.S3.Prefix, o.Key)
		if !ok {
			continue
		}
		out = append(out, apitypes.BackupObject{Key: o.Key, Size: o.Size, CreatedAt: t,
			Encrypted: strings.HasSuffix(o.Key, ".enc"), Status: "complete"})
	}
	slices.SortFunc(out, func(a, b apitypes.BackupObject) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return out, nil
}

// Run takes one backup now. trigger is "schedule" or "manual"; actor names the
// user for manual runs. The result is stored, audited and returned.
func (s *Service) Run(ctx context.Context, trigger, actor string) (apitypes.BackupResult, error) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return apitypes.BackupResult{}, ErrBusy
	}
	s.running = true
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.running = false; s.mu.Unlock() }()

	start := s.now()
	res := apitypes.BackupResult{Time: start.UTC(), Trigger: trigger}
	key, size, pruned, err := s.run(ctx, start)
	res.Key, res.Size, res.Pruned = key, size, pruned
	res.DurationMs = s.now().Sub(start).Milliseconds()
	ev := audit.Event{Time: s.now(), Type: AuditCompleted, Username: actor, Verb: "backup", Resource: "backups", Name: key,
		Details: map[string]any{"trigger": trigger, "key": key, "size": size, "pruned": pruned, "durationMs": res.DurationMs}}
	if err != nil {
		res.Error = err.Error()
		ev.Type, ev.Name = AuditFailed, ""
		ev.Details["error"] = res.Error
		s.Log.Error(err, "Backup failed", "trigger", trigger)
	} else {
		res.OK = true
		s.Log.Info("Backup completed", "key", key, "size", size, "pruned", pruned)
	}
	if ev.Username == "" {
		ev.Username = "system"
	}
	if s.Audit != nil {
		s.Audit.Record(ev)
	}
	if serr := s.Store.SaveResult(ctx, res); serr != nil {
		s.Log.Error(serr, "Could not store the backup result")
	}
	return res, err
}

// RunAsync starts a manual backup in the background, since it can outlast an
// HTTP request. Settings problems and a backup already running are reported at once.
func (s *Service) RunAsync(actor string) error {
	st, _, err := s.load(context.Background())
	if err != nil {
		return err
	}
	if err := st.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	busy := s.running
	s.mu.Unlock()
	if busy {
		return ErrBusy
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
		defer cancel()
		_, _ = s.Run(ctx, "manual", actor)
	}()
	return nil
}

func (s *Service) run(ctx context.Context, start time.Time) (key string, size int64, pruned int, err error) {
	st, _, err := s.load(ctx)
	if err != nil {
		return "", 0, 0, err
	}
	if err := st.Validate(); err != nil {
		return "", 0, 0, err
	}
	store, err := s.openStorage(st.S3, st.Credentials)
	if err != nil {
		return "", 0, 0, err
	}
	f, err := os.CreateTemp("", "k12r-backup-")
	if err != nil {
		return "", 0, 0, err
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	if _, err := Build(ctx, Source{DB: s.DB, Reader: s.Reader, Namespace: s.Namespace}, st.Credentials.Passphrase, start, f); err != nil {
		return "", 0, 0, fmt.Errorf("build archive: %w", err)
	}
	if size, err = f.Seek(0, 1); err != nil {
		return "", 0, 0, err
	}
	if _, err := f.Seek(0, 0); err != nil {
		return "", 0, 0, err
	}
	key = ObjectKey(st.S3.Prefix, start, st.Credentials.Passphrase != "")
	if err := store.Put(ctx, key, f, size); err != nil {
		return "", 0, 0, fmt.Errorf("upload archive: %w", err)
	}
	pruned, err = Prune(ctx, store, st.S3.Prefix, st.Retention)
	if err != nil {
		// The backup itself succeeded; retention is retried next time.
		s.Log.Error(err, "Could not prune old backups")
	}
	return key, size, pruned, nil
}

// Prune deletes the oldest archives beyond keep. It only looks at objects
// directly under prefix whose name is a k12r archive name, so nothing else in
// the bucket is ever touched.
func Prune(ctx context.Context, store Storage, prefix string, keep int) (int, error) {
	if keep < 1 {
		return 0, errors.New("retention must keep at least one archive")
	}
	objs, err := store.List(ctx, normalizePrefix(prefix))
	if err != nil {
		return 0, err
	}
	type item struct {
		key string
		t   time.Time
	}
	var arch []item
	for _, o := range objs {
		if t, ok := archiveTime(prefix, o.Key); ok {
			arch = append(arch, item{o.Key, t})
		}
	}
	slices.SortFunc(arch, func(a, b item) int { return b.t.Compare(a.t) })
	if len(arch) <= keep {
		return 0, nil
	}
	n := 0
	for _, it := range arch[keep:] {
		if err := store.Delete(ctx, it.key); err != nil {
			return n, fmt.Errorf("delete %s: %w", it.key, err)
		}
		n++
	}
	return n, nil
}

// NeedLeaderElection makes the scheduler run on the leader only.
func (s *Service) NeedLeaderElection() bool { return true }

// Start runs the scheduler until ctx ends (manager.Runnable). It checks every
// minute; the settings are re-read each time so console changes apply at once.
func (s *Service) Start(ctx context.Context) error {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	var last time.Time
	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-t.C:
			minute := now.UTC().Truncate(time.Minute)
			if minute.Equal(last) {
				continue
			}
			st, _, err := s.load(ctx)
			if err != nil || !st.Enabled {
				continue
			}
			sched, err := ParseSchedule(st.Schedule)
			if err != nil || !sched.Matches(minute) {
				continue
			}
			last = minute
			if _, err := s.Run(ctx, "schedule", ""); err != nil && !errors.Is(err, ErrBusy) {
				s.Log.V(1).Info("Scheduled backup did not complete")
			}
		}
	}
}
