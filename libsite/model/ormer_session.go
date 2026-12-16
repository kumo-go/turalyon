// Copyright 2023 The Casdoor Authors. All Rights Reserved.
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

package model

import (
	"fmt"

	"github.com/kumo-go/turalyon/libsite/conf"
	"github.com/kumo-go/turalyon/libutil/stringutil"
	"github.com/xorm-io/xorm"
)

// quoteColumn quotes a column name with the current database dialect. It is needed
// for reserved words like "user": left unquoted, PostgreSQL resolves them to the
// session user instead of the table column, so the condition silently matches nothing.
func quoteColumn(name string) string {
	return ormer.Engine.Quote(name)
}

func GetSession(owner string, offset, limit int, field, value, sortField, sortOrder string) *xorm.Session {
	session := ormer.Engine.Prepare()
	if offset != -1 && limit != -1 {
		session.Limit(limit, offset)
	}
	if owner != "" {
		session = session.And("owner=?", owner)
	}
	if field != "" && value != "" {
		if stringutil.FilterField(field) {
			session = session.And(fmt.Sprintf("%s like ?", stringutil.CamelToSnakeCase(field)), fmt.Sprintf("%%%s%%", value))
		}
	}
	if sortField == "" || sortOrder == "" || !stringutil.FilterField(sortField) {
		sortField = "created_time"
	}
	if sortOrder == "ascend" {
		session = session.Asc(stringutil.CamelToSnakeCase(sortField))
	} else {
		session = session.Desc(stringutil.CamelToSnakeCase(sortField))
	}
	return session
}

// getSessionForUserAlias is the alias GetSessionForUser gives the user table, a page of users is read through a self join
func getSessionForUserAlias(offset int) string {
	if offset == -1 {
		return ""
	}
	return "a"
}

func GetSessionForUser(owner string, offset, limit int, field, value, sortField, sortOrder string) *xorm.Session {
	session := ormer.Engine.Prepare()
	if offset != -1 && limit != -1 {
		session.Limit(limit, offset)
	}
	if owner != "" {
		if offset == -1 {
			session = session.And("owner=?", owner)
		} else {
			session = session.And("a.owner=?", owner)
		}
	}
	if field != "" && value != "" {
		if stringutil.FilterField(field) {
			if offset != -1 {
				field = fmt.Sprintf("a.%s", field)
			}
			session = session.And(fmt.Sprintf("%s like ?", stringutil.CamelToSnakeCase(field)), fmt.Sprintf("%%%s%%", value))
		}
	}
	if sortField == "" || sortOrder == "" || !stringutil.FilterField(sortField) {
		sortField = "created_time"
	}

	tableNamePrefix := conf.GetSystemConfig().TableNamePrefix
	tableName := tableNamePrefix + "user"
	if offset == -1 {
		if sortOrder == "ascend" {
			session = session.Asc(stringutil.CamelToSnakeCase(sortField))
		} else {
			session = session.Desc(stringutil.CamelToSnakeCase(sortField))
		}
	} else {
		if sortOrder == "ascend" {
			session = session.Alias("a").
				Join("INNER", []string{tableName, "b"}, "a.owner = b.owner and a.name = b.name").
				Select("b.*").
				Asc("a." + stringutil.CamelToSnakeCase(sortField))
		} else {
			session = session.Alias("a").
				Join("INNER", []string{tableName, "b"}, "a.owner = b.owner and a.name = b.name").
				Select("b.*").
				Desc("a." + stringutil.CamelToSnakeCase(sortField))
		}
	}

	return session
}
