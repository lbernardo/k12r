package backup

import (
	"context"
	"encoding/json"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lbernardo/k12r/internal/apitypes"
)

// Defaults and bounds.
const (
	DefaultSchedule  = "0 3 * * *"
	DefaultRetention = 7
	MaxRetention     = 365
)

// Settings is the whole backup configuration.
type Settings struct {
	Enabled     bool        `json:"enabled"`
	Schedule    string      `json:"schedule"`
	Retention   int         `json:"retention"` // archives kept, newest first
	S3          S3Config    `json:"s3"`
	Credentials Credentials `json:"-"`
}

// Validate checks what can be checked without connecting.
func (s *Settings) Validate() error {
	if _, err := ParseSchedule(s.Schedule); err != nil {
		return err
	}
	if s.Retention < 1 || s.Retention > MaxRetention {
		return fmt.Errorf("retention must be between 1 and %d archives", MaxRetention)
	}
	if s.S3.Bucket == "" {
		return fmt.Errorf("S3 bucket is required")
	}
	if s.Credentials.AccessKeyID == "" || s.Credentials.SecretAccessKey == "" {
		return fmt.Errorf("S3 access key and secret key are required")
	}
	return nil
}

// Store persists the settings configured in the console and the last result.
// It is the seam where a generic settings store can replace the Secret-backed one.
type Store interface {
	Load(ctx context.Context) (Settings, *apitypes.BackupResult, error)
	Save(ctx context.Context, s Settings) error
	SaveResult(ctx context.Context, r apitypes.BackupResult) error
}

// SecretName is the Secret holding the console-managed settings.
const SecretName = "k12r-backup"

// SecretStore keeps the settings in one Secret of the manager's namespace:
// the credentials never leave the Kubernetes Secret machinery (RBAC and, when
// the cluster enables it, encryption at rest in etcd).
type SecretStore struct {
	Client    client.Client
	Namespace string
}

func (s *SecretStore) get(ctx context.Context) (*corev1.Secret, error) {
	var sec corev1.Secret
	err := s.Client.Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: SecretName}, &sec)
	if apierrors.IsNotFound(err) {
		return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: s.Namespace, Name: SecretName}}, nil
	}
	return &sec, err
}

func (s *SecretStore) Load(ctx context.Context) (Settings, *apitypes.BackupResult, error) {
	out := Settings{Schedule: DefaultSchedule, Retention: DefaultRetention}
	sec, err := s.get(ctx)
	if err != nil {
		return out, nil, err
	}
	if b := sec.Data["config"]; len(b) > 0 {
		if err := json.Unmarshal(b, &out); err != nil {
			return out, nil, fmt.Errorf("decode backup settings: %w", err)
		}
	}
	out.Credentials = Credentials{
		AccessKeyID: string(sec.Data["access-key-id"]), SecretAccessKey: string(sec.Data["secret-access-key"]),
		Passphrase: string(sec.Data["passphrase"]),
	}
	var res *apitypes.BackupResult
	if b := sec.Data["last-result"]; len(b) > 0 {
		res = &apitypes.BackupResult{}
		if err := json.Unmarshal(b, res); err != nil {
			res = nil
		}
	}
	return out, res, nil
}

func (s *SecretStore) write(ctx context.Context, mutate func(*corev1.Secret) error) error {
	sec, err := s.get(ctx)
	if err != nil {
		return err
	}
	if sec.Data == nil {
		sec.Data = map[string][]byte{}
	}
	if err := mutate(sec); err != nil {
		return err
	}
	if sec.ResourceVersion == "" {
		return s.Client.Create(ctx, sec)
	}
	return s.Client.Update(ctx, sec)
}

func (s *SecretStore) Save(ctx context.Context, st Settings) error {
	return s.write(ctx, func(sec *corev1.Secret) error {
		cfg, err := json.Marshal(st)
		if err != nil {
			return err
		}
		sec.Data["config"] = cfg
		for k, v := range map[string]string{"access-key-id": st.Credentials.AccessKeyID,
			"secret-access-key": st.Credentials.SecretAccessKey, "passphrase": st.Credentials.Passphrase} {
			if v == "" {
				delete(sec.Data, k)
			} else {
				sec.Data[k] = []byte(v)
			}
		}
		return nil
	})
}

func (s *SecretStore) SaveResult(ctx context.Context, r apitypes.BackupResult) error {
	return s.write(ctx, func(sec *corev1.Secret) error {
		b, err := json.Marshal(r)
		sec.Data["last-result"] = b
		return err
	})
}
