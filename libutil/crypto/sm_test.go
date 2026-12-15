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
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/emmansun/gmsm/sm2"
	"github.com/emmansun/gmsm/smx509"
	"github.com/golang-jwt/jwt/v5"
)

func generateTestCertificate(t *testing.T) (string, string) {
	t.Helper()

	certPEM, keyPEM, err := GenerateCertificate(
		1,
		"test.kumo.local",
		"Kumo Test",
	)
	if err != nil {
		t.Fatalf("GenerateCertificate() error = %v", err)
	}

	return certPEM, keyPEM
}

func TestSigningMethodSM2(t *testing.T) {
	certPEM, keyPEM := generateTestCertificate(t)

	priv, err := ParsePrivateKey(keyPEM)
	if err != nil {
		t.Fatalf("ParsePrivateKey() error = %v", err)
	}

	pub, err := ParsePublicKey(certPEM)
	if err != nil {
		t.Fatalf("ParsePublicKey() error = %v", err)
	}

	method := SigningMethodSM2
	signingString := "header.payload"

	signature, err := method.Sign(signingString, priv)
	if err != nil {
		t.Fatalf("Sign() error = %v", err)
	}

	if len(signature) != sm2SigSize {
		t.Fatalf(
			"signature length = %d, want %d",
			len(signature),
			sm2SigSize,
		)
	}

	// JWT signature must be raw r||s, not ASN.1 DER.
	r := new(big.Int).SetBytes(signature[:sm2KeySize])
	s := new(big.Int).SetBytes(signature[sm2KeySize:])

	n := pub.Curve.Params().N
	if r.Sign() <= 0 || r.Cmp(n) >= 0 {
		t.Fatalf("signature r is outside [1, n-1]: %s", r)
	}
	if s.Sign() <= 0 || s.Cmp(n) >= 0 {
		t.Fatalf("signature s is outside [1, n-1]: %s", s)
	}

	if err := method.Verify(signingString, signature, pub); err != nil {
		t.Fatalf("Verify() error = %v", err)
	}

	// A modified signing string must not verify.
	if err := method.Verify(
		signingString+"-modified",
		signature,
		pub,
	); err == nil {
		t.Fatal("Verify() succeeded with modified signing string")
	}

	// A modified signature must not verify.
	modifiedSignature := append([]byte(nil), signature...)
	modifiedSignature[0] ^= 0x01

	if err := method.Verify(
		signingString,
		modifiedSignature,
		pub,
	); err == nil {
		t.Fatal("Verify() succeeded with modified signature")
	}
}

func TestSigningMethodSM2RejectsInvalidKeysAndSignatures(t *testing.T) {
	method := SigningMethodSM2

	if _, err := method.Sign("test", nil); err == nil {
		t.Fatal("Sign() expected an error for nil key")
	}

	if err := method.Verify("test", nil, nil); err == nil {
		t.Fatal("Verify() expected an error for nil key")
	}

	certPEM, _ := generateTestCertificate(t)

	pub, err := ParsePublicKey(certPEM)
	if err != nil {
		t.Fatalf("ParsePublicKey() error = %v", err)
	}

	if err := method.Verify("test", []byte{1, 2, 3}, pub); err == nil {
		t.Fatal("Verify() expected an error for invalid signature length")
	}

	// r = 0 is invalid.
	zeroRSignature := make([]byte, sm2SigSize)
	zeroRSignature[sm2KeySize+sm2KeySize-1] = 1

	if err := method.Verify("test", zeroRSignature, pub); err == nil {
		t.Fatal("Verify() accepted signature with r = 0")
	}

	// s = 0 is invalid.
	zeroSSignature := make([]byte, sm2SigSize)
	zeroSSignature[sm2KeySize-1] = 1

	if err := method.Verify("test", zeroSSignature, pub); err == nil {
		t.Fatal("Verify() accepted signature with s = 0")
	}

	// r = n is invalid.
	n := pub.Curve.Params().N
	outOfRangeR := make([]byte, sm2SigSize)
	n.FillBytes(outOfRangeR[:sm2KeySize])
	outOfRangeR[sm2KeySize+sm2KeySize-1] = 1

	if err := method.Verify("test", outOfRangeR, pub); err == nil {
		t.Fatal("Verify() accepted signature with r = n")
	}

	// s = n is invalid.
	outOfRangeS := make([]byte, sm2SigSize)
	outOfRangeS[sm2KeySize-1] = 1
	n.FillBytes(outOfRangeS[sm2KeySize:])

	if err := method.Verify("test", outOfRangeS, pub); err == nil {
		t.Fatal("Verify() accepted signature with s = n")
	}
}

func TestJWTSigningMethodRegistrationAndRoundTrip(t *testing.T) {
	certPEM, keyPEM := generateTestCertificate(t)

	priv, err := ParsePrivateKey(keyPEM)
	if err != nil {
		t.Fatalf("ParsePrivateKey() error = %v", err)
	}

	pub, err := ParsePublicKey(certPEM)
	if err != nil {
		t.Fatalf("ParsePublicKey() error = %v", err)
	}

	method := jwt.GetSigningMethod(AlgSM2)
	if method == nil {
		t.Fatalf("JWT signing method %q was not registered", AlgSM2)
	}

	if method.Alg() != AlgSM2 {
		t.Fatalf(
			"registered algorithm = %q, want %q",
			method.Alg(),
			AlgSM2,
		)
	}

	claims := jwt.MapClaims{
		"sub": "test-user",
		"iat": time.Now().Unix(),
	}

	token := jwt.NewWithClaims(SigningMethodSM2, claims)

	tokenString, err := token.SignedString(priv)
	if err != nil {
		t.Fatalf("SignedString() error = %v", err)
	}

	parsedToken, err := jwt.Parse(
		tokenString,
		func(token *jwt.Token) (interface{}, error) {
			if token.Method.Alg() != AlgSM2 {
				t.Fatalf(
					"parsed algorithm = %q, want %q",
					token.Method.Alg(),
					AlgSM2,
				)
			}

			return pub, nil
		},
	)
	if err != nil {
		t.Fatalf("jwt.Parse() error = %v", err)
	}

	if !parsedToken.Valid {
		t.Fatal("parsed JWT is invalid")
	}

	parsedClaims, ok := parsedToken.Claims.(jwt.MapClaims)
	if !ok {
		t.Fatalf(
			"claims type = %T, want jwt.MapClaims",
			parsedToken.Claims,
		)
	}

	if parsedClaims["sub"] != "test-user" {
		t.Fatalf(
			"subject = %v, want test-user",
			parsedClaims["sub"],
		)
	}
}

func TestIsSm2Certificate(t *testing.T) {
	certPEM, _ := generateTestCertificate(t)

	if !IsSm2Certificate(certPEM) {
		t.Fatal("IsSm2Certificate() returned false for SM2 certificate")
	}

	if IsSm2Certificate("invalid PEM") {
		t.Fatal("IsSm2Certificate() returned true for invalid PEM")
	}

	malformedPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: []byte("not a certificate"),
	})

	if IsSm2Certificate(string(malformedPEM)) {
		t.Fatal("IsSm2Certificate() returned true for malformed certificate")
	}
}

func TestGetCertExpireTime(t *testing.T) {
	certPEM, _ := generateTestCertificate(t)

	expireTime, err := GetCertExpireTime(certPEM)
	if err != nil {
		t.Fatalf("GetCertExpireTime() error = %v", err)
	}

	if _, err := time.Parse(time.RFC3339, expireTime); err != nil {
		t.Fatalf(
			"expiration time %q is not RFC3339: %v",
			expireTime,
			err,
		)
	}

	if _, err := GetCertExpireTime("invalid PEM"); err == nil {
		t.Fatal("GetCertExpireTime() expected an error for invalid PEM")
	}
}

func TestParsePrivateKey(t *testing.T) {
	_, keyPEM := generateTestCertificate(t)

	priv, err := ParsePrivateKey(keyPEM)
	if err != nil {
		t.Fatalf("ParsePrivateKey() error = %v", err)
	}

	if priv == nil {
		t.Fatal("ParsePrivateKey() returned nil key")
	}

	if !sm2.IsSM2PublicKey(&priv.PublicKey) {
		t.Fatal("parsed private key does not contain an SM2 public key")
	}

	if _, err := ParsePrivateKey("invalid PEM"); err == nil {
		t.Fatal("ParsePrivateKey() expected an error for invalid PEM")
	}

	unsupportedPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: []byte("invalid"),
	})

	if _, err := ParsePrivateKey(string(unsupportedPEM)); err == nil {
		t.Fatal("ParsePrivateKey() expected an error for unsupported PEM block")
	}
}

func TestParsePublicKeyFromCertificate(t *testing.T) {
	certPEM, _ := generateTestCertificate(t)

	pub, err := ParsePublicKey(certPEM)
	if err != nil {
		t.Fatalf("ParsePublicKey() error = %v", err)
	}

	if pub == nil {
		t.Fatal("ParsePublicKey() returned nil key")
	}

	if !sm2.IsSM2PublicKey(pub) {
		t.Fatal("parsed public key is not an SM2 key")
	}
}

func TestParsePublicKeyFromPKIXPEM(t *testing.T) {
	priv, err := sm2.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}

	der, err := smx509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("MarshalPKIXPublicKey() error = %v", err)
	}

	publicPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "PUBLIC KEY",
		Bytes: der,
	})

	pub, err := ParsePublicKey(string(publicPEM))
	if err != nil {
		t.Fatalf("ParsePublicKey() error = %v", err)
	}

	if !sm2.IsSM2PublicKey(pub) {
		t.Fatal("parsed public key is not an SM2 key")
	}
}

func TestGenerateCertificate(t *testing.T) {
	certPEM, keyPEM := generateTestCertificate(t)

	if !strings.Contains(certPEM, "BEGIN CERTIFICATE") {
		t.Fatal("certificate PEM header is missing")
	}

	if !strings.Contains(keyPEM, "BEGIN PRIVATE KEY") {
		t.Fatal("private key PEM header is missing")
	}

	if !IsSm2Certificate(certPEM) {
		t.Fatal("generated certificate is not recognized as SM2")
	}

	priv, err := ParsePrivateKey(keyPEM)
	if err != nil {
		t.Fatalf("generated private key cannot be parsed: %v", err)
	}

	pub, err := ParsePublicKey(certPEM)
	if err != nil {
		t.Fatalf("generated certificate public key cannot be parsed: %v", err)
	}

	if !priv.PublicKey.Equal(pub) {
		t.Fatal("generated certificate public key does not match private key")
	}
}

func TestGenerateCertificateRejectsInvalidValidity(t *testing.T) {
	tests := []int{0, -1, -10}

	for _, years := range tests {
		t.Run(
			strings.ReplaceAll(
				strings.TrimSpace(
					time.Duration(years).String(),
				),
				"-",
				"minus-",
			),
			func(t *testing.T) {
				_, _, err := GenerateCertificate(
					years,
					"test",
					"Kumo",
				)
				if err == nil {
					t.Fatalf(
						"GenerateCertificate(%d) expected an error",
						years,
					)
				}
			},
		)
	}
}

func TestGetJsonWebKey(t *testing.T) {
	certPEM, _ := generateTestCertificate(t)

	jwk, err := GetJsonWebKey(certPEM, "test-key")
	if err != nil {
		t.Fatalf("GetJsonWebKey() error = %v", err)
	}

	if jwk == nil {
		t.Fatal("GetJsonWebKey() returned nil JWK")
	}

	if jwk.Kty != "EC" {
		t.Errorf("kty = %q, want EC", jwk.Kty)
	}

	if jwk.Crv != "SM2" {
		t.Errorf("crv = %q, want SM2", jwk.Crv)
	}

	if jwk.Kid != "test-key" {
		t.Errorf("kid = %q, want test-key", jwk.Kid)
	}

	if jwk.Alg != AlgSM2 {
		t.Errorf("alg = %q, want %q", jwk.Alg, AlgSM2)
	}

	if jwk.Use != "sig" {
		t.Errorf("use = %q, want sig", jwk.Use)
	}

	// x and y must decode to exactly 32 bytes.
	x, err := base64.RawURLEncoding.DecodeString(jwk.X)
	if err != nil {
		t.Fatalf("decode JWK x: %v", err)
	}

	y, err := base64.RawURLEncoding.DecodeString(jwk.Y)
	if err != nil {
		t.Fatalf("decode JWK y: %v", err)
	}

	if len(x) != sm2KeySize {
		t.Errorf("decoded x length = %d, want %d", len(x), sm2KeySize)
	}

	if len(y) != sm2KeySize {
		t.Errorf("decoded y length = %d, want %d", len(y), sm2KeySize)
	}

	// x5c must contain the certificate DER encoded with standard Base64.
	if len(jwk.X5c) != 1 {
		t.Fatalf("x5c length = %d, want 1", len(jwk.X5c))
	}

	x5cDER, err := base64.StdEncoding.DecodeString(jwk.X5c[0])
	if err != nil {
		t.Fatalf("decode x5c certificate: %v", err)
	}

	certBlock, _ := pem.Decode([]byte(certPEM))
	if certBlock == nil {
		t.Fatal("failed to decode generated certificate PEM")
	}

	if !strings.EqualFold(hex.EncodeToString(x5cDER), hex.EncodeToString(certBlock.Bytes)) {
		t.Fatal("x5c certificate DER does not match input certificate")
	}

	// JWK fields must be serialized at the top level.
	encoded, err := json.Marshal(jwk)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}

	var object map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &object); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}

	expectedFields := []string{
		"kty",
		"crv",
		"x",
		"y",
		"kid",
		"alg",
		"use",
		"x5c",
	}

	for _, field := range expectedFields {
		if _, ok := object[field]; !ok {
			t.Errorf("serialized JWK is missing top-level field %q", field)
		}
	}

	if _, ok := object["key"]; ok {
		t.Fatal("serialized JWK unexpectedly contains nested key field")
	}

	if _, err := GetJsonWebKey("invalid PEM", "test-key"); err == nil {
		t.Fatal("GetJsonWebKey() expected an error for invalid certificate")
	}
}

func TestNewSm4Gcm(t *testing.T) {
	key := []byte("0123456789abcdef")

	aead, err := NewSm4Gcm(key)
	if err != nil {
		t.Fatalf("NewSm4Gcm() error = %v", err)
	}

	if aead == nil {
		t.Fatal("NewSm4Gcm() returned nil AEAD")
	}

	var _ cipher.AEAD = aead

	plaintext := []byte("Kumo SM4-GCM test")
	nonce := make([]byte, aead.NonceSize())

	if _, err := rand.Read(nonce); err != nil {
		t.Fatalf("rand.Read() error = %v", err)
	}

	ciphertext := aead.Seal(nil, nonce, plaintext, nil)

	decrypted, err := aead.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		t.Fatalf("AEAD.Open() error = %v", err)
	}

	if string(decrypted) != string(plaintext) {
		t.Fatalf(
			"decrypted text = %q, want %q",
			decrypted,
			plaintext,
		)
	}

	// Authentication must fail if the ciphertext is modified.
	ciphertext[len(ciphertext)-1] ^= 0x01

	if _, err := aead.Open(nil, nonce, ciphertext, nil); err == nil {
		t.Fatal("AEAD.Open() succeeded with modified ciphertext")
	}
}

func TestNewSm4GcmRejectsInvalidKey(t *testing.T) {
	invalidKeys := [][]byte{
		nil,
		[]byte("short"),
		make([]byte, 15),
		make([]byte, 17),
	}

	for _, key := range invalidKeys {
		if _, err := NewSm4Gcm(key); err == nil {
			t.Fatalf(
				"NewSm4Gcm() accepted invalid key length %d",
				len(key),
			)
		}
	}
}

func TestSm3Hex(t *testing.T) {
	// SM3 known-answer test vector for the message "abc".
	const expected = "66c7f0f462eeedd9d1f2d46bdc10e4e2" +
		"4167c4875cf2f7a2297da02b8f4ba8e0"

	got := Sm3Hex([]byte("abc"))
	if got != expected {
		t.Fatalf(
			"Sm3Hex(\"abc\") = %s, want %s",
			got,
			expected,
		)
	}

	// Empty input should also produce a valid 32-byte digest.
	emptyDigest := Sm3Hex(nil)
	if len(emptyDigest) != 64 {
		t.Fatalf(
			"empty digest length = %d, want 64",
			len(emptyDigest),
		)
	}

	if _, err := hex.DecodeString(emptyDigest); err != nil {
		t.Fatalf("empty digest is not valid hexadecimal: %v", err)
	}
}
