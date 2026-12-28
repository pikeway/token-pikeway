package setup

import (
	"encoding/hex"
	"net/mail"
	"regexp"
	"strings"
	"time"
)

// validation.go validates setup connection fields, administrator email, and
// transport selections.
// Setup connection fields are later interpolated into PostgreSQL DSNs and a
// target database creation statement. These validators restrict host and
// identifier characters plus byte lengths before CLI or HTTP probes run, while
// email validation accepts the addresses that can log in.

// These patterns limit setup hosts and PostgreSQL identifiers before their values
// reach connection probes. Host validation is character-based rather than DNS or IP resolution.
var (
	hostnamePattern = regexp.MustCompile(`^[a-zA-Z0-9.\-:]+$`)
	dbNamePattern   = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*$`)
	// emailDomainPattern requires a dotted name, as the login form does.
	emailDomainPattern = regexp.MustCompile(`^([\p{L}\p{N}]([\p{L}\p{N}-]*[\p{L}\p{N}])?\.)+\p{L}([\p{L}\p{N}-]*\p{L})?$`)
	usernamePattern    = regexp.MustCompile(`^[a-zA-Z0-9_]+$`)
)

// setupValidationError carries a user-facing validation message returned by
// setup HTTP endpoints and CLI/auto-setup callers without altering its casing.
type setupValidationError string

// validateHostname reports whether host uses accepted ASCII characters within
// 253 bytes. Colons permit bare IPv6-like input, but the check validates
// neither actual IP structure nor name resolution and does not trim text.
func validateHostname(host string) bool {
	// Host checks use byte length and allow colons for bare IPv6 input.
	return hostnamePattern.MatchString(host) && len(host) <= 253
}

// validateDBName accepts an ASCII letter followed by letters, digits, or
// underscores through 63 bytes. The target is interpolated into CREATE DATABASE
// by bootstrap, so caller validation limits that identifier text.
func validateDBName(name string) bool {
	// PostgreSQL identifiers use this setup limit before database creation interpolation.
	return dbNamePattern.MatchString(name) && len(name) <= 63
}

// validateUsername accepts nonempty ASCII letters, digits, and underscores
// through 63 bytes. Numeric or underscore-leading names are accepted, while
// spaces and punctuation cannot enter the setup connection username through
// this check.
func validateUsername(name string) bool {
	// Limit unquoted connection usernames to the setup identifier byte range.
	return usernamePattern.MatchString(name) && len(name) <= 63
}

// validateEmail reports whether email is an address of at most 254 bytes that the
// login form also accepts. Forms such as "a@b" or "Name <a@b.com>" would create an
// administrator who can never log in.
func validateEmail(email string) bool {
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 254 {
		return false
	}
	return emailDomainPattern.MatchString(email[strings.LastIndexByte(email, '@')+1:])
}

// validatePort reports whether port is a positive TCP port through 65535.
func validatePort(port int) bool {
	// Exclude zero because setup needs a selected connection or listener port.
	return port > 0 && port <= 65535
}

// validateSSLMode reports whether mode is an exact accepted setup libpq TLS
// spelling. It accepts disable, require, verify-ca, and verify-full;
// whitespace, case variants, and prefer remain invalid for this setup
// validator.
func validateSSLMode(mode string) bool {
	switch mode {
	case "disable", "require", "verify-ca", "verify-full":
		return true
	default:
		return false
	}
}

// Error returns the user-facing validation message.
func (e setupValidationError) Error() string { return string(e) }

// validateSetupConfig trims identifier fields, fills standard setup defaults,
// and validates every field in cfg before any storage probe or file write runs.
// Automatic setup (environmentReferences == true) permits an empty admin
// password so createAdminUser can generate a one-time random password.
func validateSetupConfig(cfg *SetupConfig) error {
	if cfg == nil {
		return setupValidationError("Setup configuration is required")
	}

	cfg.Admin.Email = strings.TrimSpace(cfg.Admin.Email)
	cfg.Database.Host = strings.TrimSpace(cfg.Database.Host)
	cfg.Database.User = strings.TrimSpace(cfg.Database.User)
	cfg.Database.DBName = strings.TrimSpace(cfg.Database.DBName)
	cfg.Redis.Host = strings.TrimSpace(cfg.Redis.Host)
	cfg.Redis.Username = strings.TrimSpace(cfg.Redis.Username)
	cfg.Server.Host = strings.TrimSpace(cfg.Server.Host)
	cfg.Server.Mode = strings.TrimSpace(cfg.Server.Mode)
	cfg.Timezone = strings.TrimSpace(cfg.Timezone)
	cfg.SecretEncryptionKey = strings.TrimSpace(cfg.SecretEncryptionKey)

	if !validateHostname(cfg.Database.Host) {
		return setupValidationError("Invalid database hostname")
	}
	if !validatePort(cfg.Database.Port) {
		return setupValidationError("Invalid database port")
	}
	if !validateUsername(cfg.Database.User) {
		return setupValidationError("Invalid database username")
	}
	if !validateDBName(cfg.Database.DBName) {
		return setupValidationError("Invalid database name")
	}

	if !validateHostname(cfg.Redis.Host) {
		return setupValidationError("Invalid Redis hostname")
	}
	if !validatePort(cfg.Redis.Port) {
		return setupValidationError("Invalid Redis port")
	}
	// Keep installation input within the database choices accepted by the probe route.
	if cfg.Redis.DB < 0 || cfg.Redis.DB > 15 {
		return setupValidationError("Invalid Redis database number")
	}
	// Use the probe endpoint's byte limit for persisted Redis username input.
	if len(cfg.Redis.Username) > 128 {
		return setupValidationError("Invalid Redis username")
	}

	if !validateEmail(cfg.Admin.Email) {
		return setupValidationError("Invalid admin email format")
	}
	if !cfg.environmentReferences || cfg.Admin.Password != "" {
		if err := validatePassword(cfg.Admin.Password); err != nil {
			return err
		}
	}

	if cfg.Server.Port != 0 && !validatePort(cfg.Server.Port) {
		return setupValidationError("Invalid server port")
	}
	if cfg.Database.SSLMode == "" {
		cfg.Database.SSLMode = "disable"
	}
	if !validateSSLMode(cfg.Database.SSLMode) {
		return setupValidationError("Invalid SSL mode")
	}
	if cfg.Server.Host == "" {
		cfg.Server.Host = "0.0.0.0"
	}
	if cfg.Server.Port == 0 {
		cfg.Server.Port = 8080
	}
	if cfg.Server.Mode == "" {
		cfg.Server.Mode = "release"
	}
	if cfg.Server.Mode != "release" && cfg.Server.Mode != "debug" {
		return setupValidationError("Invalid server mode (must be 'release' or 'debug')")
	}
	if cfg.JWT.ExpireHour <= 0 {
		return setupValidationError("Invalid JWT expire hour (must be positive)")
	}
	if cfg.JWT.Secret != "" && len([]byte(strings.TrimSpace(cfg.JWT.Secret))) < 32 {
		return setupValidationError("JWT secret must be at least 32 bytes")
	}
	if cfg.SecretEncryptionKey != "" {
		key, err := hex.DecodeString(cfg.SecretEncryptionKey)
		if err != nil || len(key) != 32 {
			return setupValidationError("Invalid TOTP encryption key (must be 64 hex characters)")
		}
	}
	if cfg.Timezone == "" {
		cfg.Timezone = "Asia/Shanghai"
	}
	if _, err := time.LoadLocation(cfg.Timezone); err != nil {
		return setupValidationError("Invalid timezone")
	}
	return nil
}
