package cli

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"github.com/lbernardo/k12r/internal/apitypes"
)

const contextPrefix = "k12r-"

func userEntry(cfg Config) (string, error) {
	u, err := url.Parse(cfg.Server)
	if err != nil {
		return "", err
	}
	host := u.Hostname()
	if port := u.Port(); port != "" {
		host += "-" + port
	}
	return "k12r@" + host, nil
}

func pathOptions(kubeconfig string) *clientcmd.PathOptions {
	po := clientcmd.NewDefaultPathOptions()
	if kubeconfig != "" {
		po.LoadingRules.ExplicitPath = kubeconfig
		po.GlobalFile = kubeconfig
		po.EnvVar = ""
	}
	return po
}

// UseCluster adds (or refreshes) the cluster's context and makes it current.
func UseCluster(kubeconfig string, p Paths, cfg Config, cluster apitypes.Cluster) (string, error) {
	user, err := userEntry(cfg)
	if err != nil {
		return "", err
	}
	po := pathOptions(kubeconfig)
	kc, err := po.GetStartingConfig()
	if err != nil {
		return "", fmt.Errorf("load kubeconfig: %w", err)
	}
	name := contextPrefix + cluster.Name
	c := clientcmdapi.NewCluster()
	c.Server = cluster.Server
	if _, err := os.Stat(p.ServerCA()); err == nil {
		c.CertificateAuthority = p.ServerCA()
	}
	kc.Clusters[name] = c
	a := clientcmdapi.NewAuthInfo()
	a.ClientCertificate, a.ClientKey = p.Cert(), p.Key()
	kc.AuthInfos[user] = a
	ctx := clientcmdapi.NewContext()
	ctx.Cluster, ctx.AuthInfo = name, user
	kc.Contexts[name] = ctx
	kc.CurrentContext = name
	if err := clientcmd.ModifyConfig(po, *kc, false); err != nil {
		return "", fmt.Errorf("write kubeconfig: %w", err)
	}
	return name, nil
}

// RemoveFromKubeconfig drops every k12r context, cluster and user of this server.
func RemoveFromKubeconfig(kubeconfig string, cfg Config) error {
	user, err := userEntry(cfg)
	if err != nil {
		return err
	}
	po := pathOptions(kubeconfig)
	kc, err := po.GetStartingConfig()
	if err != nil {
		return fmt.Errorf("load kubeconfig: %w", err)
	}
	for name, ctx := range kc.Contexts {
		if ctx.AuthInfo != user {
			continue
		}
		delete(kc.Contexts, name)
		if strings.HasPrefix(ctx.Cluster, contextPrefix) {
			delete(kc.Clusters, ctx.Cluster)
		}
		if kc.CurrentContext == name {
			kc.CurrentContext = ""
		}
	}
	delete(kc.AuthInfos, user)
	return clientcmd.ModifyConfig(po, *kc, false)
}

// Logout removes the kubeconfig entries and the stored key and certificate.
// The server and CA saved by Init stay.
func Logout(p Paths, kubeconfig string) error {
	cfg, err := LoadConfig(p)
	if err != nil {
		return err
	}
	if cfg.Username == "" {
		return ErrNotLoggedIn
	}
	if err := RemoveFromKubeconfig(kubeconfig, cfg); err != nil {
		return err
	}
	for _, f := range []string{p.Key(), p.Cert()} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	// The server and its CA are settings (`k12r init`), not part of the login.
	return saveConfig(p, Config{Server: cfg.Server})
}
