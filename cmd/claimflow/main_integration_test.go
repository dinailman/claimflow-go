//go:build integration

package main

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/dinailman/claimflow-go/internal/apptest"
	"github.com/dinailman/claimflow-go/internal/testdb"
)

func TestOperatorCreatesAReviewer(t *testing.T) {
	app := apptest.Start(t, nil)
	create := func(stdin, envPassword string, args ...string) error {
		env := map[string]string{"OWNER_DATABASE_URL": app.DB.OwnerURL, "REVIEWER_PASSWORD": envPassword}
		return run(t.Context(), append([]string{"create-reviewer"}, args...),
			func(k string) string { return env[k] }, strings.NewReader(stdin), io.Discard)
	}

	if err := create("typed-on-stdin\n", "", "ana"); err != nil {
		t.Fatal(err)
	}
	if err := create("", "from-the-environment", "ben"); err != nil {
		t.Fatal(err)
	}
	for username, password := range map[string]string{"ana": "typed-on-stdin", "ben": "from-the-environment"} {
		if status := app.TryLogIn(username, password, nil).StatusCode; status != http.StatusOK {
			t.Errorf("%s: want 200, got %d", username, status)
		}
	}

	for name, err := range map[string]error{
		"existing username":    create("another-password\n", "", "ana"),
		"short password":       create("short\n", "", "cleo"),
		"no password":          create("", "", "cleo"),
		"no username":          create("long-enough-password\n", ""),
		"unusable username":    create("long-enough-password\n", "", "Cleo Smith"),
		"password as argument": create("", "", "cleo", "secret-argument"),
	} {
		if err == nil {
			t.Errorf("%s: want an error", name)
		} else if strings.Contains(err.Error(), "secret-argument") {
			t.Errorf("%s: the error repeats the password", name)
		}
	}
	if status := app.TryLogIn("ana", "another-password", nil).StatusCode; status != http.StatusUnauthorized {
		t.Errorf("creating an existing reviewer must not change the password, got %d", status)
	}
}

// Seeding writes reference data as the owner. It has no use for the service's role.
func TestSeedNeedsOnlyTheOwnerConnection(t *testing.T) {
	env := map[string]string{"OWNER_DATABASE_URL": testdb.New(t).OwnerURL}
	if err := run(t.Context(), []string{"seed"}, func(k string) string { return env[k] }, strings.NewReader(""), io.Discard); err != nil {
		t.Fatal(err)
	}
}
