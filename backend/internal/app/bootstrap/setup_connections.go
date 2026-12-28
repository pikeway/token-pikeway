package bootstrap

import (
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/lib/pq"
	"github.com/redis/go-redis/v9"

	"github.com/TokenFlux/TokenRouter/internal/config"
	"github.com/TokenFlux/TokenRouter/internal/identity"
	ip "github.com/TokenFlux/TokenRouter/internal/identity/postgres"
	postgresinfra "github.com/TokenFlux/TokenRouter/internal/infra/postgres"
	logger "github.com/TokenFlux/TokenRouter/internal/infra/telemetry/logging"
)

// setup_connections.go probes setup database and Redis connections and
// initializes the target schema and administrator.
// Setup tests the target database first. Only when the server reports that it
// does not exist does setup connect to the maintenance database, create the
// target, and probe it again. Creation survives a later target connection
// failure because these steps are not one transaction.
//
// Every connection attempt has its own five-second context. Setup migration and
// administrator creation use their own temporary pools and operation budgets.
// These adapters close acquired pools on return, with close errors either logged
// or discarded as stated by their entry
// points. HTTP and CLI setup validate the host, port, user, database name, and
// SSL mode before probing; automatic setup passes its environment values directly.
// Callers provide a valid database identifier and libpq-compatible field text
// because these adapters interpolate the supplied values.

// SetupRedisConfig carries temporary Redis probe settings from setup input.
type SetupRedisConfig struct {
	Host     string `json:"host" yaml:"host"`         // connection server hostname
	Port     int    `json:"port" yaml:"port"`         // connection server port
	Username string `json:"username" yaml:"username"` // Redis authentication username
	Password string `json:"password" yaml:"password"` // connection authentication secret
	DB       int    `json:"db" yaml:"db"`             // selected Redis database
	// EnableTLS applies TLS 1.2 or newer and verifies the configured Host
	// as the server name when the setup Redis connection is probed.
	EnableTLS bool `json:"enable_tls" yaml:"enable_tls"`
}

// SetupDatabaseConfig carries PostgreSQL credentials and target settings for setup operations.
type SetupDatabaseConfig struct {
	Host     string `json:"host" yaml:"host"`         // connection server hostname
	Port     int    `json:"port" yaml:"port"`         // connection server port
	User     string `json:"user" yaml:"user"`         // PostgreSQL authentication username
	Password string `json:"password" yaml:"password"` // connection authentication secret
	DBName   string `json:"dbname" yaml:"dbname"`     // target database identifier
	SSLMode  string `json:"sslmode" yaml:"sslmode"`   // libpq TLS mode
}

// BuildPostgresDSN formats setup connection fields into a libpq keyword DSN
// using the supplied dbName. Values containing whitespace, quotes, or
// backslashes are escaped via config.EscapeLibpqValue, and an empty password is
// omitted.
func BuildPostgresDSN(cfg *SetupDatabaseConfig, dbName string) string {
	if cfg.Password == "" {
		return fmt.Sprintf(
			"host=%s port=%d user=%s dbname=%s sslmode=%s",
			config.EscapeLibpqValue(cfg.Host),
			cfg.Port,
			config.EscapeLibpqValue(cfg.User),
			config.EscapeLibpqValue(dbName),
			config.EscapeLibpqValue(cfg.SSLMode),
		)
	}
	return fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=%s",
		config.EscapeLibpqValue(cfg.Host),
		cfg.Port,
		config.EscapeLibpqValue(cfg.User),
		config.EscapeLibpqValue(cfg.Password),
		config.EscapeLibpqValue(dbName),
		config.EscapeLibpqValue(cfg.SSLMode),
	)
}

// openSetupDatabase opens dbName and verifies it within five seconds. The
// caller closes the returned pool; a failed ping closes it here.
func openSetupDatabase(cfg *SetupDatabaseConfig, dbName string) (*sql.DB, error) {
	db, err := postgresinfra.Open(BuildPostgresDSN(cfg, dbName), false)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// TestSetupDatabaseConnection probes the target database and creates it when the
// server reports that it does not exist. Callers validate the target identifier;
// this function performs no identifier validation.
//
// Only a missing target needs the maintenance database "postgres", which managed
// servers often refuse to ordinary users. A database created before a later
// failure remains present. Pool-close errors are logged and do not replace the
// connectivity or creation result returned to setup.
func TestSetupDatabaseConnection(cfg *SetupDatabaseConfig) error {
	return testSetupDatabaseConnection(cfg, openSetupDatabase)
}

// testSetupDatabaseConnection runs the probe with a replaceable opener.
func testSetupDatabaseConnection(cfg *SetupDatabaseConfig, open func(*SetupDatabaseConfig, string) (*sql.DB, error)) error {
	closeDB := func(db *sql.DB) {
		if err := db.Close(); err != nil {
			logger.LegacyPrintf("setup", "failed to close postgres connection: %v", err)
		}
	}
	target, err := open(cfg, cfg.DBName)
	if err == nil {
		closeDB(target)
		return nil
	}
	var pgErr *pq.Error
	if !errors.As(err, &pgErr) || pgErr.Code != "3D000" { // invalid_catalog_name
		return fmt.Errorf("failed to connect to database '%s': %w", cfg.DBName, err)
	}

	maintenance, err := open(cfg, "postgres")
	if err != nil {
		return fmt.Errorf("database '%s' does not exist, and connecting to 'postgres' to create it failed: %w", cfg.DBName, err)
	}
	defer closeDB(maintenance)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Quote the identifier in addition to upstream setup validation so DDL
	// construction remains safe against arbitrary characters. Another setup
	// request may have created the database meanwhile (duplicate_database).
	if _, err := maintenance.ExecContext(ctx, "CREATE DATABASE "+pq.QuoteIdentifier(cfg.DBName)); err != nil {
		if !errors.As(err, &pgErr) || pgErr.Code != "42P04" {
			return fmt.Errorf("failed to create database '%s': %w", cfg.DBName, err)
		}
	} else {
		logger.LegacyPrintf("setup", "Database '%s' created successfully", cfg.DBName)
	}

	target, err = open(cfg, cfg.DBName)
	if err != nil {
		return fmt.Errorf("failed to connect to database '%s': %w", cfg.DBName, err)
	}
	closeDB(target)
	return nil
}

// TestSetupRedisConnection pings a temporary Redis client with a supplied
// five-second context. Enabled TLS selects TLS 1.2 or newer and cfg.Host as
// ServerName; the acquired client is closed on return, with close failures logged.
//
// Its options leave ContextTimeoutEnabled false and retain go-redis's default
// network timeouts. Command socket reads and writes therefore use option-based
// budgets, so the supplied context is not a strict end-to-end Ping deadline.
// Pool waits and retry delays still observe that context's cancellation. The
// omitted MaxRetries option permits three eligible retries after the initial
// command attempt, so one Ping call can send more than one probe command.
func TestSetupRedisConnection(cfg *SetupRedisConfig) error {
	opts := &redis.Options{
		Addr:     fmt.Sprintf("%s:%d", cfg.Host, cfg.Port),
		Username: cfg.Username,
		Password: cfg.Password,
		DB:       cfg.DB,
	}

	// Use normal bootstrap's TLS minimum and host verification for this temporary
	// probe, so setup checks those connection requirements before installing configuration.
	if cfg.EnableTLS {
		opts.TLSConfig = &tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: cfg.Host,
		}
	}

	rdb := redis.NewClient(opts)
	// The temporary Redis client stays within this probe. Close it on return
	// and log cleanup failures while preserving the connection-check result.
	defer func() {
		if err := rdb.Close(); err != nil {
			logger.LegacyPrintf("setup", "failed to close redis client: %v", err)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := rdb.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("ping failed: %w", err)
	}

	return nil
}

// InitializeSetupDatabase applies embedded migrations over a temporary target
// pool with a timeout derived from ctx. It attempts pool closure on return and
// discards close errors; migration or connection errors determine the returned
// result.
func InitializeSetupDatabase(ctx context.Context, cfg *SetupDatabaseConfig, timeout time.Duration) error {
	db, err := postgresinfra.Open(BuildPostgresDSN(cfg, cfg.DBName), false)
	if err != nil {
		return err
	}
	// This migration helper owns its temporary target pool. Attempt closure on
	// every return; close errors are discarded and the migration result is retained.
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return ApplyMigrations(ctx, db)
}

// InitializeSetupAdmin opens a temporary target pool and delegates bootstrap
// administrator creation within five seconds derived from ctx. It returns the
// creation flag and decision reason from identity storage, and discards
// pool-close errors on return.
func InitializeSetupAdmin(ctx context.Context, cfg *SetupDatabaseConfig, input identity.InitialAdminInput, password func() (string, error)) (bool, string, error) {
	db, err := postgresinfra.Open(BuildPostgresDSN(cfg, cfg.DBName), false)
	if err != nil {
		return false, "", err
	}
	// This administrator helper owns its temporary target pool. Attempt closure
	// on every return and retain identity storage's creation result as the outcome.
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return ip.CreateInitialAdmin(ctx, db, input, password)
}
