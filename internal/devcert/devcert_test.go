package devcert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

func TestLoadOrCreate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "greenroom")
	ca, err := LoadOrCreate(dir, now)
	if err != nil {
		t.Fatal(err)
	}
	if !ca.Created || ca.CertPath != filepath.Join(dir, CertFile) || !ca.Cert.IsCA || !ca.Cert.MaxPathLenZero {
		t.Fatalf("new CA: %+v", ca)
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{filepath.Join(dir, KeyFile): 0o600, dir: 0o700} {
			if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != want {
				t.Errorf("%s: mode %v (%v), want %v", path, fi.Mode().Perm(), err, want)
			}
		}
	}

	again, err := LoadOrCreate(dir, now.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if again.Created || again.Cert.SerialNumber.Cmp(ca.Cert.SerialNumber) != 0 {
		t.Fatal("a second run made a new CA; the user would have to trust it again")
	}

	// Close to expiring, it is replaced.
	renewed, err := LoadOrCreate(dir, ca.Cert.NotAfter.Add(-10*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !renewed.Created || renewed.Cert.SerialNumber.Cmp(ca.Cert.SerialNumber) == 0 {
		t.Fatal("a CA about to expire was kept")
	}

	// A damaged one is reported, not silently replaced.
	if err := os.WriteFile(filepath.Join(dir, KeyFile), []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreate(dir, now); err == nil || !strings.Contains(err.Error(), "Delete "+CertFile) {
		t.Fatalf("a damaged CA: %v", err)
	}
}

func TestLeaf(t *testing.T) {
	ca, err := LoadOrCreate(t.TempDir(), now)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := ca.Leaf([]string{"localhost", "127.0.0.1", "::1", "lms.e2e.test", "localhost"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(cert.Leaf.DNSNames) != 2 || len(cert.Leaf.IPAddresses) != 2 || len(cert.Certificate) != 2 {
		t.Fatalf("leaf names %v %v, chain of %d", cert.Leaf.DNSNames, cert.Leaf.IPAddresses, len(cert.Certificate))
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca.Cert)
	for _, name := range []string{"localhost", "127.0.0.1", "::1", "lms.e2e.test"} {
		if _, err := cert.Leaf.Verify(x509.VerifyOptions{DNSName: name, Roots: roots, CurrentTime: now}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := cert.Leaf.Verify(x509.VerifyOptions{DNSName: "localhost", Roots: roots, CurrentTime: now.Add(8 * 24 * time.Hour)}); err == nil {
		t.Error("the leaf is still valid after a week")
	}

	for _, host := range []string{"example.com", "lms.school.edu", "10.0.0.5", "0.0.0.0"} {
		if _, err := ca.Leaf([]string{"localhost", host}, now); err == nil || !strings.Contains(err.Error(), "--tls-cert") {
			t.Errorf("%s: %v", host, err)
		}
	}
}

// Even a certificate signed with the CA's own key, bypassing Leaf, is not
// accepted for a real domain: the name constraints are in the CA itself.
func TestNameConstraintsHold(t *testing.T) {
	ca, err := LoadOrCreate(t.TempDir(), now)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, _ := serialNumber()
	der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "bank.com"},
		DNSNames:     []string{"bank.com"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(time.Hour),
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}, ca.Cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	forged, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca.Cert)
	_, err = forged.Verify(x509.VerifyOptions{DNSName: "bank.com", Roots: roots, CurrentTime: now})
	var invalid x509.CertificateInvalidError
	if !errors.As(err, &invalid) || invalid.Reason != x509.CANotAuthorizedForThisName {
		t.Fatalf("a forged certificate for bank.com: %v", err)
	}
}

func TestPermitted(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost": true, "app.localhost": true, "LMS.E2E.TEST": true, "school.example": true, "x.invalid.": true,
		"127.0.0.1": true, "127.8.9.10": true, "::1": true,
		"example.com": false, "test.com": false, "localhost.com": false, "10.0.0.1": false, "::": false, "": false,
	} {
		if got := Permitted(host); got != want {
			t.Errorf("Permitted(%q) = %v", host, got)
		}
	}
}
