//go:build integration

package testdb_test

import (
	"testing"

	"github.com/dinailman/claimflow-go/internal/testdb"
)

// Every migration alters the same cluster-wide role, so unguarded parallel
// migrations fail with "tuple concurrently updated".
func TestDatabasesCanBeCreatedInParallel(t *testing.T) {
	for range 8 {
		t.Run("", func(t *testing.T) {
			t.Parallel()
			testdb.New(t)
		})
	}
}
