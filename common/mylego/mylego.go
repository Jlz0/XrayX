package mylego

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// defaultCertDirName is the directory (relative to the config directory or the
// working directory) that holds the ACME account and certificate files.
const defaultCertDirName = "cert"

// New creates a LegoCMD for the given certificate configuration.
func New(certConf *CertConfig) (*LegoCMD, error) {
	if certConf == nil {
		return nil, errors.New("mylego: nil cert config")
	}

	// Set default path to configPath/cert
	base := os.Getenv("XRAY_LOCATION_CONFIG")
	if base == "" {
		if cwd, err := os.Getwd(); err == nil {
			base = cwd
		} else {
			base = "."
		}
	}

	return &LegoCMD{
		C:    certConf,
		path: filepath.Join(base, defaultCertDirName),
	}, nil
}

func (l *LegoCMD) getPath() string {
	return l.path
}

// panicToError converts a recovered panic value into an error.
func panicToError(r any) error {
	switch x := r.(type) {
	case nil:
		return nil
	case string:
		return errors.New(x)
	case error:
		return x
	default:
		return fmt.Errorf("mylego: recovered from panic: %v", r)
	}
}

// DNSCert cert a domain using DNS API
func (l *LegoCMD) DNSCert() (certPath string, keyPath string, err error) {
	// The ACME client and its providers may panic on unexpected responses; keep
	// the panic from taking down the whole node.
	defer func() {
		if r := recover(); r != nil {
			certPath, keyPath, err = "", "", panicToError(r)
		}
	}()

	// Set Env for DNS configuration
	for key, value := range l.C.DNSEnv {
		if setErr := os.Setenv(strings.ToUpper(key), value); setErr != nil {
			return "", "", fmt.Errorf("set dns env %q: %w", key, setErr)
		}
	}

	// First check if the certificate exists
	if certPath, keyPath, err = l.checkCertFile(); err == nil {
		return certPath, keyPath, nil
	}
	if err = l.Run(); err != nil {
		return "", "", err
	}
	return l.checkCertFile()
}

// HTTPCert cert a domain using http methods
func (l *LegoCMD) HTTPCert() (certPath string, keyPath string, err error) {
	defer func() {
		if r := recover(); r != nil {
			certPath, keyPath, err = "", "", panicToError(r)
		}
	}()

	// First check if the certificate exists
	if certPath, keyPath, err = l.checkCertFile(); err == nil {
		return certPath, keyPath, nil
	}
	if err = l.Run(); err != nil {
		return "", "", err
	}
	return l.checkCertFile()
}

// RenewCert renew a domain cert
func (l *LegoCMD) RenewCert() (certPath string, keyPath string, ok bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			certPath, keyPath, ok, err = "", "", false, panicToError(r)
		}
	}()

	if ok, err = l.Renew(); err != nil {
		return "", "", false, err
	}

	var renewErr error
	certPath, keyPath, renewErr = l.checkCertFile()
	return certPath, keyPath, ok, renewErr
}

// checkCertFile reports the absolute certificate/key paths of the configured
// domain when both files exist.
func (l *LegoCMD) checkCertFile() (certPath, keyPath string, err error) {
	domain := l.C.CertDomain
	fileBase := sanitizedDomain(domain)
	certDir := filepath.Join(l.getPath(), baseCertificatesFolderName)

	keyPath = filepath.Join(certDir, fileBase+".key")
	certPath = filepath.Join(certDir, fileBase+".crt")

	if _, statErr := os.Stat(keyPath); statErr != nil {
		return "", "", fmt.Errorf("cert key failed: %s: %w", domain, statErr)
	}
	if _, statErr := os.Stat(certPath); statErr != nil {
		return "", "", fmt.Errorf("cert cert failed: %s: %w", domain, statErr)
	}

	absKeyPath, err := filepath.Abs(keyPath)
	if err != nil {
		return "", "", fmt.Errorf("resolve key path %s: %w", keyPath, err)
	}
	absCertPath, err := filepath.Abs(certPath)
	if err != nil {
		return "", "", fmt.Errorf("resolve cert path %s: %w", certPath, err)
	}
	return absCertPath, absKeyPath, nil
}
