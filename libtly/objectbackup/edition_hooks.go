// Copyright 2026 The Casdoor Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package object

import (
	"fmt"

	"github.com/go-jose/go-jose/v4"
	"github.com/golang-jwt/jwt/v5"
	dsig "github.com/russellhaering/goxmldsig"
)

func getJwtSigningKey(method jwt.SigningMethod, cert *Cert) (interface{}, error) {
	return ParseJwtSigningKey(method, cert)
}

func getJwtVerifyKey(token *jwt.Token, certificate string) (interface{}, error) {
	return ParseJwtVerifyKey(token, certificate)
}

func signJwtToken(token *jwt.Token, key interface{}) (string, error) {
	return token.SignedString(key)
}

func newCertXmlSigningContext(cert *Cert, certificate string) (*dsig.SigningContext, error) {
	return dsig.NewDefaultSigningContext(&X509Key{PrivateKey: cert.PrivateKey, X509Certificate: certificate}), nil
}

func getPreviousJsonWebKey(cert *Cert) *jose.JSONWebKey {
	return nil
}

func GetCachedSecurityPolicy(owner string) *SecurityPolicy {
	return nil
}

func GetEnterprisePolicy(organization *Organization) *EnterprisePolicy {
	return nil
}

func checkPasswordSecurityPolicy(organization *Organization, password string, username string, lang string) string {
	return ""
}

func checkSmsSecurityPolicy(organization *Organization, phone string, lang string) error {
	return nil
}

func checkSmsVolume(organization *Organization) {
}

func addChainedRecord(record *Record) (int64, error) {
	return addRecord(record)
}

func consumePushChallenge(id string, provider string, receiver string) error {
	return fmt.Errorf("push confirmation is not enabled")
}

func CheckProviderEdition(provider *Provider) error {
	return nil
}

func mergePaidIntegrations(index *MarketplaceIndex) {
}

func GetUserByWechatUnionId(owner string, unionId string) (*User, error) {
	return nil, nil
}

func clearSecurityPolicyCache(owner string) {
}

func ApplyCertCryptoPolicy(cert *Cert, isNew bool, lang string) error {
	return nil
}

func CheckApplicationCryptoPolicy(application *Application, lang string) error {
	return nil
}
