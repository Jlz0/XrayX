package mylego

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	log "github.com/sirupsen/logrus"

	"github.com/go-acme/lego/v4/certcrypto"
	"github.com/go-acme/lego/v4/certificate"
	"golang.org/x/net/idna"
)

const (
	baseCertificatesFolderName = "certificates"
)

// CertificatesStorage a certificates' storage.
//
// rootPath:
//
//	./.lego/certificates/
//	     │      └── root certificates directory
//	     └── "path" option
//
// archivePath:
//
//	./.lego/archives/
//	     │      └── archived certificates directory
//	     └── "path" option
type CertificatesStorage struct {
	rootPath string
	pem      bool
}

// NewCertificatesStorage create a new certificates storage.
func NewCertificatesStorage(path string) *CertificatesStorage {
	return &CertificatesStorage{
		rootPath: filepath.Join(path, baseCertificatesFolderName),
	}
}

// CreateRootFolder creates the certificate root folder.
func (s *CertificatesStorage) CreateRootFolder() error {
	if err := createNonExistingFolder(s.rootPath); err != nil {
		return fmt.Errorf("create certificate path %s: %w", s.rootPath, err)
	}
	return nil
}

// GetRootPath returns the certificate root path.
func (s *CertificatesStorage) GetRootPath() string {
	return s.rootPath
}

// SaveResource writes the certificate, key and metadata of a resource.
func (s *CertificatesStorage) SaveResource(certRes *certificate.Resource) error {
	if certRes == nil {
		return fmt.Errorf("mylego: nil certificate resource")
	}
	if err := os.MkdirAll(s.rootPath, 0o700); err != nil {
		return fmt.Errorf("create certificate path %s: %w", s.rootPath, err)
	}

	domain := certRes.Domain

	// We store the certificate, private key and metadata in different files
	// as web servers would not be able to work with a combined file.
	if err := s.WriteFile(domain, ".crt", certRes.Certificate); err != nil {
		return fmt.Errorf("save certificate for domain %s: %w", domain, err)
	}

	if certRes.IssuerCertificate != nil {
		if err := s.WriteFile(domain, ".issuer.crt", certRes.IssuerCertificate); err != nil {
			return fmt.Errorf("save issuer certificate for domain %s: %w", domain, err)
		}
	}

	if certRes.PrivateKey != nil {
		// if we were given a CSR, we don't know the private key
		if err := s.WriteFile(domain, ".key", certRes.PrivateKey); err != nil {
			return fmt.Errorf("save private key for domain %s: %w", domain, err)
		}

		if s.pem {
			joined := bytes.Join([][]byte{certRes.Certificate, certRes.PrivateKey}, nil)
			if err := s.WriteFile(domain, ".pem", joined); err != nil {
				return fmt.Errorf("save certificate and private key in .pem for domain %s: %w", domain, err)
			}
		}
	} else if s.pem {
		// we don't have the private key; can't write the .pem file
		return fmt.Errorf("cannot save pem without private key for domain %s: certificate was obtained from a CSR", domain)
	}

	jsonBytes, err := json.MarshalIndent(certRes, "", "\t")
	if err != nil {
		return fmt.Errorf("marshal certificate resource for domain %s: %w", domain, err)
	}
	if err := s.WriteFile(domain, ".json", jsonBytes); err != nil {
		return fmt.Errorf("save certificate resource for domain %s: %w", domain, err)
	}
	return nil
}

// ReadResource reads the metadata of a certificate resource.
func (s *CertificatesStorage) ReadResource(domain string) (certificate.Resource, error) {
	var resource certificate.Resource

	raw, err := s.ReadFile(domain, ".json")
	if err != nil {
		return resource, fmt.Errorf("load metadata for domain %s: %w", domain, err)
	}
	if err := json.Unmarshal(raw, &resource); err != nil {
		return resource, fmt.Errorf("parse metadata for domain %s: %w", domain, err)
	}
	return resource, nil
}

// ExistsFile reports whether the certificate file exists.
func (s *CertificatesStorage) ExistsFile(domain, extension string) bool {
	filePath := s.GetFileName(domain, extension)
	if _, err := os.Stat(filePath); err != nil {
		if !os.IsNotExist(err) {
			log.WithError(err).WithField("path", filePath).Warn("mylego: stat certificate file")
		}
		return false
	}
	return true
}

// ReadFile reads a certificate file.
func (s *CertificatesStorage) ReadFile(domain, extension string) ([]byte, error) {
	return os.ReadFile(s.GetFileName(domain, extension))
}

// GetFileName returns the path of a certificate file.
func (s *CertificatesStorage) GetFileName(domain, extension string) string {
	filename := sanitizedDomain(domain) + extension
	return filepath.Join(s.rootPath, filename)
}

// ReadCertificate reads and parses a PEM certificate file.
func (s *CertificatesStorage) ReadCertificate(domain, extension string) ([]*x509.Certificate, error) {
	content, err := s.ReadFile(domain, extension)
	if err != nil {
		return nil, err
	}

	// The input may be a bundle or a single certificate.
	return certcrypto.ParsePEMBundle(content)
}

// WriteFile writes a certificate file.
func (s *CertificatesStorage) WriteFile(domain, extension string, data []byte) error {
	var baseFileName = sanitizedDomain(domain)

	filePath := filepath.Join(s.rootPath, baseFileName+extension)

	return os.WriteFile(filePath, data, filePerm)
}

// sanitizedDomain Make sure no funny chars are in the cert names (like wildcards ;)).
//
// An IDNA conversion failure falls back to a conservative character filter
// instead of panicking: a broken domain must not take down the process.
func sanitizedDomain(domain string) string {
	replaced := strings.ReplaceAll(domain, "*", "_")
	safe, err := idna.ToASCII(replaced)
	if err == nil {
		return safe
	}
	log.WithError(err).WithField("domain", domain).Warn("mylego: sanitize domain, fallback to filtered name")
	var b strings.Builder
	for _, r := range replaced {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '.', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	return b.String()
}
