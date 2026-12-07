// Package devcert makes the development certificates Greenroom serves HTTPS
// with (CMP-04), for tools that accept only an HTTPS issuer.
//
// Greenroom keeps one certificate authority per user, which a tool is told
// to trust once, and signs a short-lived certificate with it for each run.
// The authority is name-constrained: it can vouch only for loopback
// addresses and the names reserved for testing and local use (localhost,
// .test, .example and .invalid; RFC 2606 and RFC 6761). Even if its key
// leaked, no client that checks name constraints, as Go, browsers and
// OpenSSL do, would accept a certificate it signed for a real domain. A
// certificate for any other name is the user's own, given with --tls-cert.
package devcert

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// File names in the authority's directory.
const (
	CertFile = "greenroom-dev-ca.pem"
	KeyFile  = "greenroom-dev-ca-key.pem"
)

// Validity of the authority and of each certificate it signs.
const (
	caValidity   = 5 * 365 * 24 * time.Hour
	leafValidity = 7 * 24 * time.Hour
	// renewBefore replaces an authority this close to expiring.
	renewBefore = 30 * 24 * time.Hour
)

// PermittedDomains are the DNS names the authority may vouch for, with
// every name under them.
var PermittedDomains = []string{"localhost", "test", "example", "invalid"}

// permittedIPs are the addresses the authority may vouch for: loopback.
var permittedIPs = []*net.IPNet{
	{IP: net.IPv4(127, 0, 0, 0).To4(), Mask: net.CIDRMask(8, 32)},
	{IP: net.IPv6loopback, Mask: net.CIDRMask(128, 128)},
}

// CA is Greenroom's development certificate authority.
type CA struct {
	Cert *x509.Certificate
	key  crypto.Signer
	// CertPath is the file a tool must trust.
	CertPath string
	// Created is true when this call made the authority, so the user has
	// not trusted it yet.
	Created bool
}

// DefaultDir is where the authority lives unless --tls-ca-dir says
// otherwise: greenroom in the user's configuration directory.
func DefaultDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("no user configuration directory for the development CA: %w; set --tls-ca-dir", err)
	}
	return filepath.Join(base, "greenroom"), nil
}

// LoadOrCreate returns the authority in dir, making it if dir has none or
// if the one there expires within 30 days.
func LoadOrCreate(dir string, now time.Time) (*CA, error) {
	certPath, keyPath := filepath.Join(dir, CertFile), filepath.Join(dir, KeyFile)
	ca, err := load(certPath, keyPath)
	switch {
	case err == nil && now.Add(renewBefore).Before(ca.Cert.NotAfter):
		return ca, nil
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("the development CA in %s: %w. Delete %s and %s to make a new one", dir, err, CertFile, KeyFile)
	}
	return create(dir, certPath, keyPath, now)
}

func load(certPath, keyPath string) (*CA, error) {
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, err
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, err
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, err
	}
	if !cert.IsCA || !cert.PermittedDNSDomainsCritical {
		return nil, errors.New("it is not a name-constrained certificate authority")
	}
	signer, ok := pair.PrivateKey.(crypto.Signer)
	if !ok {
		return nil, errors.New("its key cannot sign")
	}
	return &CA{Cert: cert, key: signer, CertPath: certPath}, nil
}

func create(dir, certPath, keyPath string, now time.Time) (*CA, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := serialNumber()
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			Organization: []string{"Greenroom development CA"},
			CommonName:   "Greenroom development CA " + now.UTC().Format("2006-01-02"),
		},
		NotBefore:                   now.Add(-time.Hour),
		NotAfter:                    now.Add(caValidity),
		IsCA:                        true,
		BasicConstraintsValid:       true,
		MaxPathLenZero:              true,
		KeyUsage:                    x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         PermittedDomains,
		PermittedIPRanges:           permittedIPs,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// The key first, readable by the user only, so that a certificate on
	// disk always has its key.
	if err := writeFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		return nil, err
	}
	if err := writeFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return nil, err
	}
	return &CA{Cert: cert, key: key, CertPath: certPath, Created: true}, nil
}

// writeFile replaces path atomically, so that a crash never leaves half a
// key behind.
func writeFile(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op once renamed
	if err := tmp.Chmod(perm); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Permitted reports whether the authority may vouch for host, a DNS name
// or an IP address.
func Permitted(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return slices.ContainsFunc(permittedIPs, func(n *net.IPNet) bool { return n.Contains(ip) })
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return slices.ContainsFunc(PermittedDomains, func(d string) bool { return host == d || strings.HasSuffix(host, "."+d) })
}

// Leaf signs a server certificate for hosts, valid for a week from now.
// Every host must be one the authority may vouch for.
func (ca *CA) Leaf(hosts []string, now time.Time) (tls.Certificate, error) {
	tmpl := &x509.Certificate{
		Subject:     pkix.Name{Organization: []string{"Greenroom development certificate"}},
		NotBefore:   now.Add(-time.Hour),
		NotAfter:    now.Add(leafValidity),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, h := range hosts {
		if !Permitted(h) {
			return tls.Certificate{}, fmt.Errorf("the development CA cannot vouch for %s: only for loopback addresses and names under %s. Use your own certificate with --tls-cert and --tls-key",
				h, strings.Join(PermittedDomains, ", "))
		}
		if ip := net.ParseIP(h); ip != nil {
			if !slices.ContainsFunc(tmpl.IPAddresses, ip.Equal) {
				tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
			}
		} else if !slices.Contains(tmpl.DNSNames, h) {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}
	if len(tmpl.DNSNames) > 0 {
		tmpl.Subject.CommonName = tmpl.DNSNames[0]
	}
	var err error
	if tmpl.SerialNumber, err = serialNumber(); err != nil {
		return tls.Certificate{}, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.Cert, &key.PublicKey, ca.key)
	if err != nil {
		return tls.Certificate{}, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der, ca.Cert.Raw}, PrivateKey: key, Leaf: leaf}, nil
}

func serialNumber() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
}
