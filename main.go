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

package main

import (
	"encoding/json"
	"fmt"

	"github.com/beego/beego/v2/core/logs"
	"github.com/beego/beego/v2/server/web"
	"github.com/kumo-go/turalyon/libsite/authz"
	"github.com/kumo-go/turalyon/libsite/conf"
	"github.com/kumo-go/turalyon/libsite/ldap"
	"github.com/kumo-go/turalyon/libsite/model"
	"github.com/kumo-go/turalyon/libsite/proxy"
	"github.com/kumo-go/turalyon/libsite/radius"
	"github.com/kumo-go/turalyon/libsite/routers"
	"github.com/kumo-go/turalyon/libsite/service"
	"github.com/kumo-go/turalyon/libsite/upgrade"
	"github.com/kumo-go/turalyon/libsite/util"
)

func main() {
	if util.RunAsService(runServer) {
		return
	}

	runServer()
}

func runServer() {
	if err := conf.LoadConfig("conf/app.toml"); err != nil {
		panic(err)
	}
	cfg := conf.GetSystemConfig()
	web.BConfig.AppName = cfg.AppName
	if cfg.RunMode != "" {
		web.BConfig.RunMode = cfg.RunMode
	}
	web.BConfig.CopyRequestBody = cfg.CopyRequestBody
	if cfg.HttpPort > 0 {
		web.BConfig.Listen.HTTPPort = cfg.HttpPort
	}

	upgrade.CheckPendingUpgrade()

	web.BConfig.WebConfig.Session.SessionOn = true
	web.BConfig.WebConfig.Session.SessionName = "turalyon_session_id"
	if redisConfig := conf.GetRedisConfig(); redisConfig == nil {
		web.BConfig.WebConfig.Session.SessionProvider = routers.GetLazySessionProvider("file")
		web.BConfig.WebConfig.Session.SessionProviderConfig = "./tmp"
	} else {
		provider, providerConfig := redisConfig.GetSessionProvider()
		web.BConfig.WebConfig.Session.SessionProvider = routers.GetLazySessionProvider(provider)
		web.BConfig.WebConfig.Session.SessionProviderConfig = providerConfig
	}
	sessionCookieLifeTime := conf.GetSystemConfig().GetSessionCookieLifeTime()
	web.BConfig.WebConfig.Session.SessionCookieLifeTime = sessionCookieLifeTime
	web.BConfig.WebConfig.Session.SessionGCMaxLifetime = int64(sessionCookieLifeTime)
	// web.BConfig.WebConfig.Session.SessionCookieSameSite = http.SameSiteNoneMode

	routers.InitAPI()
	model.InitFlag()
	model.InitAdapter()
	model.CreateTables()

	model.InitDb()
	model.InitSetting()

	// Handle export command
	if model.ShouldExportData() {
		exportPath := model.GetExportFilePath()
		err := model.DumpToFile(exportPath)
		if err != nil {
			panic(fmt.Sprintf("Error exporting data to %s: %v", exportPath, err))
		}
		fmt.Printf("Data exported successfully to %s\n", exportPath)
		return
	}

	model.InitDefaultStorageProvider()
	model.InitLogProviders()
	model.InitLdapAutoSynchronizer()
	proxy.InitHttpClient()
	authz.InitApi()
	model.InitUserManager()
	model.InitFromFile()
	model.InitCleanupTokens()
	model.InitCleanupRecords()
	model.InitCleanupDeviceAuthMap()
	model.InitCleanupCasTickets()
	model.InitSamlAssertionStore()
	model.InitExpirePermissions()
	model.InitUpdateSubscriptionStates()

	model.InitSiteMap()
	if len(model.SiteMap) != 0 {
		model.InitRuleMap()
		model.StartMonitorSitesLoop()
	}

	util.SafeGoroutine(func() { model.RunSyncUsersJob() })

	// web.DelStaticPath("/static")
	// web.SetStaticPath("/assets", "web/build/assets")

	web.BConfig.WebConfig.DirectoryIndex = true
	if web.BConfig.RunMode == "dev" {
		web.SetStaticPath("/swagger", routers.GetSwaggerFolder())
	}
	web.SetStaticPath("/files", "files")
	// https://studygolang.com/articles/2303
	web.InsertFilter(service.ForwardAuthPath, web.BeforeStatic, routers.ForwardAuthFilter)
	web.InsertFilter(service.ForwardAuthPath+"/*", web.BeforeStatic, routers.ForwardAuthFilter)
	web.InsertFilter("*", web.BeforeStatic, routers.RequestBodyFilter)
	web.InsertFilter("*", web.BeforeStatic, routers.ContentTypeFilter)
	web.InsertFilter("*", web.BeforeStatic, routers.UploadedFileFilter)
	web.InsertFilter("*", web.BeforeRouter, routers.SessionCookieFilter)
	web.InsertFilter("*", web.BeforeRouter, routers.StaticFilter)
	web.InsertFilter("*", web.BeforeRouter, routers.AutoSigninFilter)
	web.InsertFilter("*", web.BeforeRouter, routers.CorsFilter)
	web.InsertFilter("*", web.BeforeRouter, routers.TimeoutFilter)
	web.InsertFilter("*", web.BeforeRouter, routers.NotFoundApiFilter)
	web.InsertFilter("*", web.BeforeRouter, routers.ApiFilter)
	web.InsertFilter("*", web.BeforeRouter, routers.PrometheusFilter)
	web.InsertFilter("*", web.BeforeRouter, routers.RecordMessage)
	web.InsertFilter("*", web.BeforeRouter, routers.FieldValidationFilter)
	web.InsertFilter("*", web.AfterExec, routers.AfterRecordMessage, web.WithReturnOnOutput(false))

	logConfig := conf.GetSystemConfig().LogConfig
	logAdapter := logConfig.Adapter
	if logAdapter == "" {
		logAdapter = "file"
	}
	// The first SetLogger drops the default console adapter. Put the colored console back, then add the file adapter.
	logs.Reset()
	err := logs.SetLogger("console", "")
	if err != nil {
		panic(err)
	}
	if logAdapter != "console" {
		// beego's file adapter reads "maxdays", not the TOML key max_days.
		logConfigJSON, err := json.Marshal(map[string]interface{}{
			"filename": logConfig.Filename,
			"maxdays":  logConfig.MaxDays,
			"perm":     logConfig.Perm,
		})
		if err != nil {
			panic(err)
		}
		err = logs.SetLogger(logAdapter, string(logConfigJSON))
		if err != nil {
			panic(err)
		}
	}

	port := conf.GetSystemConfig().HttpPort
	if port <= 0 {
		port = 8000
	}
	// logs.SetLevel(logs.LevelInformational)
	logs.SetLogFuncCall(false)

	err = util.StopOldInstance(port)
	if err != nil {
		panic(err)
	}

	go ldap.StartLdapServer()
	go radius.StartRadiusServer()
	go model.ClearThroughputPerSecond()

	// Start webhook delivery worker
	model.StartWebhookDeliveryWorker()

	if len(model.SiteMap) != 0 {
		service.Start()
	}

	web.RunWithMiddleWares(fmt.Sprintf(":%v", port), routers.RequestPathMiddleware)
}
