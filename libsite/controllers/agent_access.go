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

import (
	"fmt"
	"strings"

	"github.com/kumo-go/turalyon/libsite/model"
	"github.com/kumo-go/turalyon/libutil/stringutil"
)

// requireBrowserUser returns the user signed in with the browser. An application or agent holding the user's token or a
// key may not use the user's grants, approvals and connected accounts for itself, and neither may an impersonating admin.
func (c *ApiController) requireBrowserUser() (*model.User, bool) {
	scheme, _, _ := strings.Cut(c.Ctx.Request.Header.Get("Authorization"), " ")
	isDelegated := strings.EqualFold(scheme, "Bearer") || strings.EqualFold(scheme, "DPoP") || c.Ctx.Request.Header.Get("X-Turalyon-Access-Key") != "" ||
		c.Ctx.Input.Query("accessToken") != "" || c.Ctx.Input.Query("access_token") != "" ||
		c.Ctx.Input.Query("accessKey") != "" || c.Ctx.Input.Query("clientId") != ""
	if impersonating, ok := c.Ctx.Input.GetData("impersonating").(bool); ok && impersonating {
		isDelegated = true
	}
	if isDelegated {
		c.ResponseError(c.T("general:Only the user can do this in the browser, not with a token or a key"))
		return nil, false
	}

	user := c.GetCurrentUser()
	if user == nil || model.IsAppUser(user.GetId()) {
		c.ResponseError(c.T("general:Please login first"), "Please login first")
		return nil, false
	}
	return user, true
}

// GetMyVaultCredentials
// @Title GetMyVaultCredentials
// @Tag Agent API
// @Description list the third-party accounts that the current user connected for agents, without their tokens
// @Success 200 {array} model.VaultCredential The Response object
// @router /get-my-vault-credentials [get]
func (c *ApiController) GetMyVaultCredentials() {
	user, ok := c.requireBrowserUser()
	if !ok {
		return
	}

	credentials, err := model.GetVaultCredentials(user.Owner, user.Name)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}
	c.ResponseOk(credentials)
}

// SetMyVaultCredentialApplication
// @Title SetMyVaultCredentialApplication
// @Tag Agent API
// @Description let an application (agent) use a connected account of the current user, or stop it
// @Param   provider     query    string  true        "The name of the provider"
// @Param   application     query    string  true        "The name of the application"
// @Param   allowed     query    bool  true        "true to allow, false to stop"
// @Success 200 {object} controllers.Response The Response object
// @router /set-my-vault-credential-application [post]
func (c *ApiController) SetMyVaultCredentialApplication() {
	user, ok := c.requireBrowserUser()
	if !ok {
		return
	}

	applicationName := c.Ctx.Input.Query("application")
	provider := c.Ctx.Input.Query("provider")
	isAllowed := c.Ctx.Input.Query("allowed") == "true"
	if isAllowed {
		application, err := model.GetApplication(stringutil.GetId("admin", applicationName))
		if err != nil {
			c.ResponseError(err.Error())
			return
		}
		if application == nil || (application.Organization != user.Owner && !application.IsShared) {
			c.ResponseError(fmt.Sprintf(c.T("auth:The application: %s does not exist"), c.Ctx.Input.Query("application")))
			return
		}
		if !stringutil.InSlice(application.VaultProviders, provider) {
			c.ResponseError(c.T("general:The application may not use the accounts of this provider"))
			return
		}
	}

	c.Data["json"] = WrapActionResponse(model.SetVaultCredentialApplication(user.Owner, user.Name, provider, applicationName, isAllowed))
	c.ServeJSON()
}

// DeleteMyVaultCredential
// @Title DeleteMyVaultCredential
// @Tag Agent API
// @Description forget the tokens of a connected account of the current user, no application can use it any more
// @Param   provider     query    string  true        "The name of the provider"
// @Success 200 {object} controllers.Response The Response object
// @router /delete-my-vault-credential [post]
func (c *ApiController) DeleteMyVaultCredential() {
	user, ok := c.requireBrowserUser()
	if !ok {
		return
	}

	c.Data["json"] = WrapActionResponse(model.DeleteVaultCredential(user.Owner, user.Name, c.Ctx.Input.Query("provider")))
	c.ServeJSON()
}

// GetVaultConnectInfo
// @Title GetVaultConnectInfo
// @Tag Agent API
// @Description get the application and the provider of a connect request, for the page where the user connects an account for an agent
// @Param   application     query    string  true        "The name of the application"
// @Param   provider     query    string  true        "The name of the provider"
// @Success 200 {object} controllers.Response The Response object
// @router /get-vault-connect-info [get]
func (c *ApiController) GetVaultConnectInfo() {
	user, ok := c.requireBrowserUser()
	if !ok {
		return
	}

	application, err := model.GetApplication(stringutil.GetId("admin", c.Ctx.Input.Query("application")))
	if err != nil {
		c.ResponseError(err.Error())
		return
	}
	if application == nil || (application.Organization != user.Owner && !application.IsShared) {
		c.ResponseError(fmt.Sprintf(c.T("auth:The application: %s does not exist"), c.Ctx.Input.Query("application")))
		return
	}

	providerName := c.Ctx.Input.Query("provider")
	if !stringutil.InSlice(application.VaultProviders, providerName) {
		c.ResponseError(c.T("general:The application may not use the accounts of this provider"))
		return
	}

	providers, err := model.GetProviders(user.Owner)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}
	var provider *model.Provider
	for _, item := range providers {
		if item.Name == providerName {
			provider = model.GetMaskedProvider(item, true)
		}
	}
	if provider == nil || !provider.EnableVault {
		c.ResponseError(c.T("general:The provider does not keep tokens for agents"))
		return
	}

	agent, err := model.GetAgentByApplication(application.Name)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}

	c.ResponseOk(map[string]interface{}{
		"application": map[string]interface{}{
			"name":                 application.Name,
			"organization":         application.Organization,
			"displayName":          application.DisplayName,
			"logo":                 application.Logo,
			"isShared":             application.IsShared,
			"forcedRedirectOrigin": application.ForcedRedirectOrigin,
		},
		"agent":    agent,
		"provider": provider,
	})
}

// GetMyCibaRequests
// @Title GetMyCibaRequests
// @Tag Agent API
// @Description list the sign-in and action approval requests that applications and agents sent to the current user
// @Success 200 {array} model.CibaRequest The Response object
// @router /get-my-ciba-requests [get]
func (c *ApiController) GetMyCibaRequests() {
	user, ok := c.requireBrowserUser()
	if !ok {
		return
	}

	requests, err := model.GetUserCibaRequests(user.GetId(), 50)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}
	c.ResponseOk(requests)
}

// GetMyAgentConnections
// @Title GetMyAgentConnections
// @Tag Agent API
// @Description list the agents and AI clients that the current user lets act for them
// @Success 200 {array} model.AgentConnection The Response object
// @router /get-my-agent-connections [get]
func (c *ApiController) GetMyAgentConnections() {
	user, ok := c.requireBrowserUser()
	if !ok {
		return
	}

	connections, err := model.GetAgentConnections(user.Owner, user.Name, false)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}
	c.ResponseOk(connections)
}

// RevokeMyAgentConnection
// @Title RevokeMyAgentConnection
// @Tag Agent API
// @Description stop an agent or AI client from acting for the current user: its tokens stop working and the consent is withdrawn
// @Param   application     query    string  true        "The name of the application"
// @Success 200 {object} controllers.Response The Response object
// @router /revoke-my-agent-connection [post]
func (c *ApiController) RevokeMyAgentConnection() {
	user, ok := c.requireBrowserUser()
	if !ok {
		return
	}

	count, err := model.RevokeAgentConnection(user.Owner, user.Name, c.Ctx.Input.Query("application"))
	if err != nil {
		c.ResponseError(err.Error())
		return
	}
	c.ResponseOk(count)
}

// GetAgentConnections
// @Title GetAgentConnections
// @Tag Agent API
// @Description list the agents and AI clients that the users of an organization let act for them
// @Param   owner     query    string  true        "The organization"
// @Param   user     query    string  false        "Only this user"
// @Param   all     query    bool  false        "Every application the users granted, not only the ones acting for them"
// @Success 200 {array} model.AgentConnection The Response object
// @router /get-agent-connections [get]
func (c *ApiController) GetAgentConnections() {
	owner := c.Ctx.Input.Query("owner")
	if owner == "" || owner == "admin" {
		c.ResponseError(c.T("general:Missing parameter") + ": owner")
		return
	}

	connections, err := model.GetAgentConnections(owner, c.Ctx.Input.Query("user"), c.Ctx.Input.Query("all") == "true")
	if err != nil {
		c.ResponseError(err.Error())
		return
	}
	c.ResponseOk(connections)
}

// RevokeAgentConnection
// @Title RevokeAgentConnection
// @Tag Agent API
// @Description stop an application from acting for a user, or for all the users of the organization
// @Param   id     query    string  true        "The organization and the user, e.g. built-in/alice, or built-in/ for all users"
// @Param   application     query    string  true        "The name of the application"
// @Success 200 {object} controllers.Response The Response object
// @router /revoke-agent-connection [post]
func (c *ApiController) RevokeAgentConnection() {
	owner, user := stringutil.GetOwnerAndNameFromIdNoCheck(c.Ctx.Input.Query("id"))
	if owner == "" || owner == "admin" {
		c.ResponseError(c.T("general:Missing parameter") + ": id")
		return
	}

	count, err := model.RevokeAgentConnection(owner, user, c.Ctx.Input.Query("application"))
	if err != nil {
		c.ResponseError(err.Error())
		return
	}
	c.ResponseOk(count)
}
