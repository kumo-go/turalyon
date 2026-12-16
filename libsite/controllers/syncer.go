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
	"encoding/json"
	"fmt"

	"github.com/beego/beego/v2/core/utils/pagination"
	"github.com/kumo-go/turalyon/libsite/model"
	"github.com/kumo-go/turalyon/libutil/stringutil"
)

// GetSyncers
// @Title GetSyncers
// @Tag Syncer API
// @Description get syncers
// @Param   owner     query    string  true        "The owner of syncers"
// @Success 200 {array} model.Syncer The Response object
// @router /get-syncers [get]
func (c *ApiController) GetSyncers() {
	owner := c.Ctx.Input.Query("owner")
	limit := c.Ctx.Input.Query("pageSize")
	page := c.Ctx.Input.Query("p")
	field := c.Ctx.Input.Query("field")
	value := c.Ctx.Input.Query("value")
	sortField := c.Ctx.Input.Query("sortField")
	sortOrder := c.Ctx.Input.Query("sortOrder")
	organization := c.Ctx.Input.Query("organization")

	if limit == "" || page == "" {
		syncers, err := model.GetMaskedSyncers(model.GetOrganizationSyncers(owner, organization))
		if err != nil {
			c.ResponseError(err.Error())
			return
		}

		c.ResponseOk(syncers)
	} else {
		limit := stringutil.ParseInt(limit)
		count, err := model.GetSyncerCount(owner, organization, field, value)
		if err != nil {
			c.ResponseError(err.Error())
			return
		}

		paginator := pagination.NewPaginator(c.Ctx.Request, limit, count)
		syncers, err := model.GetMaskedSyncers(model.GetPaginationSyncers(owner, organization, paginator.Offset(), limit, field, value, sortField, sortOrder))
		if err != nil {
			c.ResponseError(err.Error())
			return
		}

		c.ResponseOk(syncers, paginator.Nums())
	}
}

// GetSyncer
// @Title GetSyncer
// @Tag Syncer API
// @Description get syncer
// @Param   id     query    string  true        "The id ( owner/name ) of the syncer"
// @Success 200 {object} model.Syncer The Response object
// @router /get-syncer [get]
func (c *ApiController) GetSyncer() {
	id := c.Ctx.Input.Query("id")
	organization := c.Ctx.Input.Query("organization")

	var syncer *model.Syncer
	var err error

	isGlobalAdmin, _ := c.isGlobalAdmin()
	if isGlobalAdmin {
		syncer, err = model.GetSyncer(id)
	} else {
		syncer, err = model.GetSyncerByOrganization(id, organization)
	}

	syncer, err = model.GetMaskedSyncer(syncer, err)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}

	c.ResponseOk(syncer)
}

// UpdateSyncer
// @Title UpdateSyncer
// @Tag Syncer API
// @Description update syncer
// @Param   id     query    string  true        "The id ( owner/name ) of the syncer"
// @Param   body    body   model.Syncer  true        "The details of the syncer"
// @Success 200 {object} controllers.Response The Response object
// @router /update-syncer [post]
func (c *ApiController) UpdateSyncer() {
	id := c.Ctx.Input.Query("id")

	var syncer model.Syncer
	err := json.Unmarshal(c.Ctx.Input.RequestBody, &syncer)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}

	if !c.checkSyncerDatabase(&syncer) {
		return
	}

	if err = model.CheckSyncerEdition(&syncer, false); err != nil {
		c.ResponseError(err.Error())
		return
	}

	c.Data["json"] = WrapActionResponse(model.UpdateSyncer(id, &syncer, c.IsGlobalAdmin(), c.GetAcceptLanguage()))
	c.ServeJSON()
}

// AddSyncer
// @Title AddSyncer
// @Tag Syncer API
// @Description add syncer
// @Param   body    body   model.Syncer  true        "The details of the syncer"
// @Success 200 {object} controllers.Response The Response object
// @router /add-syncer [post]
func (c *ApiController) AddSyncer() {
	var syncer model.Syncer
	err := json.Unmarshal(c.Ctx.Input.RequestBody, &syncer)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}

	if !c.requireOrganizationPermission(syncer.Organization) {
		return
	}
	if !c.checkSyncerDatabase(&syncer) {
		return
	}

	if err = model.CheckSyncerEdition(&syncer, true); err != nil {
		c.ResponseError(err.Error())
		return
	}

	c.Data["json"] = WrapActionResponse(model.AddSyncer(&syncer))
	c.ServeJSON()
}

// DeleteSyncer
// @Title DeleteSyncer
// @Tag Syncer API
// @Description delete syncer
// @Param   body    body   model.Syncer  true        "The details of the syncer"
// @Success 200 {object} controllers.Response The Response object
// @router /delete-syncer [post]
func (c *ApiController) DeleteSyncer() {
	var syncer model.Syncer
	err := json.Unmarshal(c.Ctx.Input.RequestBody, &syncer)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}

	c.Data["json"] = WrapActionResponse(model.DeleteSyncer(&syncer))
	c.ServeJSON()
}

// RunSyncer
// @Title RunSyncer
// @Tag Syncer API
// @Description run syncer
// @Param   id           query  string  true        "The id (owner/name) of the syncer"
// @Param   organization query  string  false       "The organization of the syncer"
// @Success 200 {object} controllers.Response The Response object
// @router /run-syncer [post]
func (c *ApiController) RunSyncer() {
	id := c.Ctx.Input.Query("id")
	organization := c.Ctx.Input.Query("organization")

	var syncer *model.Syncer
	var err error

	isGlobalAdmin, _ := c.isGlobalAdmin()
	if isGlobalAdmin {
		syncer, err = model.GetSyncer(id)
	} else {
		syncer, err = model.GetSyncerByOrganization(id, organization)
	}
	if err != nil {
		c.ResponseError(err.Error())
		return
	}
	if syncer == nil {
		c.ResponseError(fmt.Sprintf(c.T("general:The syncer: %s does not exist"), id))
		return
	}

	err = model.RunSyncer(syncer)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}

	c.ResponseOk()
}

func (c *ApiController) TestSyncerDb() {
	var syncer model.Syncer
	err := json.Unmarshal(c.Ctx.Input.RequestBody, &syncer)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}

	if !c.checkSyncerDatabase(&syncer) {
		return
	}

	err = model.TestSyncer(syncer)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}

	c.ResponseOk()
}

func (c *ApiController) checkSyncerDatabase(syncer *model.Syncer) bool {
	err := model.CheckSyncerDatabaseTarget(syncer)
	if err != nil {
		c.ResponseError(err.Error())
		return false
	}

	if c.IsGlobalAdmin() {
		return true
	}

	if syncer.DatabaseType == "sqlite3" || syncer.DatabaseType == "sqlite" {
		c.ResponseError(c.T("auth:Unauthorized operation"))
		return false
	}

	err = model.CheckSyncerDatabaseHost(syncer)
	if err != nil {
		c.ResponseError(err.Error())
		return false
	}
	return true
}
