package backup

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// ManifestVersion is bumped when the archive layout changes incompatibly.
const ManifestVersion = 1

// Manifest describes an archive (file manifest.json).
type Manifest struct {
	Version   int            `json:"version"`
	CreatedAt time.Time      `json:"createdAt"`
	Schema    int64          `json:"schema"` // PostgreSQL migration version
	Tables    []string       `json:"tables"` // foreign-key order
	Objects   map[string]int `json:"objects"`
}

const (
	manifestName = "manifest.json"
	kubeName     = "kube.json"
	dbDir        = "db/"
)

// Source is what a backup reads.
type Source struct {
	DB        *pgxpool.Pool
	Reader    client.Reader // not cache-backed
	Namespace string
}

var archiveName = regexp.MustCompile(`^k12r-backup-\d{8}T\d{6}Z\.tar\.gz(\.enc)?$`)

// ObjectKey is the storage key of an archive made at t under prefix.
func ObjectKey(prefix string, t time.Time, encrypted bool) string {
	name := "k12r-backup-" + t.UTC().Format("20060102T150405Z") + ".tar.gz"
	if encrypted {
		name += ".enc"
	}
	return normalizePrefix(prefix) + name
}

// normalizePrefix returns "" or a prefix without a leading slash and with one trailing slash.
func normalizePrefix(p string) string {
	p = strings.Trim(path.Clean("/"+p), "/")
	if p == "" {
		return ""
	}
	return p + "/"
}

// archiveTime parses the timestamp of an archive key directly under prefix.
func archiveTime(prefix, key string) (time.Time, bool) {
	name, ok := strings.CutPrefix(key, normalizePrefix(prefix))
	if !ok || !archiveName.MatchString(name) {
		return time.Time{}, false
	}
	t, err := time.Parse("20060102T150405Z", strings.TrimPrefix(name, "k12r-backup-")[:16])
	return t, err == nil
}

type spool struct{ dir string }

func (s spool) file(name string) (*os.File, error) { return os.CreateTemp(s.dir, name) }

// Build writes a complete archive (tar, gzip, optional encryption) to dst.
func Build(ctx context.Context, src Source, passphrase string, now time.Time, dst io.Writer) (*Manifest, error) {
	dir, err := os.MkdirTemp("", "k12r-backup-spool-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	sp := spool{dir}

	w := dst
	var enc io.WriteCloser
	if passphrase != "" {
		if enc, err = NewEncryptWriter(dst, passphrase); err != nil {
			return nil, err
		}
		w = enc
	}
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)

	add := func(name string, fill func(io.Writer) error) error {
		f, err := sp.file("part-")
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		if err := fill(f); err != nil {
			return err
		}
		size, err := f.Seek(0, io.SeekCurrent)
		if err != nil {
			return err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: size, ModTime: now}); err != nil {
			return err
		}
		_, err = io.Copy(tw, f)
		return err
	}

	m := &Manifest{Version: ManifestVersion, CreatedAt: now.UTC(), Objects: map[string]int{}}
	if src.DB != nil {
		snap, err := openSnapshot(ctx, src.DB)
		if err != nil {
			return nil, err
		}
		defer snap.Close(ctx)
		m.Schema, m.Tables = snap.Schema, snap.Tables
		for _, t := range snap.Tables {
			if err := add(dbDir+t+".csv", func(w io.Writer) error { return snap.Dump(ctx, t, w) }); err != nil {
				return nil, err
			}
		}
	}
	kube, err := ExportKube(ctx, src.Reader, src.Namespace)
	if err != nil {
		return nil, err
	}
	for k, v := range kube.CRDs {
		m.Objects[k] = len(v)
	}
	m.Objects["Secret"] = len(kube.Secrets)
	if err := add(kubeName, func(w io.Writer) error { return json.NewEncoder(w).Encode(kube) }); err != nil {
		return nil, err
	}
	if err := add(manifestName, func(w io.Writer) error { return json.NewEncoder(w).Encode(m) }); err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	if enc != nil {
		if err := enc.Close(); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// Archive is an opened archive; its tables are spooled in a temporary directory.
type Archive struct {
	Manifest Manifest
	Kube     KubeObjects
	dir      string
}

// Close removes the spooled files.
func (a *Archive) Close() error { return os.RemoveAll(a.dir) }

// Table opens a table's CSV.
func (a *Archive) Table(name string) (io.ReadCloser, error) {
	return os.Open(filepath.Join(a.dir, "db", filepath.Base(name)+".csv"))
}

// Open reads an archive, decrypting it with passphrase when it is encrypted.
func Open(r io.Reader, passphrase string) (*Archive, error) {
	br := bufio.NewReader(r)
	if IsEncrypted(br) {
		if passphrase == "" {
			return nil, errors.New("backup: the archive is encrypted and no passphrase was given")
		}
		dr, err := NewDecryptReader(br, passphrase)
		if err != nil {
			return nil, err
		}
		br = bufio.NewReader(dr)
	}
	gz, err := gzip.NewReader(br)
	if err != nil {
		return nil, fmt.Errorf("backup: not a k12r archive: %w", err)
	}
	dir, err := os.MkdirTemp("", "k12r-restore-")
	if err != nil {
		return nil, err
	}
	a := &Archive{dir: dir}
	fail := func(err error) (*Archive, error) { _ = a.Close(); return nil, err }
	if err := os.Mkdir(filepath.Join(dir, "db"), 0o700); err != nil {
		return fail(err)
	}
	var haveManifest, haveKube bool
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fail(fmt.Errorf("read archive: %w", err))
		}
		switch {
		case h.Name == manifestName:
			haveManifest = true
			err = json.NewDecoder(tr).Decode(&a.Manifest)
		case h.Name == kubeName:
			haveKube = true
			err = json.NewDecoder(tr).Decode(&a.Kube)
		case strings.HasPrefix(h.Name, dbDir) && strings.HasSuffix(h.Name, ".csv"):
			name := filepath.Base(h.Name)
			var f *os.File
			if f, err = os.Create(filepath.Join(dir, "db", name)); err == nil {
				_, err = io.Copy(f, tr)
				if cerr := f.Close(); err == nil {
					err = cerr
				}
			}
		}
		if err != nil {
			return fail(fmt.Errorf("read %s: %w", h.Name, err))
		}
	}
	if !haveManifest || !haveKube {
		return fail(errors.New("backup: archive is incomplete (manifest or Kubernetes objects missing)"))
	}
	if a.Manifest.Version != ManifestVersion {
		return fail(fmt.Errorf("backup: archive version %d is not supported", a.Manifest.Version))
	}
	return a, nil
}

// RestoreOptions selects what Restore writes.
type RestoreOptions struct {
	DB        *pgxpool.Pool // nil skips the database
	Client    client.Client // nil skips the Kubernetes objects
	Namespace string
	// Force restores a database whose schema version differs from the archive's.
	Force bool
}

// Restore writes an archive to PostgreSQL and the cluster. The database is
// replaced; Kubernetes objects are created or updated, never deleted.
func Restore(ctx context.Context, a *Archive, o RestoreOptions) error {
	if o.DB != nil {
		if len(a.Manifest.Tables) == 0 {
			return errors.New("backup: the archive holds no database dump")
		}
		if err := restoreDatabase(ctx, o.DB, a.Manifest.Tables, a.Table, a.Manifest.Schema, o.Force); err != nil {
			return err
		}
	}
	if o.Client != nil {
		return RestoreKube(ctx, o.Client, o.Namespace, &a.Kube)
	}
	return nil
}
