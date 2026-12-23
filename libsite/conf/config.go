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
	"os"
	"strings"
	"sync"

	"github.com/kumo-go/kconfig"
	"github.com/kumo-go/kconfig/identity"
	"github.com/kumo-go/status"
	"github.com/mitchellh/mapstructure"
)

var (
	// Decoded [system] section. Replaced on reload; read via GetSystemConfig.
	sysConfig = &SystemConfig{}

	// manager is the kconfig Manager for conf/app.toml. Set after a successful load.
	manager *kconfig.Manager

	// loadOnce makes LoadConfig idempotent for tests that call InitConfig repeatedly.
	loadOnce sync.Once

	// reloadMu guards sysConfig reads and writes.
	reloadMu sync.RWMutex

	// registry holds the sysConfig trigger.
	registry = &triggerRegistry{sys: &sysConfigTrigger{}}

	// emptyUserView is returned when the [user] section is absent.
	emptyUserView = kconfig.NewEngineConfig("user").View()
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

	// Session cookie lifetime in seconds, 0 means the default of 30 days.
	SessionCookieLifeTime int `mapstructure:"session_cookie_life_time" json:"session_cookie_life_time"`

	// LDAP / LDAPS.
	LDAPServerPort  int    `mapstructure:"ldap_server_port" json:"ldap_server_port"`
	LDAPSCertID     string `mapstructure:"ldaps_cert_id" json:"ldaps_cert_id"`
	LDAPSServerPort int    `mapstructure:"ldaps_server_port" json:"ldaps_server_port"`

	// RADIUS.
	RadiusServerPort int    `mapstructure:"radius_server_port" json:"radius_server_port"`
	RadiusDefaultOrg string `mapstructure:"radius_default_organization" json:"radius_default_organization"`
	RadiusSecret     string `mapstructure:"radius_secret" json:"radius_secret"`

	// Initial data seeding.
	InitDataNewOnly      bool   `mapstructure:"init_data_new_only" json:"init_data_new_only"`
	InitDataFile         string `mapstructure:"init_data_file" json:"init_data_file"`
	InitDataMerge        bool   `mapstructure:"init_data_merge" json:"init_data_merge"`
	InitDataWatch        bool   `mapstructure:"init_data_watch" json:"init_data_watch"`
	InitDataWatchMinutes int64  `mapstructure:"init_data_watch_interval_minutes" json:"init_data_watch_interval_minutes"`
	InitAdminPassword    string `mapstructure:"init_admin_password" json:"init_admin_password"`

	// Frontend asset directory.
	FrontendBaseDir string `mapstructure:"frontend_base_dir" json:"frontend_base_dir"`
	FrontendCdnUrl  string `mapstructure:"frontend_cdn_url" json:"frontend_cdn_url"`

	// Custom (legacy) config keys: still consumed at runtime.
	BasePath           string `mapstructure:"base_path" json:"base_path"`
	IpDbFile           string `mapstructure:"ip_db_file" json:"ip_db_file"`
	TrustedProxies     string `mapstructure:"trusted_proxies" json:"trusted_proxies"`
	WebAuthnRpId       string `mapstructure:"webauthn_rp_id" json:"webauthn_rp_id"`
	WebAuthnRpOrigins  string `mapstructure:"webauthn_rp_origins" json:"webauthn_rp_origins"`
	FormCssAllowedUrls string `mapstructure:"form_css_allowed_urls" json:"form_css_allowed_urls"`
	AcmeEmail          string `mapstructure:"acme_email" json:"acme_email"`
	AcmePrivateKey     string `mapstructure:"acme_private_key" json:"acme_private_key"`

	// Marketplace, license and edition.
	MarketplaceUrl               string `mapstructure:"marketplace_url" json:"marketplace_url"`
	MarketplaceServerUrl         string `mapstructure:"marketplace_server_url" json:"marketplace_server_url"`
	LicenseServer                string `mapstructure:"license_server" json:"license_server"`
	License                      string `mapstructure:"license" json:"license"`
	ReleaseDownloadUrl           string `mapstructure:"release_download_url" json:"release_download_url"`
	DisableVersionCheck          bool   `mapstructure:"disable_version_check" json:"disable_version_check"`
	DisableUpgrade               bool   `mapstructure:"disable_upgrade" json:"disable_upgrade"`
	AllowVendorUpgrade           bool   `mapstructure:"allow_vendor_upgrade" json:"allow_vendor_upgrade"`
	ThemeShowcase                bool   `mapstructure:"theme_showcase" json:"theme_showcase"`
	EditionDemoUrls              string `mapstructure:"edition_demo_urls" json:"edition_demo_urls"`
	UntrustedContentTaintMinutes int64  `mapstructure:"untrusted_content_taint_minutes" json:"untrusted_content_taint_minutes"`
	McpGatewayAllowIntranet      bool   `mapstructure:"mcp_gateway_allow_intranet" json:"mcp_gateway_allow_intranet"`
	SsfAllowIntranet             bool   `mapstructure:"ssf_allow_intranet" json:"ssf_allow_intranet"`
	EnableErrorMask2             bool   `mapstructure:"enable_error_mask2" json:"enable_error_mask2"`
	GatewayHTTPPort              int    `mapstructure:"gateway_http_port" json:"gateway_http_port"`
	GatewayHTTPSPort             int    `mapstructure:"gateway_https_port" json:"gateway_https_port"`

	// Nested sub-tables.
	MySQL     RemoteDataBase `mapstructure:"mysql" json:"mysql"`
	Postgres  RemoteDataBase `mapstructure:"postgres" json:"postgres"`
	SQLite    LocalDataBase  `mapstructure:"sqlite" json:"sqlite"`
	Quota     Quota          `mapstructure:"quota" json:"quota"`
	LogConfig LogConfig      `mapstructure:"log_config" json:"log_config"`
}

// GetSessionCookieLifeTime returns the session cookie lifetime in seconds.
// 0 means the default of 30 days.
func (c *SystemConfig) GetSessionCookieLifeTime() int {
	if c.SessionCookieLifeTime > 0 {
		return c.SessionCookieLifeTime
	}
	return 3600 * 24 * 30
}

// GetVerificationCodeTimeout returns the verification code timeout in minutes.
// Invalid or missing values fall back to 10 minutes.
func (c *SystemConfig) GetVerificationCodeTimeout() int64 {
	if c.VerificationCodeTimeout <= 0 {
		return 10
	}
	return int64(c.VerificationCodeTimeout)
}

// GetBatchSize returns the batch size for bulk operations, 100 by default.
func (c *SystemConfig) GetBatchSize() int {
	if c.BatchSize <= 0 {
		return 100
	}
	return c.BatchSize
}

// LoadConfig reads path, decodes [system] into sysConfig, and starts watching
// for file changes. The first call wins; later calls return the first result.
func LoadConfig(path string) error {
	var err error
	loadOnce.Do(func() { err = loadConfig(path) })
	return err
}

func loadConfig(path string) error {
	m := kconfig.NewManager("turalyon", "turalyon-online")
	// Register triggers before LoadLocalFile so the first load also runs
	// ChangeValidate then Apply.
	m.ConfigRegistry = registry

	if st := m.LoadStringBackground("\n", identity.TomlType); !st.Ok() {
		return fmt.Errorf("init background: %v", st)
	}
	bg, st := m.BackgroundWriter()
	if !st.Ok() {
		return fmt.Errorf("background writer: %v", st)
	}
	for legacy, key := range envKeyMap {
		if st := bg.BindEnv("system."+key, legacy); !st.Ok() {
			return fmt.Errorf("bind env %s: %v", legacy, st)
		}
	}

	if st := m.LoadLocalFile(path); !st.Ok() {
		return fmt.Errorf("read config %q: %v", path, st)
	}
	manager = m

	if st := m.StartObserve(); !st.Ok() {
		fmt.Printf("config hot-reload disabled: %v\n", st)
	}
	return nil
}

type triggerRegistry struct {
	sys *sysConfigTrigger
}

func (r *triggerRegistry) ConfigTriggers() []kconfig.ConfigTrigger {
	return []kconfig.ConfigTrigger{r.sys}
}

// sysConfigTrigger decodes [system] into SystemConfig.
type sysConfigTrigger struct {
	pending *SystemConfig
}

func (t *sysConfigTrigger) Prefix() string { return "system" }

// ChangeValidate decodes and stashes pending. It does not replace sysConfig.
func (t *sysConfigTrigger) ChangeValidate(online, load *kconfig.ConfigView) status.Status {
	fresh, err := decodeSystemConfig(load)
	if err != nil {
		return status.InvalidArgumentErrorf("decode [system]: %v", err)
	}
	t.pending = fresh
	return status.OkStatus()
}

// Apply replaces sysConfig after every trigger has passed validation.
func (t *sysConfigTrigger) Apply(online, load *kconfig.ConfigView) {
	if t.pending != nil {
		setSystemConfig(t.pending)
		t.pending = nil
	}
}

func decodeSystemConfig(view *kconfig.ConfigView) (*SystemConfig, error) {
	if view == nil {
		return nil, fmt.Errorf("missing [system] section")
	}
	// ResolveAll must run on the full load view. Sub("system") drops parent
	// BindEnv settings, so environment overrides would not apply.
	resolved, st := view.ResolveAll()
	if !st.Ok() {
		return nil, st
	}
	root, _ := resolved.(map[string]any)
	raw, ok := root["system"]
	if !ok || raw == nil {
		return nil, fmt.Errorf("missing [system] section")
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("invalid [system] section")
	}
	applyFileEnvOverrides(m)
	fresh := defaultSystemConfig()
	// Environment and NAME_FILE values arrive as strings. Weak typing keeps
	// the previous Viper unmarshal behavior for int and bool fields.
	decoder, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		WeaklyTypedInput: true,
		Result:           fresh,
		TagName:          "mapstructure",
	})
	if err != nil {
		return nil, err
	}
	if err := decoder.Decode(m); err != nil {
		return nil, err
	}
	return fresh, nil
}

// applyFileEnvOverrides copies NAME_FILE environment values into m.
// NAME is a legacy camelCase key from envKeyMap. The file content is the value.
func applyFileEnvOverrides(m map[string]any) {
	if m == nil {
		return
	}
	for _, entry := range os.Environ() {
		name, value, ok := strings.Cut(entry, "=")
		if !ok || value == "" {
			continue
		}
		fileKey, ok := strings.CutSuffix(name, "_FILE")
		if !ok {
			continue
		}
		key, mapped := envKeyMap[fileKey]
		if !mapped {
			continue
		}
		content, err := os.ReadFile(value)
		if err != nil {
			panic(fmt.Errorf("failed to read %s_FILE: %w", fileKey, err))
		}
		m[key] = strings.TrimRight(string(content), "\r\n")
	}
}

// envKeyMap maps the legacy camelCase environment variable names (driverName,
// redisEndpoint, ...) to their [system] TOML keys. Containers and the Helm
// chart set these directly, so the names are a deployment contract and must
// not change. Generated from the mapstructure tags of SystemConfig plus the
// melon-owned keys below.
var envKeyMap = map[string]string{
	"appName":                      "app_name",
	"appname":                      "app_name",
	"httpport":                     "http_port",
	"httpPort":                     "http_port",
	"copyrequestbody":              "copy_request_body",
	"copyRequestBody":              "copy_request_body",
	"driverName":                   "driver_name",
	"tableNamePrefix":              "table_name_prefix",
	"showSql":                      "show_sql",
	"redisEndpoint":                "redis_endpoint",
	"defaultStorageProvider":       "default_storage_provider",
	"isCloudIntranet":              "is_cloud_intranet",
	"authState":                    "auth_state",
	"socks5Proxy":                  "socks5_proxy",
	"verificationCodeTimeout":      "verification_code_timeout",
	"initScore":                    "init_score",
	"logPostOnly":                  "log_post_only",
	"isUsernameLowered":            "is_username_lowered",
	"origin":                       "origin",
	"originFrontend":               "origin_frontend",
	"staticBaseUrl":                "static_base_url",
	"isDemoMode":                   "is_demo_mode",
	"batchSize":                    "batch_size",
	"showGithubCorner":             "show_github_corner",
	"forceLanguage":                "force_language",
	"defaultLanguage":              "default_language",
	"defaultApplication":           "default_application",
	"maxItemsForFlatMenu":          "max_items_for_flat_menu",
	"enableErrorMask":              "enable_error_mask",
	"enableErrorMask2":             "enable_error_mask2",
	"enableGzip":                   "enable_gzip",
	"inactiveTimeoutMinutes":       "inactive_timeout_minutes",
	"ldapServerPort":               "ldap_server_port",
	"ldapsCertId":                  "ldaps_cert_id",
	"ldapsServerPort":              "ldaps_server_port",
	"radiusServerPort":             "radius_server_port",
	"radiusDefaultOrganization":    "radius_default_organization",
	"radiusSecret":                 "radius_secret",
	"initDataNewOnly":              "init_data_new_only",
	"initDataFile":                 "init_data_file",
	"initDataMerge":                "init_data_merge",
	"initDataWatchInterval":        "init_data_watch_interval_minutes",
	"initAdminPassword":            "init_admin_password",
	"frontendBaseDir":              "frontend_base_dir",
	"frontendCdnUrl":               "frontend_cdn_url",
	"basePath":                     "base_path",
	"ipDbFile":                     "ip_db_file",
	"trustedProxies":               "trusted_proxies",
	"webAuthnRpId":                 "webauthn_rp_id",
	"webAuthnRpOrigins":            "webauthn_rp_origins",
	"formCssAllowedUrls":           "form_css_allowed_urls",
	"marketplaceUrl":               "marketplace_url",
	"marketplaceServerUrl":         "marketplace_server_url",
	"license":                      "license",
	"licenseServer":                "license_server",
	"releaseDownloadUrl":           "release_download_url",
	"disableVersionCheck":          "disable_version_check",
	"disableUpgrade":               "disable_upgrade",
	"allowVendorUpgrade":           "allow_vendor_upgrade",
	"gatewayHttpPort":              "gateway_http_port",
	"gatewayHttpsPort":             "gateway_https_port",
	"themeShowcase":                "theme_showcase",
	"editionDemoUrls":              "edition_demo_urls",
	"acmeEmail":                    "acme_email",
	"acmePrivateKey":               "acme_private_key",
	"untrustedContentTaintMinutes": "untrusted_content_taint_minutes",
	"sessionCookieLifeTime":        "session_cookie_life_time",
	"dataSourceName":               "data_source_name",
	"dbName":                       "db_name",
	"dataSourceNameDocker":         "data_source_name_docker",
	"logConfig":                    "log_config",
	"quota":                        "quota",
}

// defaultSystemConfig holds the defaults applied when a key is missing from
// the TOML, so the zero value of a field is never mistaken for a real one.
// They mirror the fallbacks the old app.toml getters had.
func defaultSystemConfig() *SystemConfig {
	return &SystemConfig{
		StaticBaseURL: "https://cdn.casbin.org",
		LogConfig: LogConfig{
			Adapter:  "file",
			MaxDays:  99999,
			Perm:     "0770",
			Filename: "logs/turalyon.log",
		},
		Quota: Quota{Organization: -1, User: -1, Application: -1, Provider: -1},
	}
}

func setSystemConfig(cfg *SystemConfig) {
	reloadMu.Lock()
	sysConfig = cfg
	reloadMu.Unlock()
}

// GetSystemConfig returns the current decoded [system] section.
// The returned pointer is read-only.
func GetSystemConfig() *SystemConfig {
	reloadMu.RLock()
	defer reloadMu.RUnlock()
	return sysConfig
}

func subView(parent *kconfig.ConfigView, key string) *kconfig.ConfigView {
	if parent == nil {
		return nil
	}
	sub := parent.Sub(key)
	if sub == nil {
		return nil
	}
	return sub.View()
}

// GetSystemView returns the current [system] subtree for dynamic lookups
// not covered by SystemConfig.
func GetSystemView() *kconfig.ConfigView {
	if manager == nil {
		return nil
	}
	return subView(manager.Online(), "system")
}

// GetUserView returns the current [user] subtree. Its schema is dynamic.
// A missing [user] section returns an empty view.
func GetUserView() *kconfig.ConfigView {
	if manager == nil {
		return emptyUserView
	}
	if view := subView(manager.Online(), "user"); view != nil {
		return view
	}
	return emptyUserView
}

// GetOnlineView returns the top-level online configuration view.
func GetOnlineView() *kconfig.ConfigView {
	if manager == nil {
		return nil
	}
	return manager.Online()
}

// GetManager returns the kconfig Manager after a successful LoadConfig.
func GetManager() *kconfig.Manager {
	return manager
}
