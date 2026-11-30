package mylego

import (
	"crypto"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	log "github.com/sirupsen/logrus"

	"github.com/go-acme/lego/v4/certcrypto"
	"github.com/go-acme/lego/v4/lego"
	"github.com/go-acme/lego/v4/registration"
	"golang.org/x/crypto/acme"
)

const (
	baseAccountsRootFolderName = "accounts"
	baseKeysFolderName         = "keys"
	accountFileName            = "account.json"
)

// AccountsStorage A storage for account data.
//
// rootPath:
//
//	./.lego/accounts/
//	     │      └── root accounts directory
//	     └── "path" option
//
// rootUserPath:
//
//	./.lego/accounts/localhost_14000/hubert@hubert.com/
//	     │      │             │             └── userID ("email" option)
//	     │      │             └── CA server ("server" option)
//	     │      └── root accounts directory
//	     └── "path" option
//
// keysPath:
//
//	./.lego/accounts/localhost_14000/hubert@hubert.com/keys/
//	     │      │             │             │           └── root keys directory
//	     │      │             │             └── userID ("email" option)
//	     │      │             └── CA server ("server" option)
//	     │      └── root accounts directory
//	     └── "path" option
//
// accountFilePath:
//
//	./.lego/accounts/localhost_14000/hubert@hubert.com/account.json
//	     │      │             │             │             └── account file
//	     │      │             │             └── userID ("email" option)
//	     │      │             └── CA server ("server" option)
//	     │      └── root accounts directory
//	     └── "path" option
type AccountsStorage struct {
	userID          string
	rootPath        string
	rootUserPath    string
	keysPath        string
	accountFilePath string
}

// NewAccountsStorage Creates a new AccountsStorage.
func NewAccountsStorage(l *LegoCMD) *AccountsStorage {
	email := l.C.Email

	serverHost := "acme-v02.api.letsencrypt.org"
	if serverURL, err := url.Parse(acme.LetsEncryptURL); err == nil && serverURL.Host != "" {
		serverHost = serverURL.Host
	} else if err != nil {
		log.WithError(err).Warn("mylego: parse ACME server url, fallback to default host")
	}

	rootPath := filepath.Join(l.path, baseAccountsRootFolderName)
	serverPath := strings.NewReplacer(":", "_", "/", string(os.PathSeparator)).Replace(serverHost)
	accountsPath := filepath.Join(rootPath, serverPath)
	rootUserPath := filepath.Join(accountsPath, email)

	return &AccountsStorage{
		userID:          email,
		rootPath:        rootPath,
		rootUserPath:    rootUserPath,
		keysPath:        filepath.Join(rootUserPath, baseKeysFolderName),
		accountFilePath: filepath.Join(rootUserPath, accountFileName),
	}
}

// ExistsAccountFilePath reports whether the account file exists.
func (s *AccountsStorage) ExistsAccountFilePath() bool {
	if _, err := os.Stat(s.accountFilePath); err != nil {
		if !os.IsNotExist(err) {
			log.WithError(err).WithField("account", s.userID).Warn("mylego: stat account file")
		}
		return false
	}
	return true
}

// GetRootPath returns the root path of the accounts.
func (s *AccountsStorage) GetRootPath() string {
	return s.rootPath
}

// GetRootUserPath returns the root path of the account.
func (s *AccountsStorage) GetRootUserPath() string {
	return s.rootUserPath
}

// GetUserID returns the account email.
func (s *AccountsStorage) GetUserID() string {
	return s.userID
}

// Save writes the account to disk.
func (s *AccountsStorage) Save(account *Account) error {
	jsonBytes, err := json.MarshalIndent(account, "", "\t")
	if err != nil {
		return fmt.Errorf("marshal account %s: %w", s.userID, err)
	}
	if err := os.WriteFile(s.accountFilePath, jsonBytes, filePerm); err != nil {
		return fmt.Errorf("write account %s: %w", s.userID, err)
	}
	return nil
}

// LoadAccount loads the account from disk and recovers the registration when it
// is missing.
func (s *AccountsStorage) LoadAccount(privateKey crypto.PrivateKey) (*Account, error) {
	fileBytes, err := os.ReadFile(s.accountFilePath)
	if err != nil {
		return nil, fmt.Errorf("load account file for %s: %w", s.userID, err)
	}

	var account Account
	if err := json.Unmarshal(fileBytes, &account); err != nil {
		return nil, fmt.Errorf("parse account file for %s: %w", s.userID, err)
	}

	account.key = privateKey

	if account.Registration == nil || account.Registration.Body.Status == "" {
		reg, err := tryRecoverRegistration(privateKey)
		if err != nil {
			return nil, fmt.Errorf("recover registration for %s: %w", s.userID, err)
		}
		account.Registration = reg
		if err := s.Save(&account); err != nil {
			return nil, fmt.Errorf("save recovered account for %s: %w", s.userID, err)
		}
	}

	return &account, nil
}

// GetPrivateKey loads the account private key, generating it when missing.
func (s *AccountsStorage) GetPrivateKey(keyType certcrypto.KeyType) (crypto.PrivateKey, error) {
	accKeyPath := filepath.Join(s.keysPath, s.userID+".key")

	if _, err := os.Stat(accKeyPath); err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("stat account key %s: %w", accKeyPath, err)
		}
		log.WithField("account", s.userID).Infof("mylego: no account key found, generating a %s key", keyType)
		if err := s.createKeysFolder(); err != nil {
			return nil, err
		}
		privateKey, err := generatePrivateKey(accKeyPath, keyType)
		if err != nil {
			return nil, fmt.Errorf("generate %s private account key for %s: %w", keyType, s.userID, err)
		}
		log.WithField("path", accKeyPath).Debug("mylego: private account key saved")
		return privateKey, nil
	}

	privateKey, err := loadPrivateKey(accKeyPath)
	if err != nil {
		return nil, fmt.Errorf("load private key from %s: %w", accKeyPath, err)
	}
	return privateKey, nil
}

func (s *AccountsStorage) createKeysFolder() error {
	if err := createNonExistingFolder(s.keysPath); err != nil {
		return fmt.Errorf("create key directory for account %s: %w", s.userID, err)
	}
	return nil
}

func generatePrivateKey(file string, keyType certcrypto.KeyType) (crypto.PrivateKey, error) {
	privateKey, err := certcrypto.GeneratePrivateKey(keyType)
	if err != nil {
		return nil, err
	}

	certOut, err := os.Create(file)
	if err != nil {
		return nil, err
	}

	pemKey := certcrypto.PEMBlock(privateKey)
	encodeErr := pem.Encode(certOut, pemKey)
	closeErr := certOut.Close()
	if encodeErr != nil {
		return nil, encodeErr
	}
	if closeErr != nil {
		return nil, closeErr
	}

	return privateKey, nil
}

func loadPrivateKey(file string) (crypto.PrivateKey, error) {
	keyBytes, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}

	keyBlock, _ := pem.Decode(keyBytes)
	if keyBlock == nil {
		return nil, errors.New("no PEM block found in private key file")
	}

	switch keyBlock.Type {
	case "RSA PRIVATE KEY":
		return x509.ParsePKCS1PrivateKey(keyBlock.Bytes)
	case "EC PRIVATE KEY":
		return x509.ParseECPrivateKey(keyBlock.Bytes)
	}

	return nil, fmt.Errorf("unknown private key type %q", keyBlock.Type)
}

func tryRecoverRegistration(privateKey crypto.PrivateKey) (*registration.Resource, error) {
	// couldn't load account but got a key. Try to look the account up.
	config := lego.NewConfig(&Account{key: privateKey})
	config.CADirURL = acme.LetsEncryptURL
	config.UserAgent = "lego-cli/dev"

	client, err := lego.NewClient(config)
	if err != nil {
		return nil, err
	}

	reg, err := client.Registration.ResolveAccountByKey()
	if err != nil {
		return nil, err
	}
	return reg, nil
}
