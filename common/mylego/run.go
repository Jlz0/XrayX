package mylego

import (
	"fmt"

	log "github.com/sirupsen/logrus"

	"github.com/go-acme/lego/v4/certificate"
	"github.com/go-acme/lego/v4/lego"
	"github.com/go-acme/lego/v4/registration"
)

const rootPathWarningMessage = `your account credentials have been saved in your Let's Encrypt configuration directory at "%s".
You should make a secure backup of this folder now: it also contains certificates and private keys obtained from Let's Encrypt.`

// Run registers the account when needed and obtains a certificate.
func (l *LegoCMD) Run() error {
	accountsStorage := NewAccountsStorage(l)

	account, client, err := setup(accountsStorage)
	if err != nil {
		return err
	}
	if err := setupChallenges(l, client); err != nil {
		return err
	}

	if account.Registration == nil {
		reg, err := client.Registration.Register(registration.RegisterOptions{TermsOfServiceAgreed: true})
		if err != nil {
			return fmt.Errorf("register ACME account: %w", err)
		}
		account.Registration = reg
		if err := accountsStorage.Save(account); err != nil {
			return fmt.Errorf("save ACME account: %w", err)
		}
		log.Warnf(rootPathWarningMessage, accountsStorage.GetRootPath())
	}

	certsStorage := NewCertificatesStorage(l.path)
	if err := certsStorage.CreateRootFolder(); err != nil {
		return err
	}

	cert, err := obtainCertificate([]string{l.C.CertDomain}, client)
	if err != nil {
		// Without a partial certificate there is nothing to persist, so stop here.
		return fmt.Errorf("obtain certificate for %s: %w", l.C.CertDomain, err)
	}

	if err := certsStorage.SaveResource(cert); err != nil {
		return err
	}
	return nil
}

func obtainCertificate(domains []string, client *lego.Client) (*certificate.Resource, error) {
	if len(domains) > 0 {
		// obtain a certificate, generating a new private key
		request := certificate.ObtainRequest{
			Domains: domains,
			Bundle:  true,
		}
		return client.Certificate.Obtain(request)
	}
	return nil, fmt.Errorf("not a valid domain")
}
