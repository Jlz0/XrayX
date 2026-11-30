package mylego_test

import (
	"os"
	"testing"

	"github.com/Jlz0/XrayX/common/mylego"
)

// acmeIntegrationEnv guards the tests below: they talk to the real ACME
// directory, need a reachable domain and write account material into the
// package directory, so they only run on demand.
const acmeIntegrationEnv = "XRAYX_ACME_INTEGRATION"

func requireACME(t *testing.T) {
	t.Helper()
	if os.Getenv(acmeIntegrationEnv) == "" {
		t.Skipf("set %s=1 to run the ACME integration test", acmeIntegrationEnv)
	}
}

func TestLegoClient(t *testing.T) {
	_, err := mylego.New(&mylego.CertConfig{})
	if err != nil {
		t.Error(err)
	}

	if _, err := mylego.New(nil); err == nil {
		t.Error("want an error for a nil config")
	}
}

func TestLegoDNSCert(t *testing.T) {
	requireACME(t)

	lego, err := mylego.New(&mylego.CertConfig{
		CertDomain: "node1.test.com",
		Provider:   "alidns",
		Email:      "test@gmail.com",
		DNSEnv: map[string]string{
			"ALICLOUD_ACCESS_KEY": "aaa",
			"ALICLOUD_SECRET_KEY": "bbb",
		},
	},
	)
	if err != nil {
		t.Error(err)
	}

	certPath, keyPath, err := lego.DNSCert()
	if err != nil {
		t.Error(err)
	}
	t.Log(certPath)
	t.Log(keyPath)
}

func TestLegoHTTPCert(t *testing.T) {
	requireACME(t)

	lego, err := mylego.New(&mylego.CertConfig{
		CertMode:   "http",
		CertDomain: "node1.test.com",
		Email:      "test@gmail.com",
	})
	if err != nil {
		t.Error(err)
	}

	certPath, keyPath, err := lego.HTTPCert()
	if err != nil {
		t.Error(err)
	}
	t.Log(certPath)
	t.Log(keyPath)
}

func TestLegoRenewCert(t *testing.T) {
	requireACME(t)

	lego, err := mylego.New(&mylego.CertConfig{
		CertDomain: "node1.test.com",
		Email:      "test@gmail.com",
		Provider:   "alidns",
		DNSEnv: map[string]string{
			"ALICLOUD_ACCESS_KEY": "aaa",
			"ALICLOUD_SECRET_KEY": "bbb",
		},
	})
	if err != nil {
		t.Error(err)
	}
	lego.C.CertMode = "http"
	certPath, keyPath, ok, err := lego.RenewCert()
	if err != nil {
		t.Error(err)
	}
	t.Log(certPath)
	t.Log(keyPath)
	t.Log(ok)

	lego.C.CertMode = "dns"
	certPath, keyPath, ok, err = lego.RenewCert()
	if err != nil {
		t.Error(err)
	}
	t.Log(certPath)
	t.Log(keyPath)
	t.Log(ok)
}
