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

package controllers

import "github.com/kumo-go/turalyon/libsite/model"

// the APIs that a session still verifying the contact its sign-in requires can use, besides signinPendingApis
var contactPendingApis = map[string]bool{
	"/api/get-user":               true,
	"/api/update-user":            true,
	"/api/reset-email-or-phone":   true,
	"/api/check-user-merge":       true,
	"/api/merge-user":             true,
	"/api/send-verification-code": true,
}

// setSigninProvider remembers the third-party provider of this sign-in, the contact that the application requires for it
// is checked before any code or token is issued in this session
func (c *ApiController) setSigninProvider(user *model.User, providerName string) {
	if providerName == "" {
		c.DelSession(model.SessionSigninProvider)
		return
	}
	c.SetSession(model.SessionSigninProvider, user.GetId()+"|"+providerName)
}

func (c *ApiController) getRequiredContact(application *model.Application, user *model.User) string {
	return application.GetRequiredContact(c.getSigninProviderName(user), user)
}

func (c *ApiController) isContactPending() bool {
	pendingUserId, _ := c.GetSession(model.SessionContactPending).(string)
	if pendingUserId == "" {
		return false
	}
	sessionUserId, _ := c.GetSession("username").(string)
	return pendingUserId == sessionUserId
}

// checkRequiredContact is for the APIs other than the sign-in that issue a credential to an application
func (c *ApiController) checkRequiredContact(application *model.Application, user *model.User) bool {
	if c.getRequiredContact(application, user) != "" {
		c.ResponseError(c.T("auth:Unauthorized operation"))
		return false
	}
	return true
}

// getSigninProviderName returns the third-party provider the user signed in with in this session
func (c *ApiController) getSigninProviderName(user *model.User) string {
	return model.GetSessionSigninProvider(c.GetSession(model.SessionSigninProvider), user.GetId())
}
