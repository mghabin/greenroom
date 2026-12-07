package main

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/pflag"

	"github.com/mghabin/greenroom/internal/devcert"
)

// tlsFlags choose whether and how Greenroom serves HTTPS (CMP-04).
type tlsFlags struct {
	on     bool
	cert   string
	key    string
	caDir  string
	stderr io.Writer
}

func (t *tlsFlags) register(fs *pflag.FlagSet) {
	fs.BoolVar(&t.on, "tls", false, "serve HTTPS with a certificate from Greenroom's development CA, which your tool must trust")
	fs.StringVar(&t.cert, "tls-cert", "", "serve HTTPS with this certificate (PEM), such as one from mkcert, instead")
	fs.StringVar(&t.key, "tls-key", "", "the private key (PEM) of --tls-cert")
	fs.StringVar(&t.caDir, "tls-ca-dir", "", "where Greenroom keeps its development CA (default: greenroom in your user configuration directory)")
}

// enabled reports whether Greenroom serves HTTPS.
func (t *tlsFlags) enabled() bool { return t.on || t.cert != "" || t.key != "" }

// setup returns the server's TLS configuration for the names in hosts, and
// the certificate authorities Greenroom's own headless browser trusts: the
// system's, plus whatever vouches for Greenroom's certificate. It returns
// nil for both when Greenroom serves plain HTTP.
func (t *tlsFlags) setup(cmd string, hosts []string, now time.Time) (*tls.Config, *x509.CertPool, error) {
	if !t.enabled() {
		return nil, nil, nil
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		roots = x509.NewCertPool()
	}
	var cert tls.Certificate
	if t.cert != "" || t.key != "" {
		if t.cert == "" || t.key == "" {
			return nil, nil, usage(fmt.Sprintf("%s: --tls-cert and --tls-key go together: give both, or neither and --tls for a development certificate.", cmd))
		}
		if cert, err = tls.LoadX509KeyPair(t.cert, t.key); err != nil {
			return nil, nil, usage(fmt.Sprintf("%s: --tls-cert %s and --tls-key %s: %v", cmd, t.cert, t.key, err))
		}
		// A self-signed or privately issued certificate: the headless
		// browser trusts it as given, as the user's tool must.
		for _, der := range cert.Certificate {
			if c, err := x509.ParseCertificate(der); err == nil {
				roots.AddCert(c)
			}
		}
	} else {
		dir := t.caDir
		if dir == "" {
			if dir, err = devcert.DefaultDir(); err != nil {
				return nil, nil, environment(fmt.Sprintf("%s: %v", cmd, err))
			}
		}
		ca, err := devcert.LoadOrCreate(dir, now)
		if err != nil {
			return nil, nil, environment(fmt.Sprintf("%s: %v", cmd, err))
		}
		if cert, err = ca.Leaf(hosts, now); err != nil {
			return nil, nil, usage(fmt.Sprintf("%s: %v", cmd, err))
		}
		roots.AddCert(ca.Cert)
		if ca.Created {
			fmt.Fprintf(t.stderr, "Made Greenroom's development CA. Have your tool trust it once: %s\n"+
				"It can vouch only for localhost, loopback addresses and names under .test, .example and .invalid.\n", ca.CertPath)
		} else {
			fmt.Fprintf(t.stderr, "Serving HTTPS with Greenroom's development CA: %s\n", ca.CertPath)
		}
	}
	return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}, roots, nil
}

// certHosts are the names Greenroom's certificate must cover: the loopback
// names, the issuer's host, and every allowed host.
func certHosts(issuer string, allowed []string) []string {
	hosts := []string{"localhost", "127.0.0.1", "::1"}
	if u, err := url.Parse(issuer); err == nil && u.Hostname() != "" {
		hosts = append(hosts, u.Hostname())
	}
	for _, h := range allowed {
		if host, _, err := net.SplitHostPort(h); err == nil {
			h = host
		}
		hosts = append(hosts, strings.Trim(h, "[]"))
	}
	return hosts
}
