// Package sfexport mirrors a Dust table into Snowflake through its SQL API, signing in with key-pair
// authentication: no driver, no password.
package sfexport

import (
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Conn is where Dust connects: an account, the user it signs in as, the database tables go to, and
// optionally the warehouse and role statements run with (else the user's defaults).
type Conn struct {
	Account, User, Database, Warehouse, Role string
}

const urlShape = "snowflake://USER@ACCOUNT/DATABASE?warehouse=WAREHOUSE&role=ROLE"

var accountName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ParseURL reads snowflake://USER@ACCOUNT/DATABASE?warehouse=WH&role=ROLE. ACCOUNT is the account
// identifier (orgname-account, or a locator with its region) or the account's URL.
func ParseURL(raw string) (Conn, error) {
	raw = strings.TrimSpace(raw)
	rest, ok := strings.CutPrefix(raw, "snowflake://")
	if !ok {
		return Conn{}, fmt.Errorf("a Snowflake connection looks like %s", urlShape)
	}
	// The account may be pasted as its URL: https://xy12345.us-east-1.snowflakecomputing.com.
	rest = strings.Replace(rest, "@https://", "@", 1)
	rest = strings.Replace(rest, "@http://", "@", 1)
	u, err := url.Parse("snowflake://" + rest)
	if err != nil {
		return Conn{}, fmt.Errorf("a Snowflake connection looks like %s", urlShape)
	}
	if _, has := u.User.Password(); has {
		return Conn{}, errors.New("put no password in the Snowflake connection: Dust signs in with the private key")
	}
	c := Conn{User: u.User.Username(), Warehouse: u.Query().Get("warehouse"), Role: u.Query().Get("role")}
	if u.User == nil || c.User == "" {
		return Conn{}, fmt.Errorf("name the user Dust signs in as: %s", urlShape)
	}
	c.Account = strings.ToLower(u.Hostname())
	c.Account = strings.TrimSuffix(c.Account, ".snowflakecomputing.com")
	if c.Account == "" || !accountName.MatchString(c.Account) {
		return Conn{}, fmt.Errorf("the Snowflake account identifier looks wrong (like orgname-accountname): %s", urlShape)
	}
	path := strings.Trim(u.Path, "/")
	if path == "" || strings.Contains(path, "/") {
		return Conn{}, fmt.Errorf("name the database tables go to, and nothing after it: %s", urlShape)
	}
	c.Database = path
	return c, nil
}

// String is the connection as Settings shows it: USER@account/DATABASE.
func (c Conn) String() string { return c.User + "@" + c.Account + "/" + c.Database }

// jwtAccount is the account as key-pair JWTs name it: upper case, without region or cloud.
func (c Conn) jwtAccount() string {
	a := c.Account
	if !strings.Contains(a, ".global") {
		if i := strings.Index(a, "."); i > 0 {
			a = a[:i]
		}
	}
	return strings.ToUpper(a)
}

// host is the account's SQL API address. Underscores in account names become hyphens in URLs.
func (c Conn) host() string {
	return "https://" + strings.ReplaceAll(c.Account, "_", "-") + ".snowflakecomputing.com"
}

// ParseKey reads an unencrypted RSA private key in PEM (PKCS#8, as Snowflake's guide makes, or PKCS#1).
func ParseKey(text string) (*rsa.PrivateKey, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("Paste the private key whose public half is set on the Snowflake user")
	}
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		block = flatPEM(text)
	}
	if block == nil {
		return nil, errors.New("the Snowflake key isn't a PEM private key: it starts with -----BEGIN PRIVATE KEY-----")
	}
	switch block.Type {
	case "ENCRYPTED PRIVATE KEY":
		return nil, errors.New("the Snowflake key is encrypted: make one without a passphrase (openssl genrsa 2048 | openssl pkcs8 -topk8 -inform PEM -out rsa_key.p8 -nocrypt)")
	case "PUBLIC KEY", "RSA PUBLIC KEY":
		return nil, errors.New("that's the public key: Dust needs the private key, and Snowflake the public one")
	case "RSA PRIVATE KEY":
		k, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("the Snowflake key can't be read: %w", err)
		}
		return k, nil
	case "PRIVATE KEY":
		k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("the Snowflake key can't be read: %w", err)
		}
		rk, ok := k.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("the Snowflake key must be an RSA key")
		}
		return rk, nil
	}
	return nil, errors.New("the Snowflake key isn't a PEM private key: it starts with -----BEGIN PRIVATE KEY-----")
}

var pemParts = regexp.MustCompile(`^-----BEGIN ([A-Z ]+)-----(.*?)-----END ([A-Z ]+)-----$`)

// flatPEM reads a PEM block whose line breaks were lost or changed (pasted into a one-line field).
func flatPEM(text string) *pem.Block {
	m := pemParts.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil || m[1] != m[3] {
		return nil
	}
	der, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(m[2]), ""))
	if err != nil {
		return nil
	}
	return &pem.Block{Type: m[1], Bytes: der}
}

// Fingerprint is the public key's fingerprint as Snowflake shows it (DESC USER, RSA_PUBLIC_KEY_FP).
func Fingerprint(k *rsa.PrivateKey) string {
	der, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
	sum := sha256.Sum256(der)
	return "SHA256:" + base64.StdEncoding.EncodeToString(sum[:])
}

// PublicKey is the public key's base64 DER, as ALTER USER ... SET RSA_PUBLIC_KEY takes it.
func PublicKey(k *rsa.PrivateKey) string {
	der, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
	return base64.StdEncoding.EncodeToString(der)
}
