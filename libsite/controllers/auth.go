// Copyright 2021 The Casdoor Authors. All Rights Reserved.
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
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kumo-go/turalyon/libsite/conf"
	"github.com/kumo-go/turalyon/libsite/edition"
	"github.com/kumo-go/turalyon/libsite/form"
	"github.com/kumo-go/turalyon/libsite/i18n"
	"github.com/kumo-go/turalyon/libsite/model"
	"github.com/kumo-go/turalyon/libsite/proxy"
	"github.com/kumo-go/turalyon/libsite/util"
	"github.com/kumo-go/turalyon/libutil/idp"
	"github.com/kumo-go/turalyon/libutil/netutil"
	"github.com/kumo-go/turalyon/libutil/stringutil"
	"golang.org/x/oauth2"
)

func codeToResponse(code *model.Code) *Response {
	if code.Code == "" {
		return &Response{Status: "error", Msg: code.Message, Data: code.Code}
	}

	return &Response{Status: "ok", Msg: "", Data: code.Code}
}

// codeToResponseWithTokens returns the code together with the tokens a hybrid flow asks for, never the refresh token
func codeToResponseWithTokens(code *model.Code, responseType model.ResponseType) *Response {
	resp := codeToResponse(code)
	if resp.Status == "ok" && !responseType.IsCodeOnly() && code.Token != nil {
		if responseType.Token {
			resp.Data2 = code.Token.AccessToken
		}
		if responseType.IdToken {
			resp.Data3 = code.Token.IdToken
		}
	}
	return resp
}

func tokenToResponse(token *model.Token) *Response {
	if token.AccessToken == "" {
		return &Response{Status: "error", Msg: "fail to get accessToken", Data: token.AccessToken}
	}
	return &Response{Status: "ok", Msg: "", Data: token.AccessToken, Data2: token.RefreshToken, Data3: token.IdToken}
}

func (c *ApiController) checkUserOfApplication(user *model.User, application *model.Application) bool {
	isUserOfApplication, err := model.IsUserOfApplication(user, application)
	if err != nil {
		c.ResponseError(err.Error())
		return false
	}
	if !isUserOfApplication {
		c.ResponseError(c.T("auth:Unauthorized operation"))
		return false
	}
	return true
}

func (c *ApiController) checkUserOfApplicationId(user *model.User, applicationId string) bool {
	application, err := model.GetApplication(applicationId)
	if err != nil {
		c.ResponseError(err.Error())
		return false
	}
	if application == nil {
		c.ResponseError(fmt.Sprintf(c.T("auth:The application: %s does not exist"), applicationId))
		return false
	}
	return c.checkUserOfApplication(user, application)
}

func (c *ApiController) checkCredentialApplication(user *model.User, application *model.Application, form *form.AuthForm) bool {
	if form.Type == ResponseTypeLogin {
		return true
	}

	if !c.checkUserOfApplication(user, application) {
		return false
	}

	if rt, ok := model.ParseResponseType(form.Type); !ok || !rt.Code {
		return true
	}

	codeApplication, err := model.GetApplicationByClientId(c.Ctx.Input.Query("clientId"))
	if err != nil {
		c.ResponseError(err.Error())
		return false
	}
	if codeApplication == nil || codeApplication.Name != application.Name {
		c.ResponseError(c.T("auth:Unauthorized operation"))
		return false
	}
	return true
}

func (c *ApiController) checkApplicationSignin(application *model.Application, user *model.User) bool {
	err := model.CheckApplicationSignin(application, user, util.GetClientIpFromRequest(c.Ctx.Request), c.GetAcceptLanguage())
	if err != nil {
		c.ResponseError(err.Error())
		return false
	}
	return true
}

// getSessionAuthTime returns when the user of the session last entered credentials, 0 if unknown
func (c *ApiController) getSessionAuthTime() int64 {
	if authTime, ok := c.GetSession("authTime").(int64); ok {
		return authTime
	}
	return 0
}

// getAuthTime returns when the user entered credentials: now for a sign-in with credentials, the
// time kept in the session for a quick sign-in with the session
func (c *ApiController) getAuthTime() int64 {
	if c.Ctx.Input.Param("sessionSignin") != "true" {
		now := time.Now().Unix()
		// a sign-in through an identity provider that reused its own session is not fresher than that session
		upstreamAuthTime, err := strconv.ParseInt(c.Ctx.Input.Param("upstreamAuthTime"), 10, 64)
		if err == nil && upstreamAuthTime > 0 && upstreamAuthTime < now {
			return upstreamAuthTime
		}
		return now
	}
	return c.getSessionAuthTime()
}

// getUpstreamAuthTime reads auth_time from the ID token that the identity provider's token endpoint
// returned, 0 if there is none. The token came straight from that endpoint over TLS, which OIDC
// accepts in place of checking its signature, and it can only make the auth_time older
func getUpstreamAuthTime(token *oauth2.Token) int64 {
	if token == nil {
		return 0
	}
	idToken, ok := token.Extra("id_token").(string)
	if !ok {
		return 0
	}
	parts := strings.Split(idToken, ".")
	if len(parts) != 3 {
		return 0
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return 0
	}
	var claims struct {
		AuthTime json.Number `json:"auth_time"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return 0
	}
	authTime, err := claims.AuthTime.Float64()
	if err != nil {
		return 0
	}
	return int64(authTime)
}

// getMfaAuthProps returns the MFA the user verifies a sign-in with.
func (c *ApiController) getMfaAuthProps(user *model.User, mfaType string) *model.MfaProps {
	return user.GetMfaProps(mfaType, false)
}

// HandleLoggedIn ...
func (c *ApiController) HandleLoggedIn(application *model.Application, user *model.User, form *form.AuthForm) (resp *Response) {

	if !c.checkApplicationSignin(application, user) || !c.checkCredentialApplication(user, application, form) {
		return
	}

	userId := user.GetId()
	c.renewSessionIdForUser(userId)
	c.setMfaUserSession("")
	clientIp := util.GetClientIpFromRequest(c.Ctx.Request)
	authTime := c.getAuthTime()
	responseType, isResponseType := model.ParseResponseType(form.Type)
	var err error

	// check whether paid-user have active subscription, admins are never locked out by it
	if user.Type == "paid-user" && !user.IsGlobalAdmin() && !user.IsAdmin {
		subscriptions, err := model.GetSubscriptionsByUser(user.Owner, user.Name)
		if err != nil {
			c.ResponseError(err.Error())
			return
		}
		existActiveSubscription := false
		for _, subscription := range subscriptions {
			if subscription.State == model.SubStateActive {
				existActiveSubscription = true
				break
			}
		}
		if !existActiveSubscription {
			// check pending subscription
			for _, sub := range subscriptions {
				if sub.State == model.SubStatePending {
					c.ResponseOk("BuyPlanResult", sub)
					return
				}
			}
			// paid-user does not have active or pending subscription, find the default pricing of application
			pricing, err := model.GetApplicationDefaultPricing(application.Organization, application.Name, user)
			if err != nil {
				c.ResponseError(err.Error())
				return
			}
			if pricing == nil {
				c.ResponseError(fmt.Sprintf(c.T("auth:paid-user %s does not have active or pending subscription and the application: %s does not have default pricing"), user.Name, application.Name))
				return
			} else {
				c.SetSession("paidUsername", user.GetId())
				// let the paid-user select plan
				c.ResponseOk("SelectPlan", pricing)
				return
			}

		}
	}

	// Revoke the tokens of the displaced login before the response is built, otherwise the
	// token that this login creates below would be revoked too
	if application.EnableExclusiveSignin && application.MaxSessions <= 1 && edition.Has(edition.Commercial) {
		_, err = model.ExpireTokenByUserAndApplication(user.Owner, user.Name, application.Name)
		if err != nil {
			c.ResponseError(err.Error(), nil)
			return
		}
	}

	requiredContact := c.getRequiredContact(application, user)
	if requiredContact == "" {
		c.DelSession(model.SessionContactPending)
	}

	if user.NeedUpdatePassword {
		// no credential may be issued here, otherwise the requirement could be bypassed
		// by reading the credential from the response of this API directly
		c.SetSessionUsername(userId)
		resp = &Response{Status: "ok", Msg: "", Data: model.RequiredUpdatePassword, Data3: true}
	} else if requiredContact != "" {
		// the provider of this sign-in requires a verified contact first, the session can only be used to verify it
		c.SetSessionUsername(userId)
		c.SetSession(model.SessionContactPending, userId)
		resp = &Response{Status: "ok", Msg: "", Data: model.RequiredContact, Data2: requiredContact, Data3: true}
	} else if form.Type == ResponseTypeLogin {
		c.SetSessionUsername(userId)
		util.LogInfo(c.Ctx, "API: [%s] signed in", userId)
		resp = &Response{Status: "ok", Msg: "", Data: userId}
	} else if isResponseType && responseType.Code { // authorization code and hybrid flows
		clientId := c.Ctx.Input.Query("clientId")
		redirectUri := c.Ctx.Input.Query("redirectUri")
		scope := c.Ctx.Input.Query("scope")
		state := c.Ctx.Input.Query("state")
		nonce := c.Ctx.Input.Query("nonce")
		challengeMethod := c.Ctx.Input.Query("code_challenge_method")
		codeChallenge := c.Ctx.Input.Query("code_challenge")
		resource := c.Ctx.Input.Query("resource")

		if challengeMethod != "S256" && challengeMethod != "null" && challengeMethod != "" {
			c.ResponseError(c.T("auth:Challenge method should be S256"))
			return
		}

		consentRequired, err := model.CheckConsentRequired(user, application, scope)
		if err != nil {
			c.ResponseError(err.Error())
			return
		}

		needSigninSession := application.EnableSigninSession || application.HasPromptPage() || consentRequired
		if needSigninSession {
			// Prompt and consent pages need the user to be signed in.
			c.SetSessionUsername(userId)
		}

		if consentRequired {
			resp = &Response{Status: "ok", Data: map[string]bool{"required": true}}
		} else {
			code, err := model.GetOAuthCode(userId, clientId, form.Provider, form.SigninMethod, form.Type, redirectUri, scope, state, nonce, codeChallenge, resource, c.Ctx.Input.CruSession.SessionID(context.Background()), authTime, c.Ctx.Request.Host, c.GetAcceptLanguage())
			if err != nil {
				c.ResponseError(err.Error(), nil)
				return
			}

			resp = codeToResponseWithTokens(code, responseType)
			if resp.Status == "ok" && resp.Data3 == nil && application.HasPromptPage() {
				// makes the lightweight callback page hand over to the React one, which shows the prompt page
				resp.Data3 = true
			}
		}
	} else if isResponseType { // implicit flow
		redirectUri := c.Ctx.Input.Query("redirectUri")
		scope := c.Ctx.Input.Query("scope")
		nonce := c.Ctx.Input.Query("nonce")
		if (responseType.Token && !model.IsGrantTypeValid(ResponseTypeToken, application.GrantTypes)) ||
			(responseType.IdToken && !model.IsGrantTypeValid(ResponseTypeIdToken, application.GrantTypes)) {
			resp = &Response{Status: "error", Msg: fmt.Sprintf("error: grant_type: %s is not supported in this application", form.Type), Data: ""}
		} else if redirectUri != "" && !application.IsRedirectUriValid(redirectUri) {
			resp = &Response{Status: "error", Msg: fmt.Sprintf(c.T("token:Redirect URI: %s doesn't exist in the allowed Redirect URI list"), redirectUri), Data: ""}
		} else if nonce == "" && responseType.IsNonceRequired(scope) {
			resp = &Response{Status: "error", Msg: c.T("token:The nonce parameter is required for this response type"), Data: ""}
		} else {
			expandedScope, valid := model.IsScopeValidAndExpand(scope, application)
			if !valid {
				resp = &Response{Status: "error", Msg: "error: invalid_scope", Data: ""}
			} else {
				token, err := model.GetTokenByUserWithAuth(application, user, expandedScope, nonce, c.Ctx.Input.CruSession.SessionID(context.Background()), c.Ctx.Request.Host, authTime, responseType.Token && responseType.IdToken, "")
				if err != nil {
					c.ResponseError(err.Error(), nil)
					return
				}
				resp = tokenToResponse(token)

				if application.EnableSigninSession || application.HasPromptPage() {
					c.SetSessionUsername(userId)
				}
			}
		}
	} else if form.Type == ResponseTypeDevice {
		authCache, ok := model.DeviceAuthMap.LoadAndDelete(form.UserCode)
		if !ok {
			c.ResponseError(c.T("auth:UserCode Expired"))
			return
		}

		authCacheCast := authCache.(model.DeviceAuthCache)
		if authCacheCast.Status == model.DeviceAuthStatusDenied {
			if authCacheCast.UserName != "" {
				model.DeviceAuthMap.Delete(authCacheCast.UserName)
			}
			c.ResponseError(c.T("auth:DeviceCode Invalid"))
			return
		}

		if authCacheCast.IsExpired() {
			if authCacheCast.UserName != "" {
				model.DeviceAuthMap.Delete(authCacheCast.UserName)
			}
			c.ResponseError(c.T("auth:UserCode Expired"))
			return
		}

		deviceAuthCacheDeviceCode, ok := model.DeviceAuthMap.Load(authCacheCast.UserName)
		if !ok {
			c.ResponseError(c.T("auth:DeviceCode Invalid"))
			return
		}

		deviceAuthCacheDeviceCodeCast := deviceAuthCacheDeviceCode.(model.DeviceAuthCache)
		if !c.checkUserOfApplicationId(user, deviceAuthCacheDeviceCodeCast.ApplicationId) {
			return
		}
		deviceAuthCacheDeviceCodeCast.UserName = user.GetId()
		deviceAuthCacheDeviceCodeCast.UserSignIn = true
		deviceAuthCacheDeviceCodeCast.Status = model.DeviceAuthStatusApproved

		model.DeviceAuthMap.Store(authCacheCast.UserName, deviceAuthCacheDeviceCodeCast)

		resp = &Response{Status: "ok", Msg: "", Data: userId}
	} else if form.Type == ResponseTypeSaml { // saml flow
		res, redirectUrl, method, err := model.GetSamlResponse(application, user, form.SamlRequest, c.Ctx.Request.Host, c.Ctx.Input.CruSession.SessionID(context.Background()))
		if err != nil {
			c.ResponseError(err.Error(), nil)
			return
		}
		resp = &Response{Status: "ok", Msg: "", Data: res, Data2: map[string]interface{}{"redirectUrl": redirectUrl, "method": method}}

		if application.EnableSigninSession || application.HasPromptPage() {
			// The prompt page needs the user to be signed in
			c.SetSessionUsername(userId)
		}
	} else if form.Type == ResponseTypeCas {
		// not oauth but CAS SSO protocol
		service := c.Ctx.Input.Query("service")
		resp = wrapErrorResponse(nil)
		if service != "" {
			if err = model.CheckCasLogin(application, c.GetAcceptLanguage(), service); err != nil {
				c.ResponseError(err.Error())
				return
			}

			st, err := model.GenerateCasToken(userId, service, application.GetId())
			if err != nil {
				resp = wrapErrorResponse(err)
			} else {
				resp.Data = st
			}
		}

		if application.EnableSigninSession || application.HasPromptPage() {
			// The prompt page needs the user to be signed in
			c.SetSessionUsername(userId)
		}
	} else {
		resp = wrapErrorResponse(fmt.Errorf("unknown response type: %s", form.Type))
	}

	// For all successful logins, set the session expiration; if auto signin is not checked, cap it at 24 hours.
	if resp.Status == "ok" {
		expireInHours := application.CookieExpireInHours

		if expireInHours == 0 {
			expireInHours = 720
		}

		if !form.AutoSignin && expireInHours > 24 {
			expireInHours = 24
		}
		c.setExpireForSession(expireInHours, application.EnableSlidingSession)
	}

	if resp.Status == "ok" {
		err = model.RecordUserSignin(user, clientIp)
		if err != nil {
			c.ResponseError(err.Error(), nil)
			return
		}
		if c.Ctx.Input.Param("sessionSignin") != "true" {
			model.RunSigninFlows(user, application.Name, clientIp, c.Ctx.Request, model.FlowTriggerPostSignin, nil)
		}

		if authTime != 0 {
			c.SetSession("authTime", authTime)
		}

		sessionId := c.Ctx.Input.CruSession.SessionID(context.Background())
		sessionInfo := &model.SessionInfo{
			SessionId:      sessionId,
			CreatedTime:    util.GetCurrentTime(),
			LastActiveTime: util.GetCurrentTime(),
			Ip:             clientIp,
			UserAgent:      c.Ctx.Request.UserAgent(),
		}
		if sessionData := c.GetSessionData(); sessionData != nil && sessionData.ExpireTime != 0 {
			sessionInfo.ExpireTime = time.Unix(sessionData.ExpireTime, 0).Format(time.RFC3339)
		}

		_, err = model.AddSession(&model.Session{
			Owner:        user.Owner,
			Name:         user.Name,
			Application:  application.Name,
			SessionId:    []string{sessionId},
			SessionInfos: []*model.SessionInfo{sessionInfo},
		})
		if err != nil {
			c.ResponseError(err.Error(), nil)
			return
		}

		if application.EnableExclusiveSignin && edition.Has(edition.Commercial) {
			err = model.EnforceApplicationSessionLimit(user, application.Name, sessionId, application.MaxSessions)
			if err != nil {
				c.ResponseError(err.Error(), nil)
				return
			}
		}

		// The policy comes from the user's organization, a shared application must not impose
		// the setting of its own organization on the users of another one
		organization := application.OrganizationObj
		if organization == nil || organization.Name != user.Owner {
			organization, err = model.GetOrganizationByUser(user)
			if err != nil {
				c.ResponseError(err.Error(), nil)
				return
			}
		}
		if organization != nil && organization.EnableExclusiveSignin && edition.Has(edition.Commercial) {
			err = model.EnforceBrowserSessionLimit(user, sessionId, organization.MaxSessions, c.Ctx.Request.Host)
			if err != nil {
				c.ResponseError(err.Error(), nil)
				return
			}
		}
	}

	return resp
}

// GetApplicationLogin ...
// @Title GetApplicationLogin
// @Tag Login API
// @Description get application login
// @Param   clientId    query    string  true        "client id"
// @Param   responseType    query    string  true        "response type"
// @Param   redirectUri    query    string  true        "redirect uri"
// @Param   scope    query    string  true        "scope"
// @Param   state    query    string  true        "state"
// @Param   organization    query    string  false        "The organization a client ID metadata document client is added to (defaults to built-in)"
// @Success 200 {object} controllers.Response The Response object
// @router /get-app-login [get]
func (c *ApiController) GetApplicationLogin() {
	clientId := c.Ctx.Input.Query("clientId")
	responseType := c.Ctx.Input.Query("responseType")
	redirectUri := c.Ctx.Input.Query("redirectUri")
	scope := c.Ctx.Input.Query("scope")
	state := c.Ctx.Input.Query("state")
	nonce := c.Ctx.Input.Query("nonce")
	id := c.Ctx.Input.Query("id")
	loginType := c.Ctx.Input.Query("type")
	userCode := c.Ctx.Input.Query("userCode")
	organization := c.Ctx.Input.Query("organization")

	var application *model.Application
	var msg string
	var err error
	if loginType == "code" {
		msg, application, err = model.CheckOAuthLogin(clientId, organization, responseType, redirectUri, scope, state, nonce, c.GetAcceptLanguage())
		if err != nil {
			c.ResponseError(err.Error())
			return
		}
	} else if loginType == "cas" {
		application, err = model.GetApplication(id)
		if err != nil {
			c.ResponseError(err.Error())
			return
		}
		if application == nil {
			c.ResponseError(fmt.Sprintf(c.T("auth:The application: %s does not exist"), id))
			return
		}

		if redirectUri != "" {
			err = model.CheckCasLogin(application, c.GetAcceptLanguage(), redirectUri)
			if err != nil {
				c.ResponseError(err.Error())
				return
			}
		}
	} else if loginType == "device" {
		deviceAuthCache, ok := model.DeviceAuthMap.Load(userCode)
		if !ok {
			c.ResponseError(c.T("auth:UserCode Invalid"))
			return
		}

		deviceAuthCacheCast := deviceAuthCache.(model.DeviceAuthCache)
		application, err = model.GetApplication(deviceAuthCacheCast.ApplicationId)
		if err != nil {
			c.ResponseError(err.Error())
			return
		}
	}

	clientIp := util.GetClientIpFromRequest(c.Ctx.Request)
	model.CheckEntryIp(clientIp, nil, application, nil, c.GetAcceptLanguage())

	application = model.GetMaskedApplication(application, "")
	if msg != "" {
		c.ResponseError(msg, application)
	} else {
		c.ResponseOk(application)
	}
}

func setHttpClient(idProvider idp.IdProvider, provider *model.Provider) {
	if isTenantUrlProvider(provider) {
		idProvider.SetHttpClient(netutil.NewInternetOnlyHttpClient(30 * time.Second))
	} else if provider.EnableProxy || isProxyProviderType(provider.Type) {
		idProvider.SetHttpClient(proxy.ProxyHttpClient)
	} else {
		idProvider.SetHttpClient(proxy.DefaultHttpClient)
	}
}

// getSigninLookupUsername normalizes a phone number username to E.164 with the posted country code,
// so that the lookup matches the number stored at signup and users from different countries
// sharing the same local number are distinguished.
func getSigninLookupUsername(username string, countryCode string) string {
	if countryCode == "" || strings.Contains(username, "@") {
		return username
	}

	if e164, ok := stringutil.GetE164Number(username, countryCode); ok {
		return e164
	}
	return username
}

func isTenantUrlProvider(provider *model.Provider) bool {
	return model.IsTenantOwner(provider.Owner) && !isProxyProviderType(provider.Type)
}

func isProxyProviderType(providerType string) bool {
	providerTypes := []string{
		"GitHub",
		"Google",
		"Facebook",
		"LinkedIn",
		"Steam",
		"Line",
		"Amazon",
		"Instagram",
		"TikTok",
		"Twitter",
		"Uber",
		"Yahoo",
	}
	for _, v := range providerTypes {
		if strings.EqualFold(v, providerType) {
			return true
		}
	}
	return false
}

func (c *ApiController) setMfaRememberCookie(user *model.User, maxAge int) error {
	token, err := model.GetMfaRememberToken(user, user.MfaRememberDeadline)
	if err != nil {
		return err
	}

	c.Ctx.SetCookie(model.MfaRememberCookieName, token, maxAge, "/", "", c.Ctx.Input.Scheme() == "https", true, "Lax")
	return nil
}

func (c *ApiController) promptMfaSetup(user *model.User, organization *model.Organization) bool {
	if !model.IsNeedPromptMfa(organization, user) {
		return false
	}

	// The prompt page needs the user to be signed in
	c.renewSessionIdForUser(user.GetId())
	c.SetSessionUsername(user.GetId())
	c.ResponseOk(model.RequiredMfa)
	return true
}

func (c *ApiController) checkSigninCompleted(user *model.User) bool {
	isSigninPending, err := model.IsSigninPending(user)
	if err != nil {
		c.ResponseError(err.Error())
		return false
	}
	if isSigninPending {
		c.ResponseError(c.T("auth:Unauthorized operation"))
		return false
	}
	return true
}

func (c *ApiController) promptMfaSetupAfterMfa(user *model.User) bool {
	organization, err := model.GetOrganizationByUser(user)
	if err != nil {
		c.ResponseError(err.Error())
		return true
	}

	if !c.promptMfaSetup(user, organization) {
		return false
	}

	c.setMfaUserSession("")
	return true
}

func checkMfaEnable(c *ApiController, user *model.User, organization *model.Organization, verificationType string) bool {
	// a trusted device is the second factor of a password, not of a sign-in that the device itself is the credential of
	deviceSatisfiesMfa, _ := c.Ctx.Input.GetData("deviceSatisfiesMfa").(bool)
	if isDeviceSignin, _ := c.Ctx.Input.GetData("deviceSignin").(bool); isDeviceSignin {
		deviceSatisfiesMfa = false
	}

	if user.IsMfaEnabled() && !deviceSatisfiesMfa && !model.IsMfaRemembered(user, c.Ctx.GetCookie(model.MfaRememberCookieName)) {
		c.setMfaUserSession(user.GetId())
		mfaList := model.GetAllMfaProps(user, true)
		mfaAllowList := []*model.MfaProps{}
		for _, prop := range mfaList {
			if prop.MfaType == verificationType || !prop.Enabled {
				continue
			}
			prop.MfaRememberInHours = organization.MfaRememberInHours
			mfaAllowList = append(mfaAllowList, prop)
		}
		if len(mfaAllowList) >= 1 {
			c.SetSession("verificationCodeType", verificationType)
			c.Ctx.Input.CruSession.SessionRelease(context.Background(), c.Ctx.ResponseWriter)
			c.ResponseOk(model.NextMfa, mfaAllowList)
			return true
		}
	}

	return c.promptMfaSetup(user, organization)
}

// checkMfaEnableForSignin skips the MFA challenge of a sign-in method or a provider the
// admin trusts, the MFA enrollment the organization requires is still asked for
func checkMfaEnableForSignin(c *ApiController, user *model.User, organization *model.Organization, verificationType string, skipMfa bool) bool {
	if skipMfa {
		return c.promptMfaSetup(user, organization)
	}

	return checkMfaEnable(c, user, organization, verificationType)
}

func getExistUserByBindingRule(providerItem *model.ProviderItem, provider *model.Provider, application *model.Application, userInfo *idp.UserInfo) (user *model.User, err error) {
	if providerItem.BindingRule == nil {
		if provider.Type == "DingTalk" {
			providerItem.BindingRule = &[]string{"Email", "Phone", "Name"}
		} else {
			providerItem.BindingRule = &[]string{"Email", "Phone"}
		}
	}
	if len(*providerItem.BindingRule) == 0 {
		return nil, nil
	}

	for _, rule := range *providerItem.BindingRule {
		// Find existing user with Email, only one the provider vouches for: a provider
		// account with someone else's unverified email must not take over their account
		if rule == "Email" && userInfo.EmailVerified {
			user, err = getUserByEmail(application.Organization, userInfo.Email)
			if err != nil {
				return nil, err
			}
			if user != nil && isEmailBindable(user) {
				return user, nil
			}
		}

		// Find existing user with phone number, only one the provider vouches for, like the email
		if rule == "Phone" && userInfo.PhoneVerified {
			user, err = model.GetUserByPhoneAndCountryCode(application.Organization, userInfo.Phone, userInfo.CountryCode)
			if err != nil {
				return nil, err
			}
			if user != nil {
				return user, nil
			}
		}

		// Try to find existing user by username (case-insensitive)
		// This allows OAuth providers (e.g., Wecom) to automatically associate with
		// existing users when usernames match, particularly useful for enterprise
		// scenarios where signup is disabled and users already exist in Turalyon
		if rule == "Name" && (provider.Type != "DingTalk" || (userInfo.UnionId != "" && userInfo.Username == userInfo.UnionId)) {
			user, err = model.GetUserByName(application.Organization, userInfo.Username)
			if err != nil {
				return nil, err
			}
			if user != nil {
				return user, nil
			}
		}
	}

	return nil, nil
}

func isEmailBindable(user *model.User) bool {
	return user.EmailVerified || user.RegisterType != "Application Signup"
}

func getUserByProvider(organization string, provider *model.Provider, providerId string, extra ...map[string]string) (*model.User, error) {
	if model.IsFlexibleCustomProvider(provider.Type) {
		return model.GetUserByThirdPartyLink(organization, provider.Name, providerId)
	}
	if provider.Category == "SAML" {
		return model.GetUserByFields(organization, providerId)
	}
	if !model.IsUserProviderField(provider.Type) {
		return nil, nil
	}

	user, err := model.GetUserByField(organization, provider.Type, providerId)
	if err != nil || user != nil {
		return user, err
	}

	if provider.Type == "WeCom" && provider.SubType == "Internal" {
		return model.GetUserByFieldIgnoreCase(organization, provider.Type, providerId)
	}
	// a member who signed in through another WeChat app of the same open platform account
	return nil, nil
}

func checkUserFace(user *model.User, authForm *form.AuthForm, faceIdProvider *model.Provider, lang string) error {
	if faceIdProvider == nil {
		return model.CheckFaceId(user, authForm.FaceId, lang)
	}

	if !user.HasFaceIdImage() {
		return errors.New(i18n.Translate(lang, "check:Face data does not exist, cannot log in"))
	}

	ok, err := user.CheckUserFace(authForm.FaceIdImage, faceIdProvider)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New(i18n.Translate(lang, "check:Face data mismatch"))
	}
	return nil
}

func linkUserByProvider(user *model.User, provider *model.Provider, providerId string) (bool, error) {
	if model.IsFlexibleCustomProvider(provider.Type) {
		return model.LinkFlexibleCustomAccount(user, provider.Name, providerId)
	}
	// a SAML provider without a column of its own, such as Keycloak, finds its users by the NameID
	if !model.IsUserProviderField(provider.Type) {
		return false, nil
	}
	return model.LinkUserAccount(user, provider.Type, providerId)
}

// getSigninApplication returns the application signed in to, see model.GetSigninApplicationOfOrganization
func getSigninApplication(id string, organization string) (*model.Application, error) {
	application, err := model.GetApplication(id)
	if err != nil {
		return nil, err
	}
	return model.GetSigninApplicationOfOrganization(application, organization)
}

func getSigninApplicationByClientId(clientId string, organization string) (*model.Application, error) {
	application, err := model.GetApplicationByClientId(clientId)
	if err != nil {
		return nil, err
	}
	return model.GetSigninApplicationOfOrganization(application, organization)
}

// signinToUserOrganization lets "organization/username" on the sign-in page of the built-in organization sign in a user
// of another organization through that organization's default application, as /login/<organization> does
func signinToUserOrganization(authForm *form.AuthForm) error {
	if authForm.Type != ResponseTypeLogin || authForm.Organization != model.CasdoorOrganization || !strings.Contains(authForm.Username, "/") {
		return nil
	}
	organization, username := stringutil.GetOwnerAndNameFromIdNoCheck(authForm.Username)
	if organization == "" || username == "" {
		return nil
	}
	if organization == model.CasdoorOrganization {
		authForm.Username = username
		return nil
	}

	application, err := model.GetApplication(stringutil.GetId("admin", authForm.Application))
	if err != nil || application == nil || application.Organization != model.CasdoorOrganization || application.IsShared || len(application.ExternalUsers) > 0 || len(application.ExternalGroups) > 0 {
		return err
	}
	// an unknown organization signs in as usual and gets the error of an unknown user
	defaultApplication, err := model.GetDefaultApplication(stringutil.GetId("admin", organization))
	if err != nil || defaultApplication == nil {
		return nil
	}

	authForm.Organization = organization
	authForm.Application = defaultApplication.Name
	authForm.Username = username
	return nil
}

// withOtherOrganizationHint tells a user not found on the sign-in page of the built-in organization where the users of
// other organizations sign in. It is added to every unknown name, so it does not tell whether the account exists elsewhere,
// and not when unknown users are masked as wrong passwords
func (c *ApiController) withOtherOrganizationHint(err error, authForm *form.AuthForm) error {
	var signinErr *model.SigninError
	if authForm.Type != ResponseTypeLogin || authForm.Organization != model.CasdoorOrganization || conf.GetSystemConfig().EnableErrorMask || !errors.As(err, &signinErr) || signinErr.Reason != model.SigninReasonUserNotFound {
		return err
	}
	return model.NewSigninError(signinErr.Reason, fmt.Sprintf(c.T("auth:The user: %s doesn't exist. If your account belongs to another organization, sign in on the page /login/<organization> or enter <organization>/<username> as the username"), stringutil.GetId(authForm.Organization, authForm.Username)))
}

// Login ...
// @Title Login
// @Tag Login API
// @Description login
// @Param clientId        query    string  true clientId
// @Param responseType    query    string  true responseType
// @Param redirectUri     query    string  true redirectUri
// @Param scope     query    string  false  scope
// @Param state     query    string  false  state
// @Param nonce     query    string  false nonce
// @Param code_challenge_method   query    string  false code_challenge_method
// @Param code_challenge          query    string  false code_challenge
// @Param   form   body   form.AuthForm  true        "Login information"
// @Success 200 {object} controllers.Response The Response object
// @router /login [post]
func (c *ApiController) Login() {
	resp := &Response{}

	var authForm form.AuthForm
	err := json.Unmarshal(c.Ctx.Input.RequestBody, &authForm)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}
	authForm.Username = strings.TrimSpace(authForm.Username)
	defer c.recordLoginMetric(&authForm)
	c.Ctx.Input.SetData("signinApplication", authForm.Application)

	// the callback of a third-party provider posts no organization, the authorization request it comes back to carries it
	if authForm.Organization == "" {
		authForm.Organization = c.Ctx.Input.Query("organization")
	}

	verificationType := ""
	// the sign-in method whose "Skip MFA" applies, a password sign-in always takes the MFA challenge
	mfaSigninMethod := ""

	// a magic link posts no username, the one-time token in the link is the credential.
	// The passcode of a sign-in that already asked for MFA is answered further below
	isMagicLinkSignin := authForm.SigninMethod == "Magic link" && c.GetMfaUserSession() == ""
	// a trusted device signs the challenge through the device agent, the device is the credential
	isDeviceSignin := authForm.SigninMethod == model.SigninMethodDevice && c.GetMfaUserSession() == ""

	if authForm.Username != "" || isMagicLinkSignin || isDeviceSignin {
		var user *model.User
		if isMagicLinkSignin {
			// the one-time link in the email is the credential, it proves the address
			user, err = c.checkMagicLinkSignin(&authForm)
			if err == nil {
				verificationType = "email"
				mfaSigninMethod = "Magic link"
			}
		} else if isDeviceSignin {
			user, err = model.CheckDeviceSignin(c.Ctx.Request, authForm.Organization)
			if err == nil {
				mfaSigninMethod = model.SigninMethodDevice
				c.Ctx.Input.SetData("deviceSignin", true)
			}
		} else if authForm.SigninMethod == "Face ID" {
			var application *model.Application
			application, err = getSigninApplication(fmt.Sprintf("admin/%s", authForm.Application), authForm.Organization)
			if err != nil {
				c.ResponseError(err.Error(), nil)
				return
			}

			if application == nil {
				c.ResponseError(fmt.Sprintf(c.T("auth:The application: %s does not exist"), authForm.Application))
				return
			}

			if user, err = model.GetUserByFieldsForSharedApp(application, authForm.Organization, authForm.Username); err != nil {
				c.ResponseError(err.Error(), nil)
				return
			} else if user == nil {
				c.ResponseError(fmt.Sprintf(c.T("general:The user: %s doesn't exist"), stringutil.GetId(authForm.Organization, authForm.Username)))
				return
			}

			if !application.IsFaceIdEnabled() {
				c.ResponseError(c.T("auth:The login method: login with face is not enabled for the application"))
				return
			}

			faceIdProvider, err := model.GetFaceIdProviderByApplication(stringutil.GetId(application.Owner, application.Name), "false", c.GetAcceptLanguage())
			if err != nil {
				c.ResponseError(err.Error())
				return
			}

			err = model.CheckFaceIdWithLimit(user, func() error { return checkUserFace(user, &authForm, faceIdProvider, c.GetAcceptLanguage()) }, c.GetAcceptLanguage())
			if err != nil {
				c.ResponseError(err.Error(), nil)
				return
			}
		} else if authForm.Password == "" {
			var application *model.Application
			application, err = getSigninApplication(fmt.Sprintf("admin/%s", authForm.Application), authForm.Organization)
			if err != nil {
				c.ResponseError(err.Error(), nil)
				return
			}

			if application == nil {
				c.ResponseError(fmt.Sprintf(c.T("auth:The application: %s does not exist"), authForm.Application))
				return
			}

			lookupUsername := getSigninLookupUsername(authForm.Username, authForm.CountryCode)
			if user, err = model.GetUserByFieldsForSharedApp(application, authForm.Organization, lookupUsername); err != nil {
				c.ResponseError(err.Error(), nil)
				return
			} else if user == nil {
				c.answerCodeSigninSignup(application, &authForm)
				return
			}

			if !application.IsCodeSigninAllowedForUser(user) {
				c.ResponseError(c.T("auth:Signing in with a verification code or a magic link is not enabled for your account"))
				return
			}

			verificationCodeType := model.GetVerifyType(authForm.Username)
			if verificationCodeType == model.VerifyTypeEmail && !application.IsCodeSigninViaEmailEnabled() {
				c.ResponseError(c.T("auth:The login method: login with email is not enabled for the application"))
				return
			}
			if verificationCodeType == model.VerifyTypePhone && !application.IsCodeSigninViaSmsEnabled() {
				c.ResponseError(c.T("auth:The login method: login with SMS is not enabled for the application"))
				return
			}

			var checkDest string
			if verificationCodeType == model.VerifyTypePhone {
				authForm.CountryCode = user.GetCountryCode(authForm.CountryCode)
				var ok bool
				if checkDest, ok = stringutil.GetE164Number(authForm.Username, authForm.CountryCode); !ok {
					c.ResponseError(fmt.Sprintf(c.T("verification:Phone number is invalid in your region %s"), authForm.CountryCode))
					return
				}
			} else if verificationCodeType == model.VerifyTypeEmail {
				checkDest = authForm.Username
			}

			if !model.IsUserVerifyDest(user, checkDest, authForm.CountryCode) {
				c.ResponseError(fmt.Sprintf(c.T("general:The user: %s doesn't exist"), stringutil.GetId(authForm.Organization, authForm.Username)))
				return
			}

			// check result through Email or Phone
			err = model.CheckSigninCode(user, checkDest, authForm.Code, c.GetAcceptLanguage())
			if err != nil {
				c.ResponseError(fmt.Sprintf("%s - %s", verificationCodeType, err.Error()))
				return
			}

			// disable the verification code
			err = model.DisableVerificationCode(user.Owner, user, checkDest)
			if err != nil {
				c.ResponseError(err.Error(), nil)
				return
			}

			mfaSigninMethod = "Verification code"
			if verificationCodeType == model.VerifyTypePhone {
				verificationType = "sms"
				if !user.PhoneVerified {
					user.PhoneVerified = true
					_, err = model.UpdateUser(user.GetId(), user, []string{"phone_verified"}, false)
					if err != nil {
						c.ResponseError(err.Error(), nil)
						return
					}
				}
			} else {
				verificationType = "email"
				if !user.EmailVerified {
					user.EmailVerified = true
					_, err = model.UpdateUser(user.GetId(), user, []string{"email_verified"}, false)
					if err != nil {
						c.ResponseError(err.Error(), nil)
						return
					}
				}
			}
		} else {
			err = signinToUserOrganization(&authForm)
			if err != nil {
				c.ResponseError(err.Error(), nil)
				return
			}

			var application *model.Application
			application, err = getSigninApplication(fmt.Sprintf("admin/%s", authForm.Application), authForm.Organization)
			if err != nil {
				c.ResponseError(err.Error(), nil)
				return
			}

			if application == nil {
				c.ResponseError(fmt.Sprintf(c.T("auth:The application: %s does not exist"), authForm.Application))
				return
			}
			// Every request reaching this branch carries a password and is authenticated
			// by it, no matter which "signinMethod" the client claims. So the check can
			// not be limited to signinMethod == "Password", otherwise an empty or unknown
			// signinMethod would bypass the disabled password login
			if authForm.SigninMethod == "LDAP" {
				if !application.IsLdapEnabled() {
					c.ResponseError(c.T("auth:The login method: login with LDAP is not enabled for the application"))
					return
				}
			} else if !application.IsPasswordEnabled() {
				c.ResponseError(c.T("auth:The login method: login with password is not enabled for the application"))
				return
			}

			clientIp := util.GetClientIpFromRequest(c.Ctx.Request)
			lookupUsername := getSigninLookupUsername(authForm.Username, authForm.CountryCode)

			var enableCaptcha bool
			if enableCaptcha, err = model.CheckToEnableCaptcha(application, authForm.Organization, lookupUsername, clientIp); err != nil {
				c.ResponseError(err.Error())
				return
			} else if enableCaptcha {
				captchaProvider, err := model.GetCaptchaProviderByApplicationObject(application, c.GetAcceptLanguage())
				if err != nil {
					c.ResponseError(err.Error())
					return
				}

				var isHuman bool
				isHuman, err = verifyAuthFormCaptcha(captchaProvider, &authForm)
				if err != nil {
					c.ResponseError(err.Error())
					return
				}

				if !isHuman {
					c.ResponseError(c.T("verification:Turing test failed."))
					return
				}
			}

			password := authForm.Password

			if application.OrganizationObj != nil {
				password, err = util.GetUnobfuscatedPassword(application.OrganizationObj.PasswordObfuscatorType, application.OrganizationObj.PasswordObfuscatorKey, authForm.Password)
				if err != nil {
					if errors.Is(err, util.ErrInvalidPasswordCipher) {
						c.ResponseError(fmt.Sprintf(c.T("auth:The password should be encrypted with the %s password obfuscator of the organization, please sign in from the login page or encrypt the password before calling the API"), application.OrganizationObj.PasswordObfuscatorType))
					} else {
						c.ResponseError(c.T("auth:The password obfuscator of the organization is misconfigured, please ask the administrator to fix it in the organization settings"))
					}
					return
				}
			}

			isSigninViaLdap := authForm.SigninMethod == "LDAP"
			var isPasswordWithLdapEnabled bool
			if authForm.SigninMethod == "Password" {
				isPasswordWithLdapEnabled = application.IsPasswordWithLdapEnabled()
			} else {
				isPasswordWithLdapEnabled = false
			}

			if application.IsShared || len(application.ExternalUsers) > 0 || len(application.ExternalGroups) > 0 {
				var resolvedUser *model.User
				resolvedUser, err = model.GetUserByFieldsForSharedApp(application, authForm.Organization, lookupUsername)
				if err != nil {
					c.ResponseError(err.Error())
					return
				}
				if resolvedUser != nil {
					authForm.Organization = resolvedUser.Owner
					// "organization/username" of an external user
					if strings.Contains(lookupUsername, "/") {
						lookupUsername = resolvedUser.Name
					}
				}
			}

			user, err = model.CheckUserPassword(authForm.Organization, lookupUsername, password, c.GetAcceptLanguage(), enableCaptcha, isSigninViaLdap, isPasswordWithLdapEnabled)
		}

		if err != nil {
			c.responseSigninError(c.withOtherOrganizationHint(err, &authForm), "")
			return
		} else {
			var application *model.Application
			application, err = getSigninApplication(fmt.Sprintf("admin/%s", authForm.Application), authForm.Organization)
			if err != nil {
				c.ResponseError(err.Error())
				return
			}

			if application == nil {
				c.ResponseError(fmt.Sprintf(c.T("auth:The application: %s does not exist"), authForm.Application))
				return
			}

			var organization *model.Organization
			organization, err = model.GetOrganizationByUser(user)
			if err != nil {
				c.ResponseError(err.Error())
				return
			}

			// not a third-party sign-in, so no provider's contact requirement applies to this session
			c.setSigninProvider(user, "")
			if checkMfaEnableForSignin(c, user, organization, verificationType, application.IsMfaSkippedForSigninMethod(mfaSigninMethod)) {
				return
			}

			resp = c.HandleLoggedIn(application, user, &authForm)

			c.Ctx.Input.SetParam("recordUserId", user.GetId())
		}
	} else if authForm.Provider != "" {
		var application *model.Application
		if authForm.ClientId != "" {
			application, err = getSigninApplicationByClientId(authForm.ClientId, authForm.Organization)
			if err != nil {
				c.ResponseError(err.Error())
				return
			}
		} else {
			application, err = getSigninApplication(fmt.Sprintf("admin/%s", authForm.Application), authForm.Organization)
			if err != nil {
				c.ResponseError(err.Error())
				return
			}
		}

		if application == nil {
			c.ResponseError(fmt.Sprintf(c.T("auth:The application: %s does not exist"), authForm.Application))
			return
		}

		var organization *model.Organization
		organization, err = model.GetOrganization(stringutil.GetId("admin", application.Organization))
		if err != nil {
			c.ResponseError(c.T(err.Error()))
			return
		}

		var provider *model.Provider
		provider, err = model.GetProvider(stringutil.GetId("admin", authForm.Provider))
		if err != nil {
			c.ResponseError(err.Error())
			return
		}
		if provider == nil {
			c.ResponseError(fmt.Sprintf(c.T("auth:The provider: %s does not exist"), authForm.Provider))
			return
		}

		providerItem := application.GetProviderItem(provider.Name)
		// a user connects an account for an agent with the provider that the agent's application may use, which is not
		// necessarily one of its sign-in providers
		isVaultConnect := authForm.Method == "link" && provider.EnableVault && stringutil.InSlice(application.VaultProviders, provider.Name)
		if !isVaultConnect && !providerItem.IsProviderVisible() {
			c.ResponseError(fmt.Sprintf(c.T("auth:The provider: %s is not enabled for the application"), provider.Name))
			return
		}
		userInfo := &idp.UserInfo{}
		var token *oauth2.Token
		if provider.Category == "SAML" {
			// SAML
			samlRequestId, _ := c.GetSession(SamlRequestIdSessionKey).(string)
			userInfo, err = model.ParseSamlResponse(authForm.SamlResponse, provider, c.Ctx.Request.Host, samlRequestId)
			if err != nil {
				c.ResponseError(err.Error())
				return
			}
			c.DelSession(SamlRequestIdSessionKey)
		} else if provider.Category == "OAuth" {
			// OAuth
			idpInfo, err := model.FromProviderToIdpInfo(c.Ctx, provider)
			if err != nil {
				c.ResponseError(err.Error())
				return
			}
			idpInfo.CodeVerifier = authForm.CodeVerifier
			idpInfo.State = authForm.CallbackState
			if provider.Type == model.ProviderTypePlugin {
				c.ResponseError(fmt.Sprintf(c.T("auth:The provider: %s is not enabled for the application"), provider.Name))
				return
			}
			var idProvider idp.IdProvider
			idProvider, err = idp.GetIdProvider(idpInfo, authForm.RedirectUri)
			if err != nil {
				c.ResponseError(err.Error())
				return
			}
			if idProvider == nil {
				c.ResponseError(fmt.Sprintf(c.T("storage:The provider type: %s is not supported"), provider.Type))
				return
			}

			setHttpClient(idProvider, provider)

			stateApplicationName := strings.Split(authForm.State, "-org-")[0]
			if authForm.State != conf.GetSystemConfig().AuthState && stateApplicationName != application.Name {
				c.ResponseError(fmt.Sprintf(c.T("auth:State expected: %s, but got: %s"), conf.GetSystemConfig().AuthState, authForm.State))
				return
			}

			if provider.Type == "WeChat" && !idp.IsWechatTicketOfProvider(authForm.Code, provider.Name) {
				c.ResponseError(c.T("auth:Invalid token"))
				return
			}

			// https://github.com/golang/oauth2/issues/123#issuecomment-103715338
			codeKey := getProviderCodeKey(provider.GetId(), authForm.Code)
			token, err = idProvider.GetToken(authForm.Code)
			if err != nil {
				if strings.Contains(err.Error(), "invalid_grant") {
					if failure, ok := getProviderCodeFailure(codeKey); ok {
						c.ResponseErrorWithCode(failure.code, failure.msg)
						return
					}
					providerName := provider.Type
					if strings.HasPrefix(provider.Type, "Custom") && provider.DisplayName != "" {
						providerName = provider.DisplayName
					}
					c.ResponseError(fmt.Sprintf(c.T("auth:The sign-in with %s has expired or was already used, please sign in again"), providerName))
					return
				}
				c.ResponseError(err.Error())
				return
			}
			defer c.rememberProviderCodeFailure(codeKey)

			if !token.Valid() {
				c.ResponseError(c.T("auth:Invalid token"))
				return
			}
			if upstreamAuthTime := getUpstreamAuthTime(token); upstreamAuthTime > 0 {
				c.Ctx.Input.SetParam("upstreamAuthTime", strconv.FormatInt(upstreamAuthTime, 10))
			}

			userInfo, err = idProvider.GetUserInfo(token)
			if err != nil {
				c.ResponseError(fmt.Sprintf(c.T("auth:Failed to login in: %s"), err.Error()))
				return
			}

			// Apple's name only arrives in the form_post callback, and unsigned, so it
			// may set the display name but never the username or email used for binding
			if provider.Type == "Apple" {
				appleDisplayName := takeAppleDisplayNameCookie(c.Ctx)
				if appleDisplayName != "" {
					userInfo.DisplayName = appleDisplayName
				}
			}

			if provider.EmailRegex != "" {
				reg, err := regexp.Compile(provider.EmailRegex)
				if err != nil {
					c.ResponseError(fmt.Sprintf(c.T("auth:Failed to login in: %s"), err.Error()))
					return
				}
				if !reg.MatchString(userInfo.Email) {
					c.ResponseError(c.T("check:Email is invalid"))
					return
				}
			}
		}

		if authForm.Method == "signup" || authForm.Method == "signin" {
			user := &model.User{}
			if provider.Category == "SAML" && !model.IsFlexibleCustomProvider(provider.Type) {
				// The userInfo.Id is the NameID in SAML response, it could be name / email / phone
				user, err = model.GetUserByFields(application.Organization, userInfo.Id)
				if err != nil {
					c.ResponseError(err.Error())
					return
				}
			} else if provider.Category == "OAuth" || model.IsFlexibleCustomProvider(provider.Type) {
				user, err = getUserByProvider(application.Organization, provider, userInfo.Id, userInfo.Extra)
				if err != nil {
					c.ResponseError(err.Error())
					return
				}
			}

			if user != nil && !user.IsDeleted {
				// Sign in via OAuth (want to sign up but already have account)
				// sync info from 3rd-party if possible
				_, err = model.SetUserOAuthProperties(organization, user, provider.Type, userInfo, token, provider.UserMapping)
				if err != nil {
					c.ResponseError(err.Error())
					return
				}

				err = model.SaveVaultCredential(user, provider, token)
				if err != nil {
					c.ResponseError(err.Error())
					return
				}

				c.setSigninProvider(user, provider.Name)
				if checkMfaEnableForSignin(c, user, organization, verificationType, application.IsMfaSkippedForProvider(provider.Name)) {
					return
				}

				resp = c.HandleLoggedIn(application, user, &authForm)

				c.Ctx.Input.SetParam("recordUserId", user.GetId())
			} else if provider.Category == "OAuth" || provider.Category == "SAML" {
				// Sign up via OAuth
				user, err = getExistUserByBindingRule(providerItem, provider, application, userInfo)
				if err != nil {
					c.ResponseError(err.Error())
					return
				}

				if user == nil {
					if !application.EnableSignUp || !application.IsSignupAllowedFor(application.Organization) {
						c.ResponseError(fmt.Sprintf(c.T("auth:The account for provider: %s and username: %s (%s) does not exist and is not allowed to sign up as new account, please contact your IT support"), provider.Type, userInfo.Username, userInfo.DisplayName))
						return
					}

					if !providerItem.CanSignUp {
						c.ResponseError(fmt.Sprintf(c.T("auth:The account for provider: %s and username: %s (%s) does not exist and is not allowed to sign up as new account via %s, please use another way to sign up"), provider.Type, userInfo.Username, userInfo.DisplayName, provider.Type))
						return
					}

					// Check and validate invitation code
					invitation, msg := model.CheckInvitationCode(application, organization, &authForm, c.GetAcceptLanguage())
					if msg != "" {
						c.ResponseError(msg)
						return
					}
					invitationName := ""
					if invitation != nil {
						invitationName = invitation.Name
					}

					userInfo.Email = strings.ToLower(userInfo.Email)

					if msg := model.CheckSignupEmailDomain(organization, userInfo.Email, c.GetAcceptLanguage()); msg != "" {
						c.ResponseError(msg)
						return
					}

					// an organization must not end up with two users sharing an email or a phone,
					// the binding rule of the provider decides whether they are the same person
					if userInfo.Email != "" {
						var emailUser *model.User
						emailUser, err = model.GetUserByField(application.Organization, "email", userInfo.Email)
						if err != nil {
							c.ResponseError(err.Error())
							return
						}
						if emailUser != nil {
							c.ResponseError(c.T("check:Email already exists"))
							return
						}
					}

					if userInfo.Phone != "" {
						var phoneUser *model.User
						phoneUser, err = model.GetUserByPhoneAndCountryCode(application.Organization, userInfo.Phone, userInfo.CountryCode)
						if err != nil {
							c.ResponseError(err.Error())
							return
						}
						if phoneUser != nil {
							c.ResponseError(c.T("check:Phone already exists"))
							return
						}
					}

					// Handle UseEmailAsUsername for OAuth
					if organization.UseEmailAsUsername && userInfo.Email != "" {
						userInfo.Username = userInfo.Email
					}

					// Handle username conflicts
					var tmpUser *model.User
					tmpUser, err = model.GetUser(stringutil.GetId(application.Organization, userInfo.Username))
					if err != nil {
						c.ResponseError(err.Error())
						return
					}

					if tmpUser != nil {
						uidStr := strings.Split(stringutil.GenerateUUID(), "-")
						userInfo.Username = fmt.Sprintf("%s_%s", userInfo.Username, uidStr[1])
					}

					properties := map[string]string{}
					var count int64
					count, err = model.GetUserCount(application.Organization, "", "", "", "")
					if err != nil {
						c.ResponseError(err.Error())
						return
					}

					properties["no"] = strconv.Itoa(int(count + 2))
					var initScore int
					initScore, err = organization.GetInitScore()
					if err != nil {
						c.ResponseError(fmt.Errorf(c.T("account:Get init score failed, error: %w"), err).Error())
						return
					}

					userId := userInfo.Id
					if userId == "" {
						userId = stringutil.GenerateId()
					}

					user = &model.User{
						Owner:             application.Organization,
						Name:              userInfo.Username,
						CreatedTime:       util.GetCurrentTime(),
						Id:                userId,
						Type:              "normal-user",
						DisplayName:       userInfo.DisplayName,
						Avatar:            userInfo.AvatarUrl,
						Address:           []string{},
						Email:             userInfo.Email,
						EmailVerified:     userInfo.EmailVerified,
						Phone:             userInfo.Phone,
						PhoneVerified:     userInfo.Phone != "" && userInfo.PhoneVerified,
						CountryCode:       userInfo.CountryCode,
						Region:            userInfo.CountryCode,
						Language:          authForm.Language,
						Score:             initScore,
						IsAdmin:           false,
						IsForbidden:       false,
						IsDeleted:         false,
						SignupApplication: application.Name,
						Properties:        properties,
						Invitation:        invitationName,
						InvitationCode:    authForm.InvitationCode,
						RegisterType:      "Application Signup",
						RegisterSource:    fmt.Sprintf("%s/%s", application.Organization, application.Name),
					}

					// Set group from invitation code if available, otherwise use provider's signup group or application's default group
					if invitation != nil && invitation.SignupGroup != "" {
						user.Groups = []string{invitation.SignupGroup}
					} else if providerItem.SignupGroup != "" {
						user.Groups = []string{providerItem.SignupGroup}
					} else if application.DefaultGroup != "" {
						user.Groups = []string{application.DefaultGroup}
					}

					if application.DefaultTag != "" && user.Tag == "" {
						user.Tag = application.DefaultTag
					}

					application.ApplySignupApproval(user)

					if deny := model.RunSignupFlows(user, application.Name, util.GetClientIpFromRequest(c.Ctx.Request), c.Ctx.Request, model.FlowTriggerPreSignup); deny != "" {
						c.ResponseError(deny)
						return
					}

					var affected bool
					affected, err = model.AddUser(user, c.GetAcceptLanguage())
					if err != nil {
						c.ResponseError(err.Error())
						return
					}
					if affected {
						model.RunSignupFlows(user, application.Name, util.GetClientIpFromRequest(c.Ctx.Request), c.Ctx.Request, model.FlowTriggerPostSignup)
					}

					if !affected {
						c.ResponseError(fmt.Sprintf(c.T("auth:Failed to create user, user information is invalid: %s"), stringutil.StructToJson(user)))
						return
					}

					// Increment invitation usage count
					if invitation != nil {
						invitation.UsedCount += 1
						_, err = model.UpdateInvitation(invitation.GetId(), invitation, c.GetAcceptLanguage())
						if err != nil {
							c.ResponseError(err.Error())
							return
						}
					}
				}

				// sync info from 3rd-party if possible
				_, err = model.SetUserOAuthProperties(organization, user, provider.Type, userInfo, token, provider.UserMapping)
				if err != nil {
					c.ResponseError(err.Error())
					return
				}

				err = model.SaveVaultCredential(user, provider, token)
				if err != nil {
					c.ResponseError(err.Error())
					return
				}

				_, err = linkUserByProvider(user, provider, userInfo.Id)
				if err != nil {
					c.ResponseError(err.Error())
					return
				}

				c.setSigninProvider(user, provider.Name)
				if checkMfaEnableForSignin(c, user, organization, verificationType, application.IsMfaSkippedForProvider(provider.Name)) {
					return
				}

				resp = c.HandleLoggedIn(application, user, &authForm)

				c.Ctx.Input.SetParam("recordUserId", user.GetId())
				c.Ctx.Input.SetParam("recordSignup", "true")
			} else if provider.Category == "SAML" {
				// TODO: since we get the user info from SAML response, we can try to create the user
				resp = &Response{Status: "error", Msg: fmt.Sprintf(c.T("general:The user: %s doesn't exist"), stringutil.GetId(application.Organization, userInfo.Id))}
			}
			// resp = &Response{Status: "ok", Msg: "", Data: res}
		} else { // authForm.Method == "link"
			if !c.checkCredentialedOrigin() {
				return
			}

			userId := c.GetSessionUsername()
			if userId == "" {
				c.ResponseError(fmt.Sprintf(c.T("general:The user: %s doesn't exist"), stringutil.GetId(application.Organization, userInfo.Id)), userInfo)
				return
			}

			var oldUser *model.User
			oldUser, err = getUserByProvider(application.Organization, provider, userInfo.Id, userInfo.Extra)
			if err != nil {
				c.ResponseError(err.Error())
				return
			}

			var user *model.User
			user, err = model.GetUser(userId)
			if err != nil {
				c.ResponseError(err.Error())
				return
			}

			// the account is linked already: connecting it again for agents only keeps its new tokens
			if oldUser != nil && user != nil && oldUser.GetId() == user.GetId() {
				err = model.SaveVaultCredential(user, provider, token)
				if err != nil {
					c.ResponseError(err.Error())
					return
				}
				c.ResponseOk(true)
				return
			}

			if oldUser != nil {
				// the provider sign-in proved the other account too, so offer to merge it into this one
				if user != nil && oldUser.Name != user.Name && model.GetUserMergeError(oldUser, user, c.GetAcceptLanguage()) == "" {
					c.setPendingUserMerge(oldUser, provider.Name)
					c.ResponseOk(map[string]interface{}{"merge": true, "name": oldUser.Name, "displayName": oldUser.DisplayName})
					return
				}

				c.ResponseError(fmt.Sprintf(c.T("auth:The account for provider: %s and username: %s (%s) is already linked to another account: %s (%s)"), provider.Type, userInfo.Username, userInfo.DisplayName, oldUser.Name, oldUser.DisplayName))
				return
			}

			// sync info from 3rd-party if possible
			_, err = model.SetUserOAuthProperties(organization, user, provider.Type, userInfo, token, provider.UserMapping)
			if err != nil {
				c.ResponseError(err.Error())
				return
			}

			err = model.SaveVaultCredential(user, provider, token)
			if err != nil {
				c.ResponseError(err.Error())
				return
			}

			var isLinked bool
			isLinked, err = linkUserByProvider(user, provider, userInfo.Id)
			if err != nil {
				c.ResponseError(err.Error())
				return
			}

			if isLinked {
				resp = &Response{Status: "ok", Msg: "", Data: isLinked}
			} else {
				resp = &Response{Status: "error", Msg: "Failed to link user account", Data: isLinked}
			}
		}
	} else if c.GetMfaUserSession() != "" && (authForm.Passcode != "" || authForm.RecoveryCode != "" || c.GetSessionUsername() == "") {
		var user *model.User
		user, err = model.GetUser(c.GetMfaUserSession())
		if err != nil {
			c.ResponseError(err.Error())
			return
		}
		if user == nil {
			c.ResponseError("expired user session")
			return
		}

		var application *model.Application
		if authForm.ClientId == "" {
			application, err = getSigninApplication(fmt.Sprintf("admin/%s", authForm.Application), authForm.Organization)
		} else {
			application, err = getSigninApplicationByClientId(authForm.ClientId, authForm.Organization)
		}
		if err != nil {
			c.ResponseError(err.Error())
			return
		}

		if application == nil {
			c.ResponseError(fmt.Sprintf(c.T("auth:The application: %s does not exist"), authForm.Application))
			return
		}

		var organization *model.Organization
		organization, err = model.GetOrganization(stringutil.GetId("admin", application.Organization))
		if err != nil {
			c.ResponseError(c.T(err.Error()))
			return
		}

		if authForm.Passcode != "" {
			if authForm.MfaType == c.GetSession("verificationCodeType") {
				c.ResponseError("Invalid multi-factor authentication type")
				return
			}
			user.CountryCode = user.GetCountryCode(user.CountryCode)
			mfaProps := c.getMfaAuthProps(user, authForm.MfaType)
			if !mfaProps.Enabled {
				c.ResponseError("Invalid multi-factor authentication type")
				return
			}
			mfaUtil := model.GetMfaUtil(authForm.MfaType, mfaProps)
			if mfaUtil == nil {
				c.ResponseError("Invalid multi-factor authentication type")
				return
			}

			err = model.VerifyMfaWithLimit(user, func() error { return c.verifyMfaPasscode(user, mfaProps, authForm.Passcode) }, c.GetAcceptLanguage())
			if err != nil {
				c.responseSigninError(err, model.SigninReasonMfaFailed)
				return
			}

			if authForm.EnableMfaRemember {
				mfaRememberInSeconds := organization.MfaRememberInHours * 3600
				currentTime := util.String2Time(util.GetCurrentTime())
				duration := time.Duration(mfaRememberInSeconds) * time.Second
				user.MfaRememberDeadline = util.Time2String(currentTime.Add(duration))
				_, err = model.UpdateUser(user.GetId(), user, []string{"mfa_remember_deadline"}, user.IsAdmin)
				if err != nil {
					c.ResponseError(err.Error())
					return
				}
				err = c.setMfaRememberCookie(user, mfaRememberInSeconds)
				if err != nil {
					c.ResponseError(err.Error())
					return
				}
			}
			c.SetSession("verificationCodeType", "")
		} else if authForm.RecoveryCode != "" {
			err = model.VerifyMfaWithLimit(user, func() error { return model.MfaRecover(user, authForm.RecoveryCode) }, c.GetAcceptLanguage())
			if err != nil {
				c.responseSigninError(err, model.SigninReasonMfaFailed)
				return
			}
		} else {
			c.ResponseError("missing passcode or recovery code")
			return
		}

		if c.promptMfaSetupAfterMfa(user) {
			return
		}

		resp = c.HandleLoggedIn(application, user, &authForm)
		c.setMfaUserSession("")

		c.Ctx.Input.SetParam("recordUserId", user.GetId())
	} else {
		if c.GetSessionUsername() != "" {
			// user already signed in to Turalyon, so let the user click the avatar button to do the quick sign-in
			var application *model.Application
			application, err = getSigninApplication(fmt.Sprintf("admin/%s", authForm.Application), authForm.Organization)
			if err != nil {
				c.ResponseError(err.Error())
				return
			}

			if application == nil {
				c.ResponseError(fmt.Sprintf(c.T("auth:The application: %s does not exist"), authForm.Application))
				return
			}

			// the application's own idle timeout: an idle Turalyon session can't sign in to it without the password again
			if application.InactiveTimeoutMinutes > 0 && edition.Has(edition.Commercial) {
				if previousTime, ok := c.Ctx.Input.GetData("previousRequestTime").(time.Time); ok && time.Since(previousTime) > time.Duration(application.InactiveTimeoutMinutes)*time.Minute {
					c.ClearUserSession()
					c.ResponseError(fmt.Sprintf(c.T("auth:Timeout for inactivity of %d minutes"), application.InactiveTimeoutMinutes))
					return
				}
			}

			if authForm.Provider == "" {
				authForm.Provider = authForm.ProviderBack
			}

			user := c.GetCurrentUser()
			if user == nil {
				c.ResponseError(c.T("auth:Unauthorized operation"))
				return
			}

			var organization *model.Organization
			organization, err = model.GetOrganizationByUser(user)
			if err != nil {
				c.ResponseError(err.Error())
				return
			}

			// the MFA enrollment is checked here too, otherwise it could be bypassed by
			// visiting the authorize URL of another application with an existing session
			if model.IsNeedPromptMfa(organization, user) {
				c.ResponseOk(model.RequiredMfa)
				return
			}

			// prompt=login and an expired max_age ask the user to enter credentials again
			if !model.IsSessionAuthFresh(c.Ctx.Input.Query("prompt"), c.Ctx.Input.Query("max_age"), c.getSessionAuthTime()) {
				c.ResponseError(c.T("auth:Please sign in again"), "login_required")
				return
			}

			c.Ctx.Input.SetParam("sessionSignin", "true")
			resp = c.HandleLoggedIn(application, user, &authForm)

			c.Ctx.Input.SetParam("recordUserId", user.GetId())
		} else if authForm.Code != "" {
			// the second step of a provider sign-in whose session is gone, e.g. finished in another tab
			c.ResponseError(c.T("auth:Please sign in again"))
			return
		} else {
			c.ResponseError(c.T("auth:Unknown authentication type (not password or provider)"))
			return
		}
	}

	if authForm.Language != "" {
		user := c.GetCurrentUser()
		if user != nil {
			user.Language = authForm.Language
			_, err = model.UpdateUser(user.GetId(), user, []string{"language"}, user.IsAdmin)
			if err != nil {
				c.ResponseError(err.Error())
				return
			}
		}
	}

	c.Data["json"] = resp
	c.ServeJSON()
}

func (c *ApiController) recordLoginMetric(authForm *form.AuthForm) {
	status, _ := c.Ctx.Input.GetData("responseStatus").(string)
	if resp, ok := c.Data["json"].(*Response); ok && resp != nil {
		status = resp.Status
	}

	userId := c.Ctx.Input.Param("recordUserId")
	result := ""
	if status == "error" {
		result = "failure"
	} else if status == "ok" && userId != "" {
		result = "success"
	} else {
		return
	}

	var application *model.Application
	if authForm.Application != "" {
		application, _ = model.GetApplication(stringutil.GetId("admin", authForm.Application))
	}
	if application == nil && authForm.ClientId != "" {
		application, _ = model.GetApplicationByClientId(authForm.ClientId)
	}

	applicationName := ""
	organizationName := ""
	if application != nil {
		applicationName = application.Name
		organizationName = application.Organization
	}

	if userId != "" {
		organizationName, _ = stringutil.GetOwnerAndNameFromIdNoCheck(userId)
	} else if authForm.Organization != "" && authForm.Organization != organizationName {
		organization, err := model.GetOrganization(stringutil.GetId("admin", authForm.Organization))
		if err == nil && organization != nil {
			organizationName = organization.Name
		}
	}

	model.LoginCounter.WithLabelValues(organizationName, applicationName, result).Inc()
}

// SamlRequestIdSessionKey holds the ID of the AuthnRequest the browser was sent to the
// IdP with, so that only the response to it can complete the login.
const SamlRequestIdSessionKey = "samlRequestId"

func (c *ApiController) GetSamlLogin() {
	providerId := c.Ctx.Input.Query("id")
	relayState := c.Ctx.Input.Query("relayState")
	authURL, method, requestId, err := model.GenerateSamlRequest(providerId, relayState, c.Ctx.Request.Host, c.GetAcceptLanguage())
	if err != nil {
		c.ResponseError(err.Error())
		return
	}

	// the redirect binding carries the login_hint the application gave Turalyon on to the IdP, which
	// Microsoft Entra ID and others use to pick or prefill the account
	if loginHint := c.Ctx.Input.Query("loginHint"); loginHint != "" && method == "GET" {
		if parsed, err := url.Parse(authURL); err == nil {
			query := parsed.Query()
			query.Set("login_hint", loginHint)
			parsed.RawQuery = query.Encode()
			authURL = parsed.String()
		}
	}
	c.SetSession(SamlRequestIdSessionKey, requestId)
	c.ResponseOk(authURL, method)
}

func (c *ApiController) HandleSamlLogin() {
	relayState := c.Ctx.Input.Query("RelayState")
	samlResponse := c.Ctx.Input.Query("SAMLResponse")
	decode, err := base64.StdEncoding.DecodeString(relayState)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}
	slice := strings.Split(string(decode), "&")
	if len(slice) < 5 {
		c.ResponseError("invalid RelayState format")
		return
	}
	redirectTarget := slice[4]
	if !model.IsValidSamlRedirectURL(redirectTarget, c.Ctx.Request.Host) {
		c.ResponseError("invalid redirect URL in RelayState: must point to this Turalyon instance")
		return
	}
	relayState = url.QueryEscape(relayState)
	samlResponse = url.QueryEscape(samlResponse)
	targetUrl := fmt.Sprintf("%s?relayState=%s&samlResponse=%s",
		redirectTarget, relayState, samlResponse)
	c.Redirect(targetUrl, http.StatusSeeOther)
}

// HandleOfficialAccountEvent ...
// @Tag System API
// @Title HandleOfficialAccountEvent
// @Description Handle WeChat Official Account webhook event
// @Param   signature query string false "WeChat signature"
// @Param   timestamp query string false "WeChat timestamp"
// @Param   nonce     query string false "WeChat nonce"
// @router /webhook [POST]
// @Success 200 {object} controllers.Response The Response object
func (c *ApiController) HandleOfficialAccountEvent() {
	if c.Ctx.Request.Method == "GET" {
		s := c.Ctx.Request.FormValue("echostr")
		echostr, _ := strconv.Atoi(s)
		c.SetData(echostr)
		c.ServeJSON()
		return
	}
	respBytes, err := io.ReadAll(c.Ctx.Request.Body)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}
	signature := c.Ctx.Input.Query("signature")
	timestamp := c.Ctx.Input.Query("timestamp")
	nonce := c.Ctx.Input.Query("nonce")
	var data struct {
		MsgType      string `xml:"MsgType"`
		Event        string `xml:"Event"`
		EventKey     string `xml:"EventKey"`
		FromUserName string `xml:"FromUserName"`
		Ticket       string `xml:"Ticket"`
	}
	err = xml.Unmarshal(respBytes, &data)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}
	if strings.ToUpper(data.Event) != "SCAN" && strings.ToUpper(data.Event) != "SUBSCRIBE" {
		c.Ctx.WriteString("")
		return
	}
	if data.Ticket == "" {
		c.ResponseError("empty ticket")
		return
	}

	providerId := data.EventKey
	provider, err := model.GetProvider(providerId)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}
	if provider == nil {
		c.ResponseError(fmt.Sprintf(c.T("auth:The provider: %s does not exist"), providerId))
		return
	}

	if provider.Type != "WeChat" || provider.Content == "" || !idp.VerifyWechatSignature(provider.Content, nonce, timestamp, signature) {
		c.ResponseError("invalid signature")
		return
	}

	idp.Lock.Lock()
	if idp.WechatCacheMap == nil {
		idp.WechatCacheMap = make(map[string]idp.WechatCacheMapValue)
	}
	idp.WechatCacheMap[data.Ticket] = idp.WechatCacheMapValue{
		IsScanned:     true,
		WechatUnionId: data.FromUserName,
		ProviderName:  provider.Name,
	}
	idp.Lock.Unlock()

	c.Ctx.WriteString("")
}

// GetWebhookEventType ...
// @Tag System API
// @Title GetWebhookEventType
// @router /get-webhook-event [GET]
// @Param   ticket     query    string  true        "The eventId of QRCode"
// @Success 200 {object} controllers.Response The Response object
func (c *ApiController) GetWebhookEventType() {
	ticket := c.Ctx.Input.Query("ticket")

	idp.Lock.RLock()
	_, ok := idp.WechatCacheMap[ticket]
	idp.Lock.RUnlock()
	if !ok {
		c.ResponseError("ticket not found")
		return
	}

	c.ResponseOk("SCAN", ticket)
}

// GetQRCode
// @Tag System API
// @Title GetWechatQRCode
// @router /get-qrcode [GET]
// @Param   id     query    string  true        "The id ( owner/name ) of provider"
// @Success 200 {object} controllers.Response The Response object
func (c *ApiController) GetQRCode() {
	providerId := c.Ctx.Input.Query("id")
	provider, err := model.GetProvider(providerId)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}
	if provider == nil {
		c.ResponseError(fmt.Sprintf(c.T("auth:The provider: %s does not exist"), providerId))
		return
	}

	code, ticket, err := idp.GetWechatOfficialAccountQRCode(provider.ClientId2, provider.ClientSecret2, providerId)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}

	c.ResponseOk(code, ticket)
}

// GetCaptchaStatus
// @Title GetCaptchaStatus
// @Tag Token API
// @Description Get Login Error Counts
// @Param   id     query    string  true        "The id ( owner/name ) of user"
// @Success 200 {object} controllers.Response The Response object
// @router /get-captcha-status [get]
func (c *ApiController) GetCaptchaStatus() {
	organization := c.Ctx.Input.Query("organization")
	userId := c.Ctx.Input.Query("userId")
	applicationName := c.Ctx.Input.Query("application")

	application, err := model.GetApplication(fmt.Sprintf("admin/%s", applicationName))
	if err != nil {
		c.ResponseError(err.Error())
		return
	}
	if application == nil {
		c.ResponseError("application not found")
		return
	}

	clientIp := util.GetClientIpFromRequest(c.Ctx.Request)
	captchaEnabled, err := model.CheckToEnableCaptcha(application, organization, userId, clientIp)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}
	c.ResponseOk(captchaEnabled)
	return
}

// Callback
// @Title Callback
// @Tag Callback API
// @Description Handle OAuth callback redirect
// @Param   code  query string false "OAuth authorization code"
// @Param   state query string false "OAuth state parameter"
// @router /Callback [post]
// @Success 200 {object} model.Userinfo The Response object
func (c *ApiController) Callback() {
	code := c.GetString("code")
	state := c.GetString("state")

	setAppleDisplayNameCookie(c.Ctx, getAppleDisplayName(c.GetString("user")))

	frontendCallbackUrl := fmt.Sprintf("%s/callback?code=%s&state=%s", conf.GetBasePath(), url.QueryEscape(code), url.QueryEscape(state))
	c.Ctx.Redirect(http.StatusFound, frontendCallbackUrl)
}

// DeviceAuth
// @Title DeviceAuth
// @Tag Device Authorization Endpoint
// @Description Endpoint for the device authorization flow
// @Param   client_id query string true  "The OAuth2 client ID"
// @Param   scope     query string false "The requested scope"
// @router /device-auth [post]
// @Success 200 {object} model.DeviceAuthResponse The Response object
func (c *ApiController) DeviceAuth() {
	clientId := c.Ctx.Input.Query("client_id")
	scope := c.Ctx.Input.Query("scope")
	resource := c.Ctx.Input.Query("resource")
	if clientId == "" {
		c.responseDeviceAuthError(model.InvalidRequest, "missing client_id")
		return
	}

	// Validate resource parameter (RFC 8707)
	if err := model.ValidateResourceURI(resource); err != nil {
		c.responseDeviceAuthError(model.InvalidTarget, err.Error())
		return
	}

	application, err := model.GetApplicationByClientId(clientId)
	if err != nil {
		c.responseDeviceAuthError("server_error", err.Error())
		return
	}

	if application == nil {
		c.responseDeviceAuthError(model.InvalidClient, c.T("token:Invalid client_id"))
		return
	}

	// the device_code grant type is enough for an RFC 8628 client, the Device login sign-in method is the QR code on
	// the login page and also allows the flow for the applications configured before the grant type was checked here
	if !model.IsGrantTypeValid("urn:ietf:params:oauth:grant-type:device_code", application.GrantTypes) && !application.HasSigninMethod("Device login") {
		c.responseDeviceAuthError(model.UnauthorizedClient, "device login is not enabled for this application")
		return
	}

	deviceCode := stringutil.GenerateId()
	userCode := ""
	for i := 0; i < 5; i++ {
		code := stringutil.GetRandomName()
		if _, ok := model.DeviceAuthMap.Load(code); !ok {
			userCode = code
			break
		}
	}
	if userCode == "" {
		c.responseDeviceAuthError("server_error", "failed to generate a unique user code")
		return
	}

	cancelToken := stringutil.GenerateId()

	expiresIn := application.CodeResendTimeout
	if expiresIn <= 0 {
		expiresIn = model.DeviceAuthExpiresIn
	}

	deviceAuthCache := model.DeviceAuthCache{
		UserSignIn:    false,
		UserName:      "",
		Scope:         scope,
		Resource:      resource,
		ApplicationId: application.GetId(),
		ClientId:      application.ClientId,
		RequestAt:     time.Now(),
		Status:        model.DeviceAuthStatusPending,
		ExpiresIn:     expiresIn,
	}

	userAuthCache := model.DeviceAuthCache{
		UserSignIn:    false,
		UserName:      deviceCode,
		Scope:         scope,
		ApplicationId: application.GetId(),
		RequestAt:     time.Now(),
		Status:        model.DeviceAuthStatusPending,
		CancelToken:   cancelToken,
		ExpiresIn:     expiresIn,
	}

	model.DeviceAuthMap.Store(deviceCode, deviceAuthCache)
	model.DeviceAuthMap.Store(userCode, userAuthCache)

	c.Data["json"] = model.GetDeviceAuthResponse(deviceCode, userCode, cancelToken, c.Ctx.Request.Host, expiresIn)
	c.ServeJSON()
}

func (c *ApiController) responseDeviceAuthError(errorCode string, description string) {
	c.Data["json"] = &model.TokenError{
		Error:            errorCode,
		ErrorDescription: description,
	}
	if errorCode == "server_error" {
		c.Ctx.Output.SetStatus(http.StatusInternalServerError)
	} else {
		c.SetTokenErrorHttpStatus()
	}
	c.ServeJSON()
}

// CancelDeviceAuth
// @Title CancelDeviceAuth
// @Tag Device Authorization Endpoint
// @Description cancel a pending device authorization flow
// @Param   userCode    query string true "The user code to cancel"
// @Param   cancelToken query string true "The cancellation token"
// @router /cancel-device-auth [post]
func (c *ApiController) CancelDeviceAuth() {
	userCode := c.Ctx.Input.Query("userCode")
	cancelToken := c.Ctx.Input.Query("cancelToken")

	deviceAuthCache, ok := model.DeviceAuthMap.Load(userCode)
	if !ok {
		c.ResponseError(c.T("auth:UserCode Invalid"))
		return
	}

	userCodeCache := deviceAuthCache.(model.DeviceAuthCache)
	if userCodeCache.CancelToken == "" || userCodeCache.CancelToken != cancelToken {
		c.ResponseError(c.T("auth:UserCode Invalid"))
		return
	}

	model.DeviceAuthMap.Delete(userCode)

	if userCodeCache.UserName != "" {
		model.DeviceAuthMap.Delete(userCodeCache.UserName)
	}

	c.ResponseOk("Canceled")
}

// DeviceAuthComplete
// @Title DeviceAuthComplete
// @Tag Device Authorization Endpoint
// @Description Complete device authorization by establishing a browser session after token issuance
// @Param   deviceCode query string true "The device code to complete"
// @router /device-auth-complete [post]
func (c *ApiController) DeviceAuthComplete() {
	deviceCode := c.Ctx.Input.Query("deviceCode")
	if deviceCode == "" {
		c.ResponseError(c.T("auth:DeviceCode Invalid"))
		return
	}

	deviceAuthCacheAny, ok := model.DeviceAuthMap.Load(deviceCode)
	if !ok {
		c.ResponseError(c.T("auth:DeviceCode Invalid"))
		return
	}

	deviceAuthCache := deviceAuthCacheAny.(model.DeviceAuthCache)
	if deviceAuthCache.Status != model.DeviceAuthStatusTokenIssued {
		c.ResponseError(c.T("auth:DeviceCode Invalid"))
		return
	}

	if deviceAuthCache.IsExpired() {
		model.DeviceAuthMap.Delete(deviceCode)
		c.ResponseError(c.T("auth:UserCode Expired"))
		return
	}

	application, err := model.GetApplication(deviceAuthCache.ApplicationId)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}
	if application == nil {
		c.ResponseError(fmt.Sprintf(c.T("auth:The application: %s does not exist"), deviceAuthCache.ApplicationId))
		return
	}

	user, err := model.GetUser(deviceAuthCache.UserName)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}
	if user == nil {
		c.ResponseError(fmt.Sprintf(c.T("general:The user: %s doesn't exist"), deviceAuthCache.UserName))
		return
	}

	responseType := c.Ctx.Input.Query("responseType")
	if responseType == "" {
		responseType = "login"
	}
	if responseType != "login" {
		requestClientId := c.Ctx.Input.Query("clientId")
		if requestClientId != application.ClientId {
			c.ResponseError(c.T("auth:The application does not match the device authorization request"))
			return
		}

		if deviceAuthCache.Scope != "" {
			requestScope := c.Ctx.Input.Query("scope")
			if requestScope != "" {
				allowedScopes := make(map[string]bool)
				for _, s := range strings.Fields(deviceAuthCache.Scope) {
					allowedScopes[s] = true
				}
				for _, s := range strings.Fields(requestScope) {
					if !allowedScopes[s] {
						c.ResponseError(c.T("auth:Requested scope exceeds original device authorization scope"))
						return
					}
				}
			}
		}
	}

	model.DeviceAuthMap.Delete(deviceCode)

	authForm := form.AuthForm{
		Type: responseType,
	}
	resp := c.HandleLoggedIn(application, user, &authForm)
	if resp == nil {
		return
	}
	c.limitSessionToClient(application, user, deviceAuthCache.Scope)

	c.Ctx.Input.SetParam("recordUserId", user.GetId())
	c.Data["json"] = resp
	c.ServeJSON()
}

func (c *ApiController) limitSessionToClient(application *model.Application, user *model.User, scope string) {
	isCrossOrgClient := application.Organization != "built-in" && user.Owner != application.Organization
	if !application.IsDynamicClient() && !isCrossOrgClient {
		return
	}

	c.SetSession("scope", scope)
	c.SetSession("aud", application.ClientId)
}
