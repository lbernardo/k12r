package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/jackc/pgx/v5/pgxpool"

	k12rv1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/backup"
	"github.com/lbernardo/k12r/internal/store"
)

func addS3Flags(f *pflag.FlagSet, c *backup.S3Config, prefix string) {
	f.StringVar(&c.Endpoint, prefix+"s3-endpoint", "", "S3 endpoint (host:port or URL); empty: AWS S3")
	f.StringVar(&c.Region, prefix+"s3-region", "", "S3 region")
	f.StringVar(&c.Bucket, prefix+"s3-bucket", "", "S3 bucket")
	f.StringVar(&c.Prefix, prefix+"s3-prefix", "", "Key prefix of the backups inside the bucket")
	f.BoolVar(&c.UsePathStyle, prefix+"s3-path-style", false, "Use path-style addressing (MinIO and most S3-compatible services)")
}

func backupCredentialsFromEnv() backup.Credentials {
	return backup.Credentials{
		AccessKeyID:     os.Getenv("K12R_BACKUP_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("K12R_BACKUP_SECRET_ACCESS_KEY"),
		Passphrase:      os.Getenv("K12R_BACKUP_PASSPHRASE"),
	}
}

func newRestoreCommand() *cobra.Command {
	var (
		file, key, dsn, namespace string
		s3                        backup.S3Config
		skipDB, skipKube, force   bool
	)
	cmd := &cobra.Command{
		Use:   "restore",
		Short: "Restore a backup into PostgreSQL and the cluster",
		Long: `Restore replaces the content of the PostgreSQL tables with the backup's and creates or
updates the k12r custom resources and Secrets it holds. Stop the manager first
(kubectl scale deployment/<name> --replicas=0): it must not write while restoring.

The archive comes from --file or from S3 (--s3-key plus the --s3-* flags). The S3 keys and the
archive passphrase are read from K12R_BACKUP_ACCESS_KEY_ID, K12R_BACKUP_SECRET_ACCESS_KEY and
K12R_BACKUP_PASSPHRASE. The Kubernetes API is reached through the usual kubeconfig / in-cluster config.`,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if (file == "") == (key == "") {
				return errors.New("pass exactly one of --file and --s3-key")
			}
			ctx := cmd.Context()
			creds := backupCredentialsFromEnv()
			in, err := openArchive(ctx, file, key, s3, creds)
			if err != nil {
				return err
			}
			defer func() { _ = in.Close() }()
			a, err := backup.Open(in, creds.Passphrase)
			if err != nil {
				return err
			}
			defer func() { _ = a.Close() }()
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Archive of %s: %d tables, objects %v\n", a.Manifest.CreatedAt.Format("2006-01-02 15:04:05Z"), len(a.Manifest.Tables), a.Manifest.Objects)

			opts := backup.RestoreOptions{Namespace: namespace, Force: force}
			var pool *pgxpool.Pool
			if !skipDB {
				if dsn == "" {
					return errors.New("--database-url (or K12R_DATABASE_URL) is required unless --skip-database")
				}
				// store.Open applies migrations, which makes the restore target a current schema.
				db, err := store.Open(ctx, dsn)
				if err != nil {
					return fmt.Errorf("open database: %w", err)
				}
				defer db.Close()
				pool = db.Pool
				opts.DB = pool
			}
			if !skipKube {
				scheme := runtime.NewScheme()
				utilruntime.Must(clientgoscheme.AddToScheme(scheme))
				utilruntime.Must(k12rv1alpha1.AddToScheme(scheme))
				cfg, err := ctrl.GetConfig()
				if err != nil {
					return fmt.Errorf("load kubeconfig: %w", err)
				}
				if opts.Client, err = client.New(cfg, client.Options{Scheme: scheme}); err != nil {
					return fmt.Errorf("create Kubernetes client: %w", err)
				}
			}
			if err := backup.Restore(ctx, a, opts); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Restore completed. Start the manager again.")
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&file, "file", "", "Local archive (k12r-backup-*.tar.gz or .tar.gz.enc)")
	f.StringVar(&key, "s3-key", "", "Object key of the archive in the bucket")
	addS3Flags(f, &s3, "")
	f.StringVar(&dsn, "database-url", os.Getenv("K12R_DATABASE_URL"), "PostgreSQL DSN (env K12R_DATABASE_URL)")
	f.StringVar(&namespace, "namespace", envOr("POD_NAMESPACE", "k12r-system"), "Namespace holding k12r secrets")
	f.BoolVar(&skipDB, "skip-database", false, "Do not restore PostgreSQL")
	f.BoolVar(&skipKube, "skip-kubernetes", false, "Do not restore custom resources and Secrets")
	f.BoolVar(&force, "force", false, "Restore even if the database schema version differs from the backup's")
	return cmd
}

func openArchive(ctx context.Context, file, key string, s3 backup.S3Config, creds backup.Credentials) (io.ReadCloser, error) {
	if file != "" {
		return os.Open(file)
	}
	st, err := backup.NewS3(s3, creds)
	if err != nil {
		return nil, err
	}
	return st.Get(ctx, key)
}
