package db

import (
	"context"
	"os"
	"testing"
)

// TestOpenUsesItsOwnSchema: with a plain URL (no search_path) akm creates and fills schema "akm", so it can
// share a database whose public schema already has tables of the same names.
//
//	$env:AKM_TEST_DB_URL = "postgres://postgres:<password>@127.0.0.1:5432/<db>?sslmode=disable"
func TestOpenUsesItsOwnSchema(t *testing.T) {
	url := os.Getenv("AKM_TEST_DB_URL")
	if url == "" {
		t.Skip("set AKM_TEST_DB_URL")
	}
	ctx := context.Background()
	pool, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for _, table := range []string{"api_keys", "runs", "attempts", "logs", "schema_migrations"} {
		var ok bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema=$1 AND table_name=$2)`,
			Schema, table).Scan(&ok); err != nil || !ok {
			t.Errorf("%s.%s missing (%v)", Schema, table, err)
		}
	}
}
