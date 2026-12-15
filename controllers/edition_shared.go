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
	"strings"

	"github.com/casdoor/casdoor/ee"
	"github.com/casdoor/casdoor/libtly/object"
	"github.com/casdoor/casdoor/libtly/stringutil"
)

// checkEnterprisePolicyChange validates a changed enterprise policy and stops the admins whose duty doesn't cover it
func (c *ApiController) checkEnterprisePolicyChange(oldOrganization *object.Organization, organization *object.Organization) error {
	editor := c.GetCurrentUser()
	if oldOrganization == nil {
		if err := ee.ValidateDelegatedAdmins(organization.Name, organization.EnterprisePolicy, c.GetAcceptLanguage()); err != nil {
			return err
		}
		return ee.ValidateEnterprisePolicy(organization.EnterprisePolicy, nil, c.GetAcceptLanguage())
	}

	err := ee.CheckOrganizationDutyChange(oldOrganization, organization, editor)
	if err != nil {
		return err
	}
	if stringutil.StructToJson(oldOrganization.EnterprisePolicy) == stringutil.StructToJson(organization.EnterprisePolicy) {
		return nil
	}
	if err = ee.ValidateDelegatedAdmins(organization.Name, organization.EnterprisePolicy, c.GetAcceptLanguage()); err != nil {
		return err
	}
	// whoever separates the admins of their own organization has to stay a security admin
	if editor != nil && editor.Owner != organization.Name {
		editor = nil
	}
	return ee.ValidateEnterprisePolicy(organization.EnterprisePolicy, editor, c.GetAcceptLanguage())
}

// maskPersonalInfo masks the phone, email and ID card of other users for the console, under the organization's
// security policy. The applications calling the API with their credentials get the values.
func (c *ApiController) maskPersonalInfo(users ...*object.User) {
	requester := c.GetSessionUsername()
	if strings.HasPrefix(requester, "app/") {
		return
	}
	for _, user := range users {
		if user != nil && user.GetId() != requester {
			ee.MaskPersonalInfo(user)
		}
	}
}
