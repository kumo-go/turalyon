// Copyright (C) 2026 Kumo inc. and its affiliates. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package crypto

import (
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/emmansun/gmsm/sm2"
	"github.com/emmansun/gmsm/sm3"
	"github.com/emmansun/gmsm/sm4"
	"github.com/emmansun/gmsm/smx509"
	"github.com/golang-jwt/jwt/v5"
)

const (
	AlgSM2     = "SM2"
	sm2UserID  = "1234567812345678"
	sm2KeySize = 32
	sm2SigSize = sm2KeySize * 2
)

var (
	errInvalidPEM = errors.New("smcrypto: invalid PEM data")

	errInvalidSM2Key = errors.New("smcrypto: invalid SM2 key")

	errInvalidSignature = errors.New("smcrypto: invalid SM2 signature")
)

// SM2JSONWebKey represents an SM2 public key in JWK format.
//
// The x and y coordinates are 32-byte unsigned big-endian integers
// encoded using base64url without padding.
//
// X5C contains the certificate chain. Each element is a standard
// Base64-encoded DER certificate.
type SM2JSONWebKey struct {
	Kty string   `json:"kty"`
	Crv string   `json:"crv"`
	X   string   `json:"x"`
	Y   string   `json:"y"`
	Kid string   `json:"kid"`
	Alg string   `json:"alg"`
	Use string   `json:"use"`
	X5c []string `json:"x5c,omitempty"`
}

// signingMethodSM2 implements SM2 signing for JWT.
//
// JWT signature format:
//   - r: 32-byte big-endian integer
//   - s: 32-byte big-endian integer
//
// The resulting signature is 64 bytes, without ASN.1 DER encoding.
type signingMethodSM2Type struct{}

var SigningMethodSM2 = &signingMethodSM2Type{}

func init() {
	jwt.RegisterSigningMethod(AlgSM2, func() jwt.SigningMethod {
		return SigningMethodSM2
	})
}

func (m *signingMethodSM2Type) Alg() string {
	return AlgSM2
}

func (m *signingMethodSM2Type) Sign(
	signingString string,
	key interface{},
) ([]byte, error) {
	priv, ok := key.(*sm2.PrivateKey)
	if !ok || priv == nil {
		return nil, fmt.Errorf(
			"smcrypto: expected *sm2.PrivateKey, got %T",
			key,
		)
	}

	if !sm2.IsSM2PublicKey(&priv.PublicKey) {
		return nil, errInvalidSM2Key
	}

	// PrivateKey.Sign with DefaultSM2SignerOpts performs SM2 hash
	// preprocessing and returns an ASN.1 DER-encoded signature.
	derSignature, err := priv.Sign(
		rand.Reader,
		[]byte(signingString),
		sm2.DefaultSM2SignerOpts,
	)
	if err != nil {
		return nil, fmt.Errorf("smcrypto: SM2 sign: %w", err)
	}

	var parsedSignature struct {
		R *big.Int
		S *big.Int
	}

	rest, err := asn1.Unmarshal(derSignature, &parsedSignature)
	if err != nil {
		return nil, fmt.Errorf(
			"smcrypto: decode SM2 signature: %w",
			err,
		)
	}

	if len(rest) != 0 ||
		parsedSignature.R == nil ||
		parsedSignature.S == nil ||
		parsedSignature.R.Sign() <= 0 ||
		parsedSignature.S.Sign() <= 0 ||
		parsedSignature.R.BitLen() > sm2KeySize*8 ||
		parsedSignature.S.BitLen() > sm2KeySize*8 {
		return nil, errInvalidSignature
	}

	// JWT requires the raw 64-byte r||s representation,
	// rather than ASN.1 DER encoding.
	signature := make([]byte, sm2SigSize)

	parsedSignature.R.FillBytes(signature[:sm2KeySize])
	parsedSignature.S.FillBytes(signature[sm2KeySize:])

	return signature, nil
}

func (m *signingMethodSM2Type) Verify(
	signingString string,
	signature []byte,
	key interface{},
) error {
	pub, ok := key.(*ecdsa.PublicKey)
	if !ok || pub == nil {
		return fmt.Errorf(
			"smcrypto: expected *ecdsa.PublicKey, got %T",
			key,
		)
	}

	if !sm2.IsSM2PublicKey(pub) {
		return errInvalidSM2Key
	}

	if len(signature) != sm2SigSize {
		return fmt.Errorf(
			"%w: expected %d bytes, got %d",
			errInvalidSignature,
			sm2SigSize,
			len(signature),
		)
	}

	if pub.Curve == nil || pub.Curve.Params() == nil ||
		pub.Curve.Params().N == nil {
		return errInvalidSM2Key
	}

	r := new(big.Int).SetBytes(signature[:sm2KeySize])
	s := new(big.Int).SetBytes(signature[sm2KeySize:])

	// Both r and s must be in the interval [1, n-1].
	n := pub.Curve.Params().N
	if r.Sign() <= 0 || s.Sign() <= 0 ||
		r.Cmp(n) >= 0 || s.Cmp(n) >= 0 {
		return errInvalidSignature
	}

	// Convert the raw JWT signature back to ASN.1 DER.
	derSignature, err := asn1.Marshal(struct {
		R *big.Int
		S *big.Int
	}{
		R: r,
		S: s,
	})
	if err != nil {
		return fmt.Errorf(
			"smcrypto: encode SM2 signature: %w",
			err,
		)
	}

	// VerifyASN1WithSM2 calculates the SM2 hash using the given UID
	// before verifying the ASN.1 signature.
	if !sm2.VerifyASN1WithSM2(
		pub,
		[]byte(sm2UserID),
		[]byte(signingString),
		derSignature,
	) {
		return errInvalidSignature
	}

	return nil
}

// IsSm2Certificate reports whether pemStr contains an SM2 certificate.
func IsSm2Certificate(pemStr string) bool {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil || block.Type != "CERTIFICATE" {
		return false
	}

	cert, err := smx509.ParseCertificate(block.Bytes)
	if err != nil {
		return false
	}

	return sm2.IsSM2PublicKey(cert.PublicKey)
}

// GetCertExpireTime returns the certificate expiration time in RFC3339 format.
func GetCertExpireTime(pemStr string) (string, error) {
	cert, err := parseSM2Certificate(pemStr)
	if err != nil {
		return "", err
	}

	return cert.NotAfter.Local().Format(time.RFC3339), nil
}

func parseSM2Certificate(pemStr string) (*smx509.Certificate, error) {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errInvalidPEM
	}

	cert, err := smx509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf(
			"smcrypto: parse certificate: %w",
			err,
		)
	}

	if !sm2.IsSM2PublicKey(cert.PublicKey) {
		return nil, errInvalidSM2Key
	}

	return cert, nil
}

// ParsePrivateKey parses an SM2 private key.
//
// PKCS#8 is attempted first. SEC1 EC PRIVATE KEY is also supported.
func ParsePrivateKey(pemStr string) (*sm2.PrivateKey, error) {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		return nil, errInvalidPEM
	}

	switch block.Type {
	case "PRIVATE KEY":
		key, err := smx509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf(
				"smcrypto: parse PKCS#8 private key: %w",
				err,
			)
		}

		switch k := key.(type) {
		case *sm2.PrivateKey:
			if !sm2.IsSM2PublicKey(&k.PublicKey) {
				return nil, errInvalidSM2Key
			}

			return k, nil

		case *ecdsa.PrivateKey:
			priv := new(sm2.PrivateKey)

			converted, err := priv.FromECPrivateKey(k)
			if err != nil {
				return nil, fmt.Errorf(
					"smcrypto: convert EC private key: %w",
					err,
				)
			}

			if !sm2.IsSM2PublicKey(&converted.PublicKey) {
				return nil, errInvalidSM2Key
			}

			return converted, nil

		default:
			return nil, fmt.Errorf(
				"smcrypto: unsupported private key type %T",
				key,
			)
		}

	case "EC PRIVATE KEY":
		key, err := smx509.ParseSM2PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf(
				"smcrypto: parse SEC1 private key: %w",
				err,
			)
		}

		if !sm2.IsSM2PublicKey(&key.PublicKey) {
			return nil, errInvalidSM2Key
		}

		return key, nil

	default:
		return nil, fmt.Errorf(
			"smcrypto: unsupported PEM block type %q",
			block.Type,
		)
	}
}

// ParsePublicKey parses an SM2 public key from a certificate or PUBLIC KEY PEM.
func ParsePublicKey(pemStr string) (*ecdsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		return nil, errInvalidPEM
	}

	switch block.Type {
	case "CERTIFICATE":
		cert, err := smx509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf(
				"smcrypto: parse certificate: %w",
				err,
			)
		}

		pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
		if !ok || !sm2.IsSM2PublicKey(pub) {
			return nil, errInvalidSM2Key
		}

		return pub, nil

	case "PUBLIC KEY":
		key, err := smx509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf(
				"smcrypto: parse public key: %w",
				err,
			)
		}

		pub, ok := key.(*ecdsa.PublicKey)
		if !ok || !sm2.IsSM2PublicKey(pub) {
			return nil, errInvalidSM2Key
		}

		return pub, nil

	default:
		return nil, fmt.Errorf(
			"smcrypto: unsupported PEM block type %q",
			block.Type,
		)
	}
}

// GenerateCertificate creates a self-signed SM2 certificate.
func GenerateCertificate(
	expireInYears int,
	cn string,
	owner string,
) (string, string, error) {
	if expireInYears <= 0 {
		return "", "", errors.New(
			"smcrypto: certificate validity must be positive",
		)
	}

	priv, err := sm2.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", fmt.Errorf(
			"smcrypto: generate SM2 key: %w",
			err,
		)
	}

	now := time.Now()

	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return "", "", fmt.Errorf(
			"smcrypto: generate certificate serial: %w",
			err,
		)
	}

	// X.509 certificate serial numbers must be positive.
	if serial.Sign() == 0 {
		serial.SetInt64(1)
	}

	template := &smx509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   cn,
			Organization: []string{owner},
		},
		NotBefore: now.Add(-5 * time.Minute),
		NotAfter:  now.AddDate(expireInYears, 0, 0),

		KeyUsage: smx509.KeyUsageDigitalSignature |
			smx509.KeyUsageCertSign,

		BasicConstraintsValid: true,
		IsCA:                  true,
	}

	der, err := smx509.CreateCertificate(
		rand.Reader,
		template,
		template,
		&priv.PublicKey,
		priv,
	)
	if err != nil {
		return "", "", fmt.Errorf(
			"smcrypto: create certificate: %w",
			err,
		)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: der,
	})

	// Marshal the underlying ECDSA private key.
	// Its curve is the SM2 curve.
	keyDER, err := smx509.MarshalPKCS8PrivateKey(&priv.PrivateKey)
	if err != nil {
		return "", "", fmt.Errorf(
			"smcrypto: marshal PKCS#8 private key: %w",
			err,
		)
	}

	keyPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: keyDER,
	})

	return string(certPEM), string(keyPEM), nil
}

// GetJsonWebKey constructs an SM2 JWK from a certificate.
//
// The returned JWK uses:
//   - kty: EC
//   - crv: SM2
//   - x, y: 32-byte base64url-encoded coordinates
//   - kid: the supplied key ID
//   - alg: SM2
//   - use: sig
//   - x5c: the certificate DER encoded with standard Base64
func GetJsonWebKey(
	certificatePem string,
	keyId string,
) (*SM2JSONWebKey, error) {
	cert, err := parseSM2Certificate(certificatePem)
	if err != nil {
		return nil, err
	}

	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok || !sm2.IsSM2PublicKey(pub) {
		return nil, errInvalidSM2Key
	}

	if pub.X == nil || pub.Y == nil ||
		pub.X.Sign() < 0 || pub.Y.Sign() < 0 ||
		pub.X.BitLen() > sm2KeySize*8 ||
		pub.Y.BitLen() > sm2KeySize*8 {
		return nil, errInvalidSM2Key
	}

	x := make([]byte, sm2KeySize)
	y := make([]byte, sm2KeySize)

	pub.X.FillBytes(x)
	pub.Y.FillBytes(y)

	return &SM2JSONWebKey{
		Kty: "EC",
		Crv: "SM2",
		X:   base64.RawURLEncoding.EncodeToString(x),
		Y:   base64.RawURLEncoding.EncodeToString(y),
		Kid: keyId,
		Alg: AlgSM2,
		Use: "sig",
		X5c: []string{
			base64.StdEncoding.EncodeToString(cert.Raw),
		},
	}, nil
}

// NewSm4Gcm creates an SM4-GCM AEAD instance.
func NewSm4Gcm(key []byte) (cipher.AEAD, error) {
	if len(key) != sm4.BlockSize {
		return nil, fmt.Errorf(
			"smcrypto: invalid SM4 key length: expected %d bytes, got %d",
			sm4.BlockSize,
			len(key),
		)
	}

	block, err := sm4.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf(
			"smcrypto: create SM4 cipher: %w",
			err,
		)
	}

	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf(
			"smcrypto: create SM4-GCM: %w",
			err,
		)
	}

	return aead, nil
}

// Sm3Hex returns the hexadecimal SM3 digest of data.
func Sm3Hex(data []byte) string {
	hash := sm3.New()
	_, _ = hash.Write(data)

	return hex.EncodeToString(hash.Sum(nil))
}
