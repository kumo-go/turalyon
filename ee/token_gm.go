// Copyright 2026 Casdoor Inc. All Rights Reserved.
//
// This file is part of the commercial and enterprise editions of Casdoor and is licensed under the Casdoor Enterprise
// License, not the Apache License 2.0. You may not use this file except in compliance with that license, see
// ee/LICENSE.

package ee

import (
	"github.com/casdoor/casdoor/libtly/crypto"
	"github.com/casdoor/casdoor/libtly/edition"
	"github.com/casdoor/casdoor/libtly/object"
	"github.com/golang-jwt/jwt/v5"
)

// getJwtSigningKey returns the HSM signer of a cert whose key is in the HSM, which signJwtToken signs with, the SM2
// private key for an SM2 token, or the standard private key
func getJwtSigningKey(method jwt.SigningMethod, cert *object.Cert) (interface{}, error) {
	if method == crypto.SigningMethodSM2 {
		if err := edition.Require(edition.Enterprise, edition.FeatureGuomi); err != nil {
			return nil, err
		}
		return crypto.ParsePrivateKey(cert.PrivateKey)
	}
	return object.ParseJwtSigningKey(method, cert)
}

func getJwtVerifyKey(token *jwt.Token, certificate string) (interface{}, error) {
	if token.Method == crypto.SigningMethodSM2 {
		return crypto.ParsePublicKey(certificate)
	}
	return object.ParseJwtVerifyKey(token, certificate)
}

// signJwtToken signs the token with the key, the standard way when nothing extends it
func signJwtToken(token *jwt.Token, key interface{}) (string, error) {
	if object.SignJwtTokenHook != nil {
		return object.SignJwtTokenHook(token, key)
	}
	return token.SignedString(key)
}
