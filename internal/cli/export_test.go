package cli

import "crypto/x509"

// SetSystemRoots replaces the system roots for a test and returns a restore func.
func SetSystemRoots(p *x509.CertPool) func() {
	old := systemRoots
	systemRoots = p
	return func() { systemRoots = old }
}
