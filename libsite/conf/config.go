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
	"fmt"
	"sync"

	"github.com/fsnotify/fsnotify"
	"github.com/spf13/viper"

	"github.com/casdoor/casdoor/libsite/module"
)

var (
	// Decoded [system] section. Replaced on reload; read via GetSystemConfig.
	sysConfig = &SystemConfig{}

	// Top-level viper holding the whole TOML file.
	configViper = viper.New()

	// Subtree views of [system] and [user]. Sub() returns a snapshot, so
	// they are refreshed on every reload.
	sysViper  *viper.Viper
	userViper *viper.Viper

	// reloadMu guards config reads and writes.
	reloadMu sync.RWMutex

	// moduleMu serialises module callbacks so OnConfigLoaded / OnConfigChanged
	// never overlap and every module sees a consistent config.
	moduleMu sync.Mutex
)

// Quota holds per-entity resource limits. -1 means unlimited.
// Maps to [system.quota].
type Quota struct {
	Organization int `mapstructure:"organization" json:"organization"`
	User         int `mapstructure:"user" json:"user"`
	Application  int `mapstructure:"application" json:"application"`
	Provider     int `mapstructure:"provider" json:"provider"`
}

// RemoteDataBase holds a network database connection.
// Used by both [system.mysql] and [system.postgres].
// SSLMode is only meaningful for postgres; MySQL ignores it.
type RemoteDataBase struct {
	Host     string `mapstructure:"host" json:"host"`
	Port     int    `mapstructure:"port" json:"port"`
	User     string `mapstructure:"user" json:"user"`
	Pass     string `mapstructure:"passwd" json:"passwd"`
	DataBase string `mapstructure:"database" json:"database"`
	SSLMode  string `mapstructure:"sslmode" json:"sslmode"`
	Params   string `mapstructure:"params" json:"params"`
	// Driver is not present in the TOML blocks today; the active driver is
	// selected by [system].driver_name. Kept here for future per-block use.
	Driver string `mapstructure:"driver" json:"driver"`
}

// LocalDataBase holds an embedded database connection.
// Maps to [system.sqlite].
type LocalDataBase struct {
	Path   string `mapstructure:"path" json:"path"`
	Params string `mapstructure:"params" json:"params"`
}

// LogConfig maps to [system.log_config].
type LogConfig struct {
	Adapter  string `mapstructure:"adapter" json:"adapter"`
	Filename string `mapstructure:"filename" json:"filename"`
	MaxDays  int    `mapstructure:"max_days" json:"max_days"`
	Perm     string `mapstructure:"perm" json:"perm"`
}

// SystemConfig mirrors the whole [system] section.
type SystemConfig struct {
	// Basic application settings.
	AppName         string `mapstructure:"app_name" json:"app_name"`
	HttpPort        int    `mapstructure:"http_port" json:"http_port"`
	RunMode         string `mapstructure:"run_mode" json:"run_mode"`
	CopyRequestBody bool   `mapstructure:"copy_request_body" json:"copy_request_body"`

	// Database selection and ORM behavior.
	DriverName      string `mapstructure:"driver_name" json:"driver_name"`
	TableNamePrefix string `mapstructure:"table_name_prefix" json:"table_name_prefix"`
	ShowSQL         bool   `mapstructure:"show_sql" json:"show_sql"`

	// Cache and storage.
	RedisEndpoint          string `mapstructure:"redis_endpoint" json:"redis_endpoint"`
	DefaultStorageProvider string `mapstructure:"default_storage_provider" json:"default_storage_provider"`
	IsCloudIntranet        bool   `mapstructure:"is_cloud_intranet" json:"is_cloud_intranet"`

	// Auth and security.
	AuthState               string `mapstructure:"auth_state" json:"auth_state"`
	Socks5Proxy             string `mapstructure:"socks5_proxy" json:"socks5_proxy"`
	VerificationCodeTimeout int    `mapstructure:"verification_code_timeout" json:"verification_code_timeout"`
	InitScore               int    `mapstructure:"init_score" json:"init_score"`
	LogPostOnly             bool   `mapstructure:"log_post_only" json:"log_post_only"`
	IsUsernameLowered       bool   `mapstructure:"is_username_lowered" json:"is_username_lowered"`

	// CORS and frontend.
	Origin           string `mapstructure:"origin" json:"origin"`
	OriginFrontend   string `mapstructure:"origin_frontend" json:"origin_frontend"`
	StaticBaseURL    string `mapstructure:"static_base_url" json:"static_base_url"`
	ShowGithubCorner bool   `mapstructure:"show_github_corner" json:"show_github_corner"`

	// Demo, batch and language.
	IsDemoMode          bool   `mapstructure:"is_demo_mode" json:"is_demo_mode"`
	BatchSize           int    `mapstructure:"batch_size" json:"batch_size"`
	ForceLanguage       string `mapstructure:"force_language" json:"force_language"`
	DefaultLanguage     string `mapstructure:"default_language" json:"default_language"`
	DefaultApplication  string `mapstructure:"default_application" json:"default_application"`
	MaxItemsForFlatMenu int    `mapstructure:"max_items_for_flat_menu" json:"max_items_for_flat_menu"`

	// Error handling and HTTP.
	EnableErrorMask bool `mapstructure:"enable_error_mask" json:"enable_error_mask"`
	EnableGzip      bool `mapstructure:"enable_gzip" json:"enable_gzip"`

	// Session timeout in minutes. Kept as string because the config allows an
	// empty value meaning "no timeout".
	InactiveTimeoutMinutes string `mapstructure:"inactive_timeout_minutes" json:"inactive_timeout_minutes"`

	// LDAP / LDAPS.
	LDAPServerPort  int    `mapstructure:"ldap_server_port" json:"ldap_server_port"`
	LDAPSCertID     string `mapstructure:"ldaps_cert_id" json:"ldaps_cert_id"`
	LDAPSServerPort int    `mapstructure:"ldaps_server_port" json:"ldaps_server_port"`

	// RADIUS.
	RadiusServerPort int    `mapstructure:"radius_server_port" json:"radius_server_port"`
	RadiusDefaultOrg string `mapstructure:"radius_default_organization" json:"radius_default_organization"`
	RadiusSecret     string `mapstructure:"radius_secret" json:"radius_secret"`

	// Initial data seeding.
	InitDataNewOnly bool   `mapstructure:"init_data_new_only" json:"init_data_new_only"`
	InitDataFile    string `mapstructure:"init_data_file" json:"init_data_file"`

	// Frontend asset directory.
	FrontendBaseDir string `mapstructure:"frontend_base_dir" json:"frontend_base_dir"`

	// Nested sub-tables.
	MySQL     RemoteDataBase `mapstructure:"mysql" json:"mysql"`
	Postgres  RemoteDataBase `mapstructure:"postgres" json:"postgres"`
	SQLite    LocalDataBase  `mapstructure:"sqlite" json:"sqlite"`
	Quota     Quota          `mapstructure:"quota" json:"quota"`
	LogConfig LogConfig      `mapstructure:"log_config" json:"log_config"`
}

// LoadConfig reads path, decodes [system] into sysConfig, splits the
// [system] and [user] subtrees, dispatches OnConfigLoaded to every module
// in dependency order, and starts watching for file changes.
//
// Module callbacks run without reloadMu held so modules may safely call
// GetSystemConfig / GetSysViper / GetUserViper from their handlers.
func LoadConfig(path string) error {
	reloadMu.Lock()
	configViper.SetConfigFile(path)
	configViper.SetConfigType("toml")
	if err := configViper.ReadInConfig(); err != nil {
		reloadMu.Unlock()
		return fmt.Errorf("read config %q: %w", path, err)
	}
	if err := applyConfigLocked(); err != nil {
		reloadMu.Unlock()
		return err
	}
	reloadMu.Unlock()

	if err := onConfig(); err != nil {
		return err
	}

	configViper.OnConfigChange(func(e fsnotify.Event) {
		if err := reload(); err != nil {
			fmt.Printf("config reload failed: %v\n", err)
		}
	})
	configViper.WatchConfig()
	return nil
}

// onConfig dispatches OnConfigLoaded to every registered module in
// dependency order. Serialised by moduleMu.
func onConfig() error {
	moduleMu.Lock()
	defer moduleMu.Unlock()

	mods, err := module.RegisteredModules()
	if err != nil {
		return fmt.Errorf("resolve module order: %w", err)
	}
	for _, m := range mods {
		if err := m.OnConfigLoaded(configViper); err != nil {
			return fmt.Errorf("module %q OnConfigLoaded: %w", m.Name(), err)
		}
	}
	return nil
}

// reload re-reads the file, rebuilds the decoded [system] config, and
// dispatches OnConfigChanged to every registered module in dependency order.
func reload() error {
	reloadMu.Lock()
	if err := configViper.ReadInConfig(); err != nil {
		reloadMu.Unlock()
		return fmt.Errorf("re-read config: %w", err)
	}
	if err := applyConfigLocked(); err != nil {
		reloadMu.Unlock()
		return err
	}
	reloadMu.Unlock()

	moduleMu.Lock()
	defer moduleMu.Unlock()

	mods, err := module.RegisteredModules()
	if err != nil {
		return fmt.Errorf("resolve module order: %w", err)
	}
	for _, m := range mods {
		if err := m.OnConfigChanged(configViper); err != nil {
			return fmt.Errorf("module %q OnConfigChanged: %w", m.Name(), err)
		}
	}
	return nil
}

// applyConfigLocked refreshes the subtree views and re-decodes sysConfig.
// Caller must hold reloadMu. Decodes into a fresh struct and swaps it in,
// so a field removed from the TOML does not keep its stale value.
func applyConfigLocked() error {
	sys := configViper.Sub("system")
	if sys == nil {
		return fmt.Errorf("missing [system] section")
	}
	user := configViper.Sub("user")
	if user == nil {
		// An empty [user] section is valid; a missing one does not fail the load.
		user = viper.New()
	}

	sysViper = sys
	userViper = user

	fresh := &SystemConfig{}
	if err := sys.Unmarshal(fresh); err != nil {
		return fmt.Errorf("unmarshal [system]: %w", err)
	}
	sysConfig = fresh
	return nil
}

// GetSystemConfig returns the current decoded [system] section.
// The returned pointer is read-only.
func GetSystemConfig() *SystemConfig {
	reloadMu.RLock()
	defer reloadMu.RUnlock()
	return sysConfig
}

// GetSysViper returns the current [system] subtree for dynamic lookups
// not covered by SystemConfig.
func GetSysViper() *viper.Viper {
	reloadMu.RLock()
	defer reloadMu.RUnlock()
	return sysViper
}

// GetUserViper returns the current [user] subtree. Its schema is dynamic;
// read fields with GetString / GetInt / AllSettings.
func GetUserViper() *viper.Viper {
	reloadMu.RLock()
	defer reloadMu.RUnlock()
	return userViper
}

// GetConfigViper returns the top-level viper.
func GetConfigViper() *viper.Viper {
	return configViper
}
