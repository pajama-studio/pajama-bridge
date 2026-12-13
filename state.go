package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxFile   = 64 << 20
	maxText   = 64 << 10
	chunkSize = 256 << 10
	version   = "1"
)

type code string

func (e code) Error() string { return string(e) }
func failure(err error) code {
	var c code
	if errors.As(err, &c) {
		return c
	}
	return "storage_error"
}

var (
	namePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	idPattern   = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,80}$`)
	shaPattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	reserved    = regexp.MustCompile(`(?i)^(CON|PRN|AUX|NUL|CLOCK\$|CONIN\$|CONOUT\$|COM[0-9¹²³]|LPT[0-9¹²³])$`)
)

func validFile(name string) bool {
	if name == "" || !utf8.ValidString(name) || len(name) > 220 || strings.TrimSpace(name) != name ||
		strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") || strings.ContainsAny(name, "/\\<>:\"|?*") {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	stem, _, _ := strings.Cut(name, ".")
	return !reserved.MatchString(strings.TrimSpace(stem))
}
func validAddr(addr string) bool {
	a, err := netip.ParseAddrPort(addr)
	return err == nil && a.Addr().Is4() && (a.Addr().IsPrivate() || a.Addr().IsLoopback()) && a.Port() > 0 && a.String() == addr
}
func secret() string       { b := make([]byte, 32); rand.Read(b); return hex.EncodeToString(b) }
func hash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

type identity struct {
	Address string
	Pin     string
	Name    string
	Token   string
	Cert    []byte `json:",omitempty"`
	Key     []byte `json:",omitempty"`
}

func statePath() (string, error) {
	path := os.Getenv("PAJAMA_BRIDGE_HOME")
	if path == "" {
		base, err := configBase()
		if err != nil {
			return "", err
		}
		path = filepath.Join(base, "PajamaBridge")
	}
	if !filepath.IsAbs(path) {
		return "", code("home_must_be_absolute")
	}
	return filepath.Join(path, "v1"), nil
}
func loadIdentity(dir string) (identity, error) {
	var v identity
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		return v, code("not_configured")
	}
	if !privateDir(dir) {
		return v, code("insecure_home")
	}
	data, err := os.ReadFile(filepath.Join(dir, "identity.json"))
	if err != nil || json.Unmarshal(data, &v) != nil || !validAddr(v.Address) || !shaPattern.MatchString(v.Pin) || !shaPattern.MatchString(v.Token) || !namePattern.MatchString(v.Name) {
		return v, code("invalid_config")
	}
	return v, nil
}

// Never reuse, change permissions on, or delete an existing state directory.
func setup(dir string, build func() (identity, error)) (identity, error) {
	var zero identity
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return zero, err
	}
	if err := makePrivate(dir); err != nil {
		if os.IsExist(err) {
			return zero, code("already_configured")
		}
		return zero, err
	}
	done := false
	defer func() {
		if !done {
			os.RemoveAll(dir)
		}
	}()
	if !privateDir(dir) {
		return zero, code("insecure_home")
	}
	v, err := build()
	if err != nil {
		return zero, err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return zero, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "identity.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return zero, err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return zero, err
	}
	done = true
	return v, nil
}
func initHost(dir, addr, name string) (identity, error) {
	if !validAddr(addr) || !namePattern.MatchString(name) {
		return identity{}, code("invalid_address_or_name")
	}
	return setup(dir, func() (identity, error) {
		v := identity{Name: name, Token: secret(), Address: addr}
		pub, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return v, err
		}
		ip, _, _ := net.SplitHostPort(addr)
		now := time.Now()
		template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(10, 0, 0),
			IPAddresses: []net.IP{net.ParseIP(ip)}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		v.Cert, err = x509.CreateCertificate(rand.Reader, template, template, pub, key)
		if err != nil {
			return v, err
		}
		v.Key = key
		v.Pin = hash(v.Cert)
		return v, createStore(dir, v)
	})
}
func (v identity) clientTLS() *tls.Config {
	ip, _, _ := net.SplitHostPort(v.Address)
	// The invitation pins the exact DER, including the address and public key.
	// No system root or DNS lookup participates in this trust decision.
	return &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, VerifyConnection: func(s tls.ConnectionState) error {
		if len(s.PeerCertificates) != 1 || hash(s.PeerCertificates[0].Raw) != v.Pin {
			return code("untrusted_server")
		}
		cert := s.PeerCertificates[0]
		now := time.Now()
		if now.Before(cert.NotBefore) || now.After(cert.NotAfter) || cert.VerifyHostname(ip) != nil {
			return code("untrusted_server")
		}
		return nil
	}}
}
func sequence(n uint64) string { return strconv.FormatUint(n, 10) }
