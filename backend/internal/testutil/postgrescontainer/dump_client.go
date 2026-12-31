//go:build integration

package postgrescontainer

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// dump_client.go supplies a pg_dump of the same version as the server under
// test. pg_dump refuses a server newer than itself, so a host client would tie
// these tests to the client package installed on each machine.

// UseServerDump puts a pg_dump on PATH for the calling test that runs inside
// containerID. Host and port arguments are replaced by the server's own
// address, while the remaining arguments, credentials, output and exit status
// belong to the caller. psql stays the host client: killing it must end its
// transaction, which a client inside the container would outlive.
func UseServerDump(t *testing.T, containerID string) {
	t.Helper()
	docker, err := exec.LookPath("docker")
	require.NoError(t, err)
	dir := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nexec '%s' exec -e PGPASSWORD -e PGSSLMODE %s pg_dump \"$@\" -h 127.0.0.1 -p 5432\n", docker, containerID)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pg_dump"), []byte(script), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}
