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

package conf

import (
	_ "embed"
	"fmt"
	"os"
	"runtime"
	"strings"
)

//go:embed waf.conf
var WafConf string

func GetAcceptLanguage(acceptLanguage string) string {
	if len(acceptLanguage) > 2 {
		acceptLanguage = acceptLanguage[0:2]
	}
	return GetLanguage(acceptLanguage)
}

func GetLanguage(language string) string {
	if language == "" || language == "*" {
		return "en"
	}

	if len(language) != 2 || language == "nu" {
		return "en"
	} else {
		return language
	}
}

func IsDemoMode() bool {
	return GetSystemConfig().IsDemoMode
}

func IsDemoDatabase() bool {
	return GetSystemConfig().MySQL.DataBase == "turalyon_demo"
}

// GetBasePath returns the path prefix Turalyon is served under behind a reverse proxy, like "/turalyon", or "" at the root
// ReplaceDataSourceNameByDocker rewrites localhost in a DSN when the process runs in Docker.
func ReplaceDataSourceNameByDocker(dataSourceName string) string {
	if os.Getenv("RUNNING_IN_DOCKER") != "true" {
		return dataSourceName
	}
	// https://stackoverflow.com/questions/48546124/what-is-linux-equivalent-of-host-docker-internal
	if runtime.GOOS == "linux" {
		return strings.ReplaceAll(dataSourceName, "localhost", "172.17.0.1")
	}
	return strings.ReplaceAll(dataSourceName, "localhost", "host.docker.internal")
}

// OwnDataSource returns the driver, the DSN and the database name for the active [system] database block.
// The MySQL DSN omits the database name so callers that append it (xorm's Ormer) keep the old split.
// Postgres and SQLite DSNs are complete. An unsupported driver returns an empty DSN.
func (c *SystemConfig) OwnDataSource() (driver string, dataSourceName string, dbName string) {
	driver = c.DriverName
	switch driver {
	case "mysql":
		db := c.MySQL
		dataSourceName = fmt.Sprintf("%s:%s@tcp(%s:%d)/", db.User, db.Pass, db.Host, db.Port)
		if db.Params != "" {
			dataSourceName += "?" + strings.TrimPrefix(db.Params, "?")
		}
		dbName = db.DataBase
	case "postgres":
		db := c.Postgres
		sslmode := db.SSLMode
		if sslmode == "" {
			sslmode = "disable"
		}
		dataSourceName = fmt.Sprintf("user=%s password=%s host=%s port=%d sslmode=%s dbname=%s", db.User, db.Pass, db.Host, db.Port, sslmode, db.DataBase)
		if db.Params != "" {
			dataSourceName += " " + db.Params
		}
		dbName = db.DataBase
	case "sqlite", "sqlite3":
		driver = "sqlite"
		dataSourceName = "file:" + c.SQLite.Path
		if c.SQLite.Params != "" {
			dataSourceName += "?" + strings.TrimPrefix(c.SQLite.Params, "?")
		}
	default:
		return driver, "", ""
	}
	return driver, ReplaceDataSourceNameByDocker(dataSourceName), dbName
}

func GetBasePath() string {
	res := strings.Trim(strings.TrimSpace(GetSystemConfig().BasePath), "/")
	if res == "" {
		return ""
	}
	return "/" + res
}
