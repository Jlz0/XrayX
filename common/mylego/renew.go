package mylego

import (
	"crypto"
	"crypto/x509"
	"fmt"
	"time"

	log "github.com/sirupsen/logrus"

	"github.com/go-acme/lego/v4/certcrypto"
	"github.com/go-acme/lego/v4/certificate"
	"github.com/go-acme/lego/v4/lego"
)

// Renew renews the certificate of the configured domain when it is close to
// expiry.
func (l *LegoCMD) Renew() (bool, error) {
	account, client, err := setup(NewAccountsStorage(l))
	if err != nil {
		return false, err
	}
	if err := setupChallenges(l, client); err != nil {
		return false, err
	}

	if account.Registration == nil {
		return false, fmt.Errorf("account %s is not registered: issue a certificate first", account.Email)
	}

	return renewForDomains(l.C.CertDomain, client, NewCertificatesStorage(l.path))
}

func renewForDomains(domain string, client *lego.Client, certsStorage *CertificatesStorage) (bool, error) {
	// load the cert resource from files.
	// We store the certificate, private key and metadata in different files
	// as web servers would not be able to work with a combined file.
	certificates, err := certsStorage.ReadCertificate(domain, ".crt")
	if err != nil {
		return false, fmt.Errorf("load certificate for domain %s: %w", domain, err)
	}
	if len(certificates) == 0 {
		return false, fmt.Errorf("no certificate found for domain %s", domain)
	}

	cert := certificates[0]

	if !needRenewal(cert, domain, 30) {
		return false, nil
	}

	// This is just meant to be informal for the user.
	timeLeft := cert.NotAfter.Sub(time.Now().UTC())
	log.WithField("domain", domain).Infof("acme: trying renewal with %d hours remaining", int(timeLeft.Hours()))

	certDomains := certcrypto.ExtractDomains(cert)

	var privateKey crypto.PrivateKey
	request := certificate.ObtainRequest{
		Domains:    certDomains,
		Bundle:     true,
		PrivateKey: privateKey,
	}
	certRes, err := client.Certificate.Obtain(request)
	if err != nil {
		return false, fmt.Errorf("obtain certificate for domain %s: %w", domain, err)
	}

	if err := certsStorage.SaveResource(certRes); err != nil {
		return false, err
	}

	return true, nil
}

// needRenewal reports whether the certificate should be renewed. A CA
// certificate at the head of a bundle is a broken file, so it is treated as
// "renew now" instead of aborting the process.
func needRenewal(x509Cert *x509.Certificate, domain string, days int) bool {
	if x509Cert == nil {
		log.WithField("domain", domain).Error("mylego: nil certificate, renewal required")
		return true
	}

	if x509Cert.IsCA {
		log.WithField("domain", domain).Error("mylego: certificate bundle starts with a CA certificate")
		return true
	}

	if days >= 0 {
		notAfter := int(time.Until(x509Cert.NotAfter).Hours() / 24.0)
		if notAfter > days {
			log.WithField("domain", domain).Infof("acme: certificate expires in %d days (renew threshold %d): no renewal", notAfter, days)
			return false
		}
	}

	return true
}
