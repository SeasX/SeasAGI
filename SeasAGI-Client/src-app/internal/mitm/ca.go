package mitm

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// CertificateAuthority manages the MITM CA certificate and leaf certificates dynamically issued per domain.
type CertificateAuthority struct {
	caCert   *x509.Certificate
	caKey    *rsa.PrivateKey
	certPath string // ~/.seasagi/mitm/ca.pem
	keyPath  string // ~/.seasagi/mitm/ca-key.pem
	cache    map[string]*cachedCert
	cacheMu  sync.RWMutex

	policyMu sync.RWMutex
	policy   func(string) bool
}

type cachedCert struct {
	cert *tls.Certificate
	exp  time.Time
}

const (
	caMaxAge     = 10 * 365 * 24 * time.Hour // CA certificate validity of 10 years
	leafMaxAge   = 23 * time.Hour            // leaf certificate cache TTL of 23 hours
	caKeyBits    = 2048
	caCommonName = "SeasAGI MITM CA"
	caOrgName    = "SeasAGI"
	// maxLeafCache limits the number of leaf certificate cache entries, avoiding memory blowup from arbitrary SNI values.
	maxLeafCache = 512
)

// SetDomainPolicy installs the signable-domain predicate (usually MITM interception rules Rules.Match).
// Passing nil restores the default policy: only built-in vendor API domains and supported targets are allowed.
func (ca *CertificateAuthority) SetDomainPolicy(fn func(string) bool) {
	ca.policyMu.Lock()
	ca.policy = fn
	ca.policyMu.Unlock()
}

// isSignableDomain only allows issuing leaf certificates for public domains matching the MITM rules (CL-S11).
// It rejects IPs, localhost, .local/.internal, preventing the trusted root from being used to MITM arbitrary sites.
func (ca *CertificateAuthority) isSignableDomain(domain string) bool {
	d := strings.ToLower(strings.TrimSpace(domain))
	if d == "" || net.ParseIP(d) != nil {
		return false
	}
	if d == "localhost" || strings.HasSuffix(d, ".local") || strings.HasSuffix(d, ".internal") {
		return false
	}
	ca.policyMu.RLock()
	policy := ca.policy
	ca.policyMu.RUnlock()
	if policy != nil {
		return policy(d)
	}
	if ResolveTarget(d) != nil {
		return true
	}
	for _, base := range defaultRuleDomains {
		if base == d {
			return true
		}
	}
	return false
}

// NewCA creates a CertificateAuthority instance. certDir is usually ~/.seasagi/mitm/.
func NewCA(certDir string) (*CertificateAuthority, error) {
	if certDir == "" {
		return nil, fmt.Errorf("certDir is empty")
	}
	if err := os.MkdirAll(certDir, 0o700); err != nil {
		return nil, fmt.Errorf("mkdir certDir: %w", err)
	}
	// An existing directory may have been created by an earlier version with looser permissions; tighten it on startup (CL-S22).
	_ = os.Chmod(certDir, 0o700)
	return &CertificateAuthority{
		certPath: filepath.Join(certDir, "ca.pem"),
		keyPath:  filepath.Join(certDir, "ca-key.pem"),
		cache:    make(map[string]*cachedCert),
	}, nil
}

// EnsureCA generates the CA on first use or loads an existing one from disk. Idempotent.
func (ca *CertificateAuthority) EnsureCA() error {
	if ca.caCert != nil && ca.caKey != nil {
		return nil // already loaded
	}

	// Try to load from disk
	if _, err := os.Stat(ca.certPath); err == nil {
		return ca.loadFromDisk()
	}

	// Generate a new CA
	return ca.generateAndSave()
}

// loadFromDisk loads the CA certificate and private key from disk.
func (ca *CertificateAuthority) loadFromDisk() error {
	certPEM, err := os.ReadFile(ca.certPath)
	if err != nil {
		return fmt.Errorf("read ca cert: %w", err)
	}
	keyPEM, err := os.ReadFile(ca.keyPath)
	if err != nil {
		return fmt.Errorf("read ca key: %w", err)
	}

	certBlock, _ := pem.Decode(certPEM)
	if certBlock == nil {
		return fmt.Errorf("failed to decode CA cert PEM")
	}
	caCert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return fmt.Errorf("parse CA cert: %w", err)
	}

	keyBlock, _ := pem.Decode(keyPEM)
	if keyBlock == nil {
		return fmt.Errorf("failed to decode CA key PEM")
	}
	caKey, err := x509.ParsePKCS1PrivateKey(keyBlock.Bytes)
	if err != nil {
		return fmt.Errorf("parse CA key: %w", err)
	}

	ca.caCert = caCert
	ca.caKey = caKey
	// The CA private key is the root of machine-wide TLS trust; tighten permissions again after loading (CL-S22).
	_ = os.Chmod(ca.keyPath, 0o600)
	_ = os.Chmod(ca.certPath, 0o644)
	return nil
}

// generateAndSave generates a new CA certificate and private key and saves them to disk.
func (ca *CertificateAuthority) generateAndSave() error {
	key, err := rsa.GenerateKey(rand.Reader, caKeyBits)
	if err != nil {
		return fmt.Errorf("generate CA key: %w", err)
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return fmt.Errorf("generate serial: %w", err)
	}

	template := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   caCommonName,
			Organization: []string{caOrgName},
		},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(caMaxAge),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
	}

	certDER, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return fmt.Errorf("create CA cert: %w", err)
	}

	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return fmt.Errorf("parse CA cert: %w", err)
	}

	// Save to disk
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	if err := os.WriteFile(ca.certPath, certPEM, 0o644); err != nil {
		return fmt.Errorf("write CA cert: %w", err)
	}

	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	if err := os.WriteFile(ca.keyPath, keyPEM, 0o600); err != nil {
		return fmt.Errorf("write CA key: %w", err)
	}

	ca.caCert = cert
	ca.caKey = key
	return nil
}

// GetCertificate implements the tls.Config.GetCertificate callback, dynamically issuing a leaf certificate based on SNI.
func (ca *CertificateAuthority) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	if hello == nil || hello.ServerName == "" {
		return nil, fmt.Errorf("no SNI in ClientHello")
	}
	if !ca.isSignableDomain(hello.ServerName) {
		return nil, fmt.Errorf("refusing to sign certificate for unmanaged host: %s", hello.ServerName)
	}
	return ca.SignLeafCert(hello.ServerName)
}

// SignLeafCert issues a leaf certificate for the specified domain, with caching.
func (ca *CertificateAuthority) SignLeafCert(domain string) (*tls.Certificate, error) {
	if ca.caCert == nil || ca.caKey == nil {
		return nil, fmt.Errorf("CA not initialized, call EnsureCA first")
	}
	domain = strings.TrimSpace(strings.ToLower(domain))
	if !ca.isSignableDomain(domain) {
		return nil, fmt.Errorf("refusing to sign certificate for unmanaged host: %s", domain)
	}

	// Check the cache
	ca.cacheMu.RLock()
	if cached, ok := ca.cache[domain]; ok && time.Now().Before(cached.exp) {
		ca.cacheMu.RUnlock()
		return cached.cert, nil
	}
	ca.cacheMu.RUnlock()

	// Issue a new certificate
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("generate leaf key: %w", err)
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("generate serial: %w", err)
	}

	template := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   domain,
			Organization: []string{caOrgName},
		},
		NotBefore:   time.Now().Add(-time.Hour),
		NotAfter:    time.Now().Add(leafMaxAge),
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		DNSNames:    []string{domain},
	}

	certDER, err := x509.CreateCertificate(rand.Reader, template, ca.caCert, &key.PublicKey, ca.caKey)
	if err != nil {
		return nil, fmt.Errorf("create leaf cert: %w", err)
	}

	leaf := &tls.Certificate{
		Certificate: [][]byte{certDER, ca.caCert.Raw},
		PrivateKey:  key,
		Leaf:        mustParseCert(certDER),
	}

	// Write to cache (bounded: first clean expired entries, then evict an arbitrary entry if still over the limit)
	ca.cacheMu.Lock()
	if len(ca.cache) >= maxLeafCache {
		now := time.Now()
		for name, entry := range ca.cache {
			if now.After(entry.exp) {
				delete(ca.cache, name)
			}
		}
		if len(ca.cache) >= maxLeafCache {
			for name := range ca.cache {
				delete(ca.cache, name)
				break
			}
		}
	}
	ca.cache[domain] = &cachedCert{cert: leaf, exp: time.Now().Add(leafMaxAge)}
	ca.cacheMu.Unlock()

	return leaf, nil
}

// PEMBytes exports the CA certificate in PEM format (for TrustInstaller).
func (ca *CertificateAuthority) PEMBytes() ([]byte, error) {
	if ca.caCert == nil {
		return nil, fmt.Errorf("CA not initialized")
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.caCert.Raw}), nil
}

// CACert returns the CA certificate object (used to build a TLS trust pool).
func (ca *CertificateAuthority) CACert() *x509.Certificate {
	return ca.caCert
}

// CertPool returns a certificate pool containing the MITM CA, used by clients to verify leaf certificates issued by the MITM.
func (ca *CertificateAuthority) CertPool() *x509.CertPool {
	if ca.caCert == nil {
		return nil
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca.caCert)
	return pool
}

// Cleanup clears the certificate cache.
func (ca *CertificateAuthority) Cleanup() {
	ca.cacheMu.Lock()
	ca.cache = make(map[string]*cachedCert)
	ca.cacheMu.Unlock()
}

func mustParseCert(certDER []byte) *x509.Certificate {
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return nil
	}
	return cert
}
