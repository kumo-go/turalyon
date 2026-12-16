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

	"github.com/beego/beego/v2/core/utils/pagination"
	"github.com/kumo-go/turalyon/libsite/model"
	"github.com/kumo-go/turalyon/libutil/stringutil"
)

// GetModels
// @Title GetModels
// @Tag Model API
// @Description get models
// @Param   owner     query    string  true        "The owner of models"
// @Success 200 {array} model.Model The Response object
// @router /get-models [get]
func (c *ApiController) GetModels() {
	owner := c.Ctx.Input.Query("owner")
	limit := c.Ctx.Input.Query("pageSize")
	page := c.Ctx.Input.Query("p")
	field := c.Ctx.Input.Query("field")
	value := c.Ctx.Input.Query("value")
	sortField := c.Ctx.Input.Query("sortField")
	sortOrder := c.Ctx.Input.Query("sortOrder")

	if limit == "" || page == "" {
		models, err := model.GetModels(owner)
		if err != nil {
			c.ResponseError(err.Error())
			return
		}

		c.ResponseOk(models)
	} else {
		limit := stringutil.ParseInt(limit)
		count, err := model.GetModelCount(owner, field, value)
		if err != nil {
			c.ResponseError(err.Error())
			return
		}

		paginator := pagination.NewPaginator(c.Ctx.Request, limit, count)
		models, err := model.GetPaginationModels(owner, paginator.Offset(), limit, field, value, sortField, sortOrder)
		if err != nil {
			c.ResponseError(err.Error())
			return
		}

		c.ResponseOk(models, paginator.Nums())
	}
}

// GetModel
// @Title GetModel
// @Tag Model API
// @Description get model
// @Param   id     query    string  true        "The id ( owner/name ) of the model"
// @Success 200 {object} model.Model The Response object
// @router /get-model [get]
func (c *ApiController) GetModel() {
	id := c.Ctx.Input.Query("id")

	model, err := model.GetModel(id)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}

	c.ResponseOk(model)
}

// UpdateModel
// @Title UpdateModel
// @Tag Model API
// @Description update model
// @Param   id     query    string  true        "The id ( owner/name ) of the model"
// @Param   body    body   model.Model  true        "The details of the model"
// @Success 200 {object} controllers.Response The Response object
// @router /update-model [post]
func (c *ApiController) UpdateModel() {
	id := c.Ctx.Input.Query("id")

	var m model.Model
	err := json.Unmarshal(c.Ctx.Input.RequestBody, &m)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}

	oldModel, err := model.GetModel(id)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}

	if err = model.CheckModelEdition(&m, oldModel); err != nil {
		c.ResponseError(err.Error())
		return
	}

	c.Data["json"] = wrapErrorResponse(model.UpdateModelWithCheck(id, &m))
	c.ServeJSON()
}

// AddModel
// @Title AddModel
// @Tag Model API
// @Description add model
// @Param   body    body   model.Model  true        "The details of the model"
// @Success 200 {object} controllers.Response The Response object
// @router /add-model [post]
func (c *ApiController) AddModel() {
	var m model.Model
	err := json.Unmarshal(c.Ctx.Input.RequestBody, &m)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}

	if err = model.CheckModelEdition(&m, nil); err != nil {
		c.ResponseError(err.Error())
		return
	}

	c.Data["json"] = WrapActionResponse(model.AddModelWithCheck(&m))
	c.ServeJSON()
}

// DeleteModel
// @Title DeleteModel
// @Tag Model API
// @Description delete model
// @Param   body    body   model.Model  true        "The details of the model"
// @Success 200 {object} controllers.Response The Response object
// @router /delete-model [post]
func (c *ApiController) DeleteModel() {
	var m model.Model
	err := json.Unmarshal(c.Ctx.Input.RequestBody, &m)
	if err != nil {
		c.ResponseError(err.Error())
		return
	}

	c.Data["json"] = WrapActionResponse(model.DeleteModel(&m))
	c.ServeJSON()
}
