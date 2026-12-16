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
)

// SystemDefaultValidator validates the decoded [system] configuration on the
// first load and on every reload.
//
// Callers own a validator instance and invoke ValidateLoading / ValidateChanged
// from their Module.OnConfigLoaded / Module.OnConfigChanged callbacks, passing
// the already-decoded SystemConfig from GetSystemConfig().
//
// Database rules:
//   - Exactly one of mysql / postgres / sqlite must be valid.
//   - mysql and postgres are valid when host, port, user, passwd and database
//     are all non-empty (port > 0).
//   - sqlite is valid when path is non-empty.
//   - driver_name must equal the name of the only valid block.
//
// Reload rules:
//   - http_port must not change after the first successful load. Changing it
//     requires a process restart because the HTTP listener is already bound.
type SystemDefaultValidator struct {
	mu           sync.Mutex
	lastHttpPort int
	hasLastPort  bool
}

// NewSystemDefaultValidator creates a validator.
func NewSystemDefaultValidator() *SystemDefaultValidator {
	return &SystemDefaultValidator{}
}

// ValidateLoading validates the initial configuration. It expects an
// already-decoded SystemConfig from GetSystemConfig(). Do not call it when
// decoding failed: the config would be a zero-value struct and validation
// errors would mask the real decode error.
//
// On success it records http_port for change detection on later reloads.
func (v *SystemDefaultValidator) ValidateLoading(cfg *SystemConfig) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if err := validateSystemConfig(cfg); err != nil {
		return err
	}

	v.lastHttpPort = cfg.HttpPort
	v.hasLastPort = true
	return nil
}

// ValidateChanged validates a reloaded configuration. A change to http_port
// is rejected before the database checks run.
func (v *SystemDefaultValidator) ValidateChanged(cfg *SystemConfig) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if cfg == nil {
		return fmt.Errorf("nil SystemConfig")
	}
	newPort := cfg.HttpPort
	if v.hasLastPort && newPort != v.lastHttpPort {
		return fmt.Errorf(
			"http_port must not change at runtime: was %d, got %d; restart the process to apply a new port",
			v.lastHttpPort, newPort)
	}

	if err := validateSystemConfig(cfg); err != nil {
		return err
	}

	v.lastHttpPort = newPort
	v.hasLastPort = true
	return nil
}

// validateSystemConfig enforces the database selection rules on a decoded
// SystemConfig. It never re-parses the TOML; the struct is the authoritative
// decoded form produced by applyConfigLocked.
func validateSystemConfig(cfg *SystemConfig) error {
	if cfg == nil {
		return fmt.Errorf("nil SystemConfig")
	}

	mysqlValid, mysqlErr := checkRemoteDBConfig(cfg.MySQL, "mysql")
	postgresValid, postgresErr := checkRemoteDBConfig(cfg.Postgres, "postgres")
	sqliteValid, sqliteErr := checkLocalDBConfig(cfg.SQLite, "sqlite")

	var valid []string
	if mysqlValid {
		valid = append(valid, "mysql")
	}
	if postgresValid {
		valid = append(valid, "postgres")
	}
	if sqliteValid {
		valid = append(valid, "sqlite")
	}

	switch len(valid) {
	case 0:
		return fmt.Errorf(
			"no valid database config; exactly one of mysql/postgres/sqlite must be valid "+
				"(mysql: %v; postgres: %v; sqlite: %v)",
			mysqlErr, postgresErr, sqliteErr)
	case 1:
		// exactly one, proceed to driver_name consistency check
	default:
		return fmt.Errorf(
			"multiple database configs are valid: %v; exactly one must be valid "+
				"(comment out or empty the unused blocks)",
			valid)
	}

	if cfg.DriverName != valid[0] {
		return fmt.Errorf(
			"driver_name=%q does not match the only valid database block %q; "+
				"set driver_name to %q or invalidate the other blocks",
			cfg.DriverName, valid[0], valid[0])
	}
	return nil
}

// checkRemoteDBConfig reports whether a decoded RemoteDataBase has all
// required fields. Returns (false, err) describing what is missing so the
// aggregate error can list all three blocks.
func checkRemoteDBConfig(db RemoteDataBase, section string) (bool, error) {
	var missing []string
	if db.Host == "" {
		missing = append(missing, "host")
	}
	if db.Port <= 0 {
		missing = append(missing, "port")
	}
	if db.User == "" {
		missing = append(missing, "user")
	}
	if db.Pass == "" {
		missing = append(missing, "passwd")
	}
	if db.DataBase == "" {
		missing = append(missing, "database")
	}
	if len(missing) > 0 {
		return false, fmt.Errorf("[%s] missing required fields: %v", section, missing)
	}
	return true, nil
}

// checkLocalDBConfig reports whether a decoded LocalDataBase has all
// required fields.
func checkLocalDBConfig(db LocalDataBase, section string) (bool, error) {
	if db.Path == "" {
		return false, fmt.Errorf("[%s] missing required field: path", section)
	}
	return true, nil
}
