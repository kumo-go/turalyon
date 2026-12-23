// Copyright (C) 2026 Kumo inc. and its affiliates. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package conf

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// config_test.toml is a checked-in file used ONLY to verify that the TOML
// decoding into SystemConfig is correct. Validator behavior is tested with
// manually constructed SystemConfig values below, so a change to the shipped
// file cannot influence validator test outcomes and vice versa.
const shippedConfigPath = "config_test.toml"

// resetConfForTest restores package-level state between tests.
func resetConfForTest() {
	if manager != nil {
		_ = manager.StopObserve()
	}
	reloadMu.Lock()
	manager = nil
	sysConfig = &SystemConfig{}
	reloadMu.Unlock()
	loadOnce = sync.Once{}
	registry.sys.pending = nil
}

func writeTempTOML(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config_test.toml")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("write temp toml: %v", err)
	}
	return p
}

func assertString(t *testing.T, name, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %q, want %q", name, got, want)
	}
}

func assertInt(t *testing.T, name string, got, want int) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %d, want %d", name, got, want)
	}
}

func assertBool(t *testing.T, name string, got, want bool) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %v, want %v", name, got, want)
	}
}

// ============================================================================
// Parse tests: file -> SystemConfig. Verify TOML decoding only.
// ============================================================================

// TestLoadShippedConfig verifies that config_test.toml decodes into every
// field of SystemConfig, including the nested database / quota / log blocks.
func TestLoadShippedConfig(t *testing.T) {
	resetConfForTest()
	if err := LoadConfig(shippedConfigPath); err != nil {
		t.Fatalf("LoadConfig(%s): %v", shippedConfigPath, err)
	}

	got := GetSystemConfig()

	// Flat [system] keys.
	assertString(t, "AppName", got.AppName, "turalyon")
	assertInt(t, "HttpPort", got.HttpPort, 8000)
	assertString(t, "RunMode", got.RunMode, "dev")
	assertBool(t, "CopyRequestBody", got.CopyRequestBody, true)
	assertString(t, "DriverName", got.DriverName, "mysql")
	assertString(t, "TableNamePrefix", got.TableNamePrefix, "")
	assertBool(t, "ShowSQL", got.ShowSQL, false)
	assertString(t, "RedisEndpoint", got.RedisEndpoint, "")
	assertString(t, "DefaultStorageProvider", got.DefaultStorageProvider, "")
	assertBool(t, "IsCloudIntranet", got.IsCloudIntranet, false)
	assertString(t, "AuthState", got.AuthState, "turalyon")
	assertString(t, "Socks5Proxy", got.Socks5Proxy, "127.0.0.1:10808")
	assertInt(t, "VerificationCodeTimeout", got.VerificationCodeTimeout, 10)
	assertInt(t, "InitScore", got.InitScore, 0)
	assertBool(t, "LogPostOnly", got.LogPostOnly, true)
	assertBool(t, "IsUsernameLowered", got.IsUsernameLowered, false)
	assertString(t, "Origin", got.Origin, "")
	assertString(t, "OriginFrontend", got.OriginFrontend, "")
	assertString(t, "StaticBaseURL", got.StaticBaseURL, "https://cdn.casbin.org")
	assertBool(t, "IsDemoMode", got.IsDemoMode, false)
	assertInt(t, "BatchSize", got.BatchSize, 100)
	assertBool(t, "ShowGithubCorner", got.ShowGithubCorner, false)
	assertString(t, "ForceLanguage", got.ForceLanguage, "")
	assertString(t, "DefaultLanguage", got.DefaultLanguage, "en")
	assertString(t, "DefaultApplication", got.DefaultApplication, "app-built-in")
	assertInt(t, "MaxItemsForFlatMenu", got.MaxItemsForFlatMenu, 7)
	assertBool(t, "EnableErrorMask", got.EnableErrorMask, false)
	assertBool(t, "EnableGzip", got.EnableGzip, true)
	assertString(t, "InactiveTimeoutMinutes", got.InactiveTimeoutMinutes, "")
	assertInt(t, "LDAPServerPort", got.LDAPServerPort, 389)
	assertString(t, "LDAPSCertID", got.LDAPSCertID, "")
	assertInt(t, "LDAPSServerPort", got.LDAPSServerPort, 636)
	assertInt(t, "RadiusServerPort", got.RadiusServerPort, 1812)
	assertString(t, "RadiusDefaultOrg", got.RadiusDefaultOrg, "built-in")
	assertString(t, "RadiusSecret", got.RadiusSecret, "secret")
	assertBool(t, "InitDataNewOnly", got.InitDataNewOnly, false)
	assertString(t, "InitDataFile", got.InitDataFile, "./init_data.json")
	assertString(t, "FrontendBaseDir", got.FrontendBaseDir, "../cc_0")

	// MySQL block.
	assertString(t, "MySQL.Host", got.MySQL.Host, "localhost")
	assertInt(t, "MySQL.Port", got.MySQL.Port, 3306)
	assertString(t, "MySQL.User", got.MySQL.User, "root")
	assertString(t, "MySQL.Pass", got.MySQL.Pass, "123456")
	assertString(t, "MySQL.DataBase", got.MySQL.DataBase, "turalyon")
	assertString(t, "MySQL.Params", got.MySQL.Params, "charset=utf8mb4&parseTime=True&loc=Local")
	assertString(t, "MySQL.SSLMode", got.MySQL.SSLMode, "")

	// PostgreSQL block.
	assertString(t, "Postgres.Host", got.Postgres.Host, "localhost")
	assertInt(t, "Postgres.Port", got.Postgres.Port, 5432)
	assertString(t, "Postgres.User", got.Postgres.User, "root")
	assertString(t, "Postgres.Pass", got.Postgres.Pass, "123456")
	assertString(t, "Postgres.DataBase", got.Postgres.DataBase, "turalyon")
	assertString(t, "Postgres.SSLMode", got.Postgres.SSLMode, "disable")
	assertString(t, "Postgres.Params", got.Postgres.Params, "")

	// SQLite block.
	assertString(t, "SQLite.Path", got.SQLite.Path, "./data/turalyon.db")
	assertString(t, "SQLite.Params", got.SQLite.Params, "")

	// Quota block.
	assertInt(t, "Quota.Organization", got.Quota.Organization, -1)
	assertInt(t, "Quota.User", got.Quota.User, -1)
	assertInt(t, "Quota.Application", got.Quota.Application, -1)
	assertInt(t, "Quota.Provider", got.Quota.Provider, -1)

	// Log config block.
	assertString(t, "LogConfig.Adapter", got.LogConfig.Adapter, "file")
	assertString(t, "LogConfig.Filename", got.LogConfig.Filename, "logs/turalyon.log")
	assertInt(t, "LogConfig.MaxDays", got.LogConfig.MaxDays, 99999)
	assertString(t, "LogConfig.Perm", got.LogConfig.Perm, "0770")
}

// TestLoadConfigSubtrees verifies Sub("system") / Sub("user") split correctly.
func TestLoadConfigSubtrees(t *testing.T) {
	resetConfForTest()
	if err := LoadConfig(shippedConfigPath); err != nil {
		t.Fatalf("LoadConfig(%s): %v", shippedConfigPath, err)
	}
	if GetSystemView() == nil {
		t.Fatal("system view is nil")
	}
	if GetUserView() == nil {
		t.Fatal("user view is nil")
	}
	// [user] has the examples commented out, so lookups return empty.
	assertString(t, "user.theme", GetUserView().GetStringOrDefault("theme", ""), "")
	assertString(t, "sys.app_name", GetSystemView().GetStringOrDefault("app_name", ""), "turalyon")
}

// TestLoadConfigMissingSystem verifies a file without [system] is rejected
// on the first load, and the decoded config stays at its previous value.
func TestLoadConfigMissingSystem(t *testing.T) {
	resetConfForTest()
	p := writeTempTOML(t, "[user]\ntheme = \"dark\"\n")
	if err := LoadConfig(p); err == nil {
		t.Fatal("expected error for missing [system] section, got nil")
	}
	if GetSystemConfig().AppName != "" {
		t.Fatalf("GetSystemConfig changed after failed load: %+v", GetSystemConfig())
	}
}

// TestLoadConfigMissingUser verifies a file without [user] loads successfully.
func TestLoadConfigMissingUser(t *testing.T) {
	resetConfForTest()
	p := writeTempTOML(t, "[system]\napp_name = \"x\"\n")
	if err := LoadConfig(p); err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if GetUserView() == nil {
		t.Fatal("user view is nil when [user] section is absent")
	}
	assertString(t, "AppName", GetSystemConfig().AppName, "x")
}

// TestReloadDropsRemovedField verifies a key removed from the TOML does not
// keep its previous value after reload. Uses a temp file so it is independent
// of the shipped config contents.
func TestReloadDropsRemovedField(t *testing.T) {
	resetConfForTest()
	p := writeTempTOML(t, `
[system]
app_name = "turalyon"
show_github_corner = true
`)
	if err := LoadConfig(p); err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	assertBool(t, "initial ShowGithubCorner", GetSystemConfig().ShowGithubCorner, true)

	if manager != nil {
		_ = manager.StopObserve()
	}
	if err := os.WriteFile(p, []byte(`
[system]
app_name = "turalyon"
`), 0o644); err != nil {
		t.Fatalf("overwrite toml: %v", err)
	}
	if st := GetManager().LoadLocalFile(p); !st.Ok() {
		t.Fatalf("reload: %v", st)
	}
	assertBool(t, "ShowGithubCorner after removal", GetSystemConfig().ShowGithubCorner, false)
}

// TestBindEnvOverridesFile verifies a legacy camelCase environment variable
// overrides the TOML value on the first load.
func TestBindEnvOverridesFile(t *testing.T) {
	resetConfForTest()
	t.Setenv("driverName", "sqlite")
	if err := LoadConfig(shippedConfigPath); err != nil {
		t.Fatalf("LoadConfig(%s): %v", shippedConfigPath, err)
	}
	assertString(t, "DriverName", GetSystemConfig().DriverName, "sqlite")
}

// TestFileEnvOverridesFile verifies a NAME_FILE environment variable reads
// the file content and overrides the TOML value.
func TestFileEnvOverridesFile(t *testing.T) {
	resetConfForTest()
	secret := filepath.Join(t.TempDir(), "driver")
	if err := os.WriteFile(secret, []byte("sqlite\n"), 0o644); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	t.Setenv("driverName_FILE", secret)
	if err := LoadConfig(shippedConfigPath); err != nil {
		t.Fatalf("LoadConfig(%s): %v", shippedConfigPath, err)
	}
	assertString(t, "DriverName", GetSystemConfig().DriverName, "sqlite")
}

// ============================================================================
// Validator tests: construct SystemConfig manually, never read from a file.
// ============================================================================

// validMySQLConfig returns a SystemConfig with a valid mysql block, valid
// driver_name, and a http_port. Tests clone it and mutate one field at a time.
func validMySQLConfig() *SystemConfig {
	return &SystemConfig{
		HttpPort:   8000,
		DriverName: "mysql",
		MySQL: RemoteDataBase{
			Host:     "localhost",
			Port:     3306,
			User:     "root",
			Pass:     "123456",
			DataBase: "turalyon",
		},
	}
}

func validPostgresConfig() *SystemConfig {
	return &SystemConfig{
		HttpPort:   8000,
		DriverName: "postgres",
		Postgres: RemoteDataBase{
			Host:     "localhost",
			Port:     5432,
			User:     "root",
			Pass:     "123456",
			DataBase: "turalyon",
		},
	}
}

func validSQLiteConfig() *SystemConfig {
	return &SystemConfig{
		HttpPort:   8000,
		DriverName: "sqlite",
		SQLite: LocalDataBase{
			Path: "./data/turalyon.db",
		},
	}
}

func TestValidatorValidateLoadingAcceptsEachDriver(t *testing.T) {
	cases := []struct {
		name string
		cfg  *SystemConfig
	}{
		{"mysql", validMySQLConfig()},
		{"postgres", validPostgresConfig()},
		{"sqlite", validSQLiteConfig()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := NewSystemDefaultValidator()
			if err := v.ValidateLoading(tc.cfg); err != nil {
				t.Fatalf("ValidateLoading(%s): %v", tc.name, err)
			}
		})
	}
}

func TestValidatorValidateLoadingNoValidDB(t *testing.T) {
	v := NewSystemDefaultValidator()
	cfg := &SystemConfig{HttpPort: 8000, DriverName: "mysql"}
	if err := v.ValidateLoading(cfg); err == nil {
		t.Fatal("expected error when no database block is valid, got nil")
	}
}

func TestValidatorValidateLoadingMultipleValidDB(t *testing.T) {
	v := NewSystemDefaultValidator()
	cfg := validMySQLConfig()
	cfg.Postgres = validPostgresConfig().Postgres
	if err := v.ValidateLoading(cfg); err == nil {
		t.Fatal("expected error when both mysql and postgres are valid, got nil")
	}
}

func TestValidatorValidateLoadingDriverMismatch(t *testing.T) {
	v := NewSystemDefaultValidator()
	cfg := validMySQLConfig()
	cfg.DriverName = "postgres"
	if err := v.ValidateLoading(cfg); err == nil {
		t.Fatal("expected error when driver_name does not match the only valid block, got nil")
	}
}

func TestValidatorValidateLoadingRemoteMissingFields(t *testing.T) {
	mutations := []struct {
		name string
		fn   func(*RemoteDataBase)
	}{
		{"host empty", func(d *RemoteDataBase) { d.Host = "" }},
		{"port zero", func(d *RemoteDataBase) { d.Port = 0 }},
		{"port negative", func(d *RemoteDataBase) { d.Port = -1 }},
		{"user empty", func(d *RemoteDataBase) { d.User = "" }},
		{"passwd empty", func(d *RemoteDataBase) { d.Pass = "" }},
		{"database empty", func(d *RemoteDataBase) { d.DataBase = "" }},
	}
	for _, m := range mutations {
		t.Run(m.name, func(t *testing.T) {
			v := NewSystemDefaultValidator()
			cfg := validMySQLConfig()
			m.fn(&cfg.MySQL)
			if err := v.ValidateLoading(cfg); err == nil {
				t.Fatalf("expected error for %s, got nil", m.name)
			}
		})
	}
}

func TestValidatorValidateLoadingSQLiteMissingPath(t *testing.T) {
	v := NewSystemDefaultValidator()
	cfg := validSQLiteConfig()
	cfg.SQLite.Path = ""
	if err := v.ValidateLoading(cfg); err == nil {
		t.Fatal("expected error for empty sqlite path, got nil")
	}
}

func TestValidatorValidateLoadingNilConfig(t *testing.T) {
	v := NewSystemDefaultValidator()
	if err := v.ValidateLoading(nil); err == nil {
		t.Fatal("expected error for nil SystemConfig, got nil")
	}
}

func TestValidatorValidateChangedPortSame(t *testing.T) {
	v := NewSystemDefaultValidator()
	cfg := validMySQLConfig()
	if err := v.ValidateLoading(cfg); err != nil {
		t.Fatalf("ValidateLoading: %v", err)
	}
	cfg2 := validMySQLConfig()
	cfg2.HttpPort = cfg.HttpPort
	if err := v.ValidateChanged(cfg2); err != nil {
		t.Fatalf("ValidateChanged same port: %v", err)
	}
}

func TestValidatorValidateChangedPortChangeRejected(t *testing.T) {
	v := NewSystemDefaultValidator()
	cfg := validMySQLConfig()
	if err := v.ValidateLoading(cfg); err != nil {
		t.Fatalf("ValidateLoading: %v", err)
	}
	cfg2 := validMySQLConfig()
	cfg2.HttpPort = 9000
	err := v.ValidateChanged(cfg2)
	if err == nil {
		t.Fatal("expected error when http_port changes, got nil")
	}
	if !strings.Contains(err.Error(), "http_port") {
		t.Errorf("error should mention http_port, got: %v", err)
	}
}

func TestValidatorValidateChangedDBInvalid(t *testing.T) {
	v := NewSystemDefaultValidator()
	if err := v.ValidateLoading(validMySQLConfig()); err != nil {
		t.Fatalf("ValidateLoading: %v", err)
	}
	cfg := validMySQLConfig()
	cfg.MySQL.Host = ""
	if err := v.ValidateChanged(cfg); err == nil {
		t.Fatal("expected error when DB config becomes invalid on reload, got nil")
	}
}

func TestValidatorValidateChangedNilConfig(t *testing.T) {
	v := NewSystemDefaultValidator()
	if err := v.ValidateLoading(validMySQLConfig()); err != nil {
		t.Fatalf("ValidateLoading: %v", err)
	}
	if err := v.ValidateChanged(nil); err == nil {
		t.Fatal("expected error for nil SystemConfig, got nil")
	}
}

// TestValidatorLoadingFailureDoesNotRecordPort verifies that a failed
// ValidateLoading does not lock in the http_port, so a subsequent successful
// ValidateChanged with a different port is accepted.
func TestValidatorLoadingFailureDoesNotRecordPort(t *testing.T) {
	v := NewSystemDefaultValidator()

	bad := validMySQLConfig()
	bad.DriverName = "postgres" // mismatch
	if err := v.ValidateLoading(bad); err == nil {
		t.Fatal("expected ValidateLoading to fail, got nil")
	}

	good := validMySQLConfig()
	good.HttpPort = 9000
	if err := v.ValidateChanged(good); err != nil {
		t.Fatalf("ValidateChanged after failed loading: %v", err)
	}
}
