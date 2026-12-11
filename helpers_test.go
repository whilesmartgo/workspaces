package workspaces_test

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/schema"
	"go.laravel.com/web"

	"github.com/whilesmartgo/workspaces"
)

type User struct {
	ID        int64
	Name      string
	Email     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func createUsersTable(ctx context.Context) error {
	return schema.Create(ctx, "users", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.String("email").Unique()
		table.Timestamps()
	})
}

func newApp(t testing.TB, configure ...func(cfg *workspaces.Config)) *laraveltest.Client {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		url = "sqlite::memory:"
	}

	return laraveltest.New(t, laravel.Options{
		Drivers:    []db.Driver{sqlite.Driver, postgres.Driver, mysql.Driver},
		Migrations: []db.Migration{{Name: "0001_01_01_000000_create_users_table", Run: createUsersTable}},
		Packages:   []laravel.Package{workspaces.New(configure...)},
		Routes: laravel.Routes{
			API: func(route *routing.Router, _ *config.Config) {
				route.Get("/workspaces/{id}", func(r *web.Request) *web.Response {
					found, err := workspaces.From(r).Get(r, r.Header.Get("X-User"), r.PathValue("id"))
					if err != nil {
						return web.Fail(err)
					}

					return web.JSON(found)
				})
			},
		},
	}, laraveltest.Env(map[string]string{"DATABASE_URL": url}), laraveltest.RefreshDatabase)
}

type person struct {
	id    string
	email string
}

func (p person) principal() workspaces.Principal {
	return workspaces.Principal{UserID: p.id, Email: p.email, EmailVerified: true}
}

func user(t testing.TB, client *laraveltest.Client, name string) person {
	t.Helper()
	u := User{Name: name, Email: name + "@example.test"}
	if err := model.Create(client.Context(), &u); err != nil {
		t.Fatal(err)
	}

	return person{id: strconv.FormatInt(u.ID, 10), email: u.Email}
}

// must and must2 panic on error, which fails the running test, so setup
// steps can pass a call's results straight through.
func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}

	return value
}

func must2[A, B any](a A, b B, err error) (A, B) {
	if err != nil {
		panic(err)
	}

	return a, b
}
