package bootstrap

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

// setupServer is a database that only runs statements without a result. It is its
// own driver, connector and connection.
type setupServer struct {
	execErr error     // result of every statement
	execs   *[]string // received statements
}

func (s *setupServer) Connect(context.Context) (driver.Conn, error) { return s, nil }
func (s *setupServer) Driver() driver.Driver                        { return s }
func (s *setupServer) Open(string) (driver.Conn, error)             { return s, nil }
func (s *setupServer) Close() error                                 { return nil }
func (s *setupServer) Begin() (driver.Tx, error)                    { return nil, errors.ErrUnsupported }
func (s *setupServer) Prepare(string) (driver.Stmt, error)          { return nil, errors.ErrUnsupported }

// ExecContext records the statement and returns the configured result.
func (s *setupServer) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	*s.execs = append(*s.execs, query)
	return driver.ResultNoRows, s.execErr
}

// TestSetupDatabaseConnectionPrefersTarget lists the databases opened for each
// outcome of the first target connection. Only a missing target may use the
// maintenance database, which restricted managed servers refuse.
func TestSetupDatabaseConnectionPrefersTarget(t *testing.T) {
	cfg := &SetupDatabaseConfig{DBName: "custom"}
	for name, tc := range map[string]struct {
		first     error    // result of the first target connection
		createErr error    // result of CREATE DATABASE
		opened    []string // expected connections in order
		wantErr   bool
	}{
		"target exists":     {opened: []string{"custom"}},
		"wrong password":    {first: &pq.Error{Code: "28P01"}, opened: []string{"custom"}, wantErr: true},
		"target missing":    {first: &pq.Error{Code: "3D000"}, opened: []string{"custom", "postgres", "custom"}},
		"created meanwhile": {first: &pq.Error{Code: "3D000"}, createErr: &pq.Error{Code: "42P04"}, opened: []string{"custom", "postgres", "custom"}},
		"may not create":    {first: &pq.Error{Code: "3D000"}, createErr: &pq.Error{Code: "42501"}, opened: []string{"custom", "postgres"}, wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			var opened, execs []string
			err := testSetupDatabaseConnection(cfg, func(_ *SetupDatabaseConfig, dbName string) (*sql.DB, error) {
				opened = append(opened, dbName)
				if len(opened) == 1 && tc.first != nil {
					return nil, fmt.Errorf("ping: %w", tc.first)
				}
				db := sql.OpenDB(&setupServer{execErr: tc.createErr, execs: &execs})
				t.Cleanup(func() { require.ErrorContains(t, db.Ping(), "closed") })
				return db, nil
			})
			require.Equal(t, tc.wantErr, err != nil, "%v", err)
			require.Equal(t, tc.opened, opened)
			if len(tc.opened) > 1 {
				require.Equal(t, []string{`CREATE DATABASE "custom"`}, execs)
			} else {
				require.Empty(t, execs)
			}
		})
	}
}

// TestBuildPostgresDSNEscapesSpecialCharacters verifies libpq quoting for
// passwords and values with spaces, single quotes, and backslashes, and ensures
// an empty password omits the password parameter.
func TestBuildPostgresDSNEscapesSpecialCharacters(t *testing.T) {
	cfg := &SetupDatabaseConfig{
		Host:     "db.internal",
		Port:     5432,
		User:     "app",
		Password: `p@ss 'word\1`,
		DBName:   "tokenrouter",
		SSLMode:  "require",
	}
	got := BuildPostgresDSN(cfg, cfg.DBName)
	want := `host=db.internal port=5432 user=app password='p@ss \'word\\1' dbname=tokenrouter sslmode=require`
	if got != want {
		t.Fatalf("BuildPostgresDSN() = %q, want %q", got, want)
	}

	cfg.Password = ""
	gotEmpty := BuildPostgresDSN(cfg, cfg.DBName)
	if strings.Contains(gotEmpty, "password=") {
		t.Fatalf("BuildPostgresDSN() with empty password = %q, want password omitted", gotEmpty)
	}
}
