// Package stringids_test runs the package with string user IDs and no users
// table. It is a package of its own because a test database is built once
// per test package, from the first application's migrations.
package stringids_test

import (
	"os"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"

	"github.com/whilesmartgo/workspaces"
)

func TestApplicationsWithStringUserIDs(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		url = "sqlite::memory:"
	}
	client := laraveltest.New(t, laravel.Options{
		Drivers: []db.Driver{sqlite.Driver, postgres.Driver, mysql.Driver},
		Packages: []laravel.Package{workspaces.New(func(cfg *workspaces.Config) {
			cfg.UserKey = "string"
			cfg.UserTable = ""
		})},
	}, laraveltest.Env(map[string]string{"DATABASE_URL": url}), laraveltest.RefreshDatabase)
	ctx := client.Context()
	w := workspaces.From(ctx)

	space, err := w.Create(ctx, "usr_ada", "Acme", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := w.Invite(ctx, "usr_ada", space.ID, "dan@example.test", "member")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Accept(ctx, token, workspaces.Principal{UserID: "usr_dan", Email: "dan@example.test", EmailVerified: true}); err != nil {
		t.Fatal(err)
	}
	members, err := w.Members(ctx, "usr_dan", space.ID)
	if err != nil || len(members) != 2 || members[1].UserID != "usr_dan" {
		t.Fatalf("members %+v, %v", members, err)
	}
}
