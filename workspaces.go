// Package workspaces gives a Laravel for Go application workspaces with
// members, roles and email invitations.
package workspaces

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/web"

	"github.com/whilesmartgo/workspaces/migrations"
)

// Owner is the record a workspace belongs to: a user for a personal
// workspace, or something the application defines, such as an organization.
type Owner struct {
	Type string
	ID   string
}

// Principal is the signed-in user who accepts or declines an invitation, as
// the application's authentication knows them.
type Principal struct {
	UserID        string
	Email         string
	EmailVerified bool
}

// Config is the package's settings.
type Config struct {
	// Roles lists member roles from most to least powerful. The first is
	// the owner role, which exactly one member holds and only Transfer
	// moves. WORKSPACES_ROLES sets it; the default is owner,admin,member.
	Roles []string
	// Managers are the roles that may invite, change and remove members.
	// WORKSPACES_MANAGERS sets it; the default is owner,admin.
	Managers []string
	// UserKey is the type of the application's user IDs: id, uuid, ulid or
	// string. WORKSPACES_USER_KEY sets it; the default is id.
	UserKey string
	// UserTable is the users table, which member rows reference. Empty
	// leaves out the foreign key. WORKSPACES_USER_TABLE sets it; the
	// default is users.
	UserTable string
	// UserColumn is the users table's primary key. The default is id.
	UserColumn string
	// UserOwnerType is the owner type of personal workspaces. The default
	// is user.
	UserOwnerType string
	// InvitationTTL is how long an invitation link works.
	// WORKSPACES_INVITATION_TTL sets it; the default is 168h.
	InvitationTTL time.Duration
	// AuthorizeOwner decides whether actor may create a workspace for an
	// owner other than themselves. Without it, only personal workspaces
	// can be created.
	AuthorizeOwner func(ctx context.Context, actor string, owner Owner) error
	// AuthorizeAcceptance, when set, runs before an invitation is accepted
	// and may refuse it, for example when the workspace's plan is full.
	AuthorizeAcceptance func(ctx context.Context, invitation Invitation, principal Principal) error
}

// Workspaces is the package. Install it with laravel.Options.Packages.
type Workspaces struct {
	configure []func(cfg *Config)
	cfg       Config
}

// New returns the package. Each configure function changes the settings
// read from the environment.
func New(configure ...func(cfg *Config)) *Workspaces {
	return &Workspaces{configure: configure}
}

// Register installs the package in an application.
func (w *Workspaces) Register(app *laravel.Registrar) error {
	env := app.Env()
	cfg := Config{
		Roles:         listOr(env.List("WORKSPACES_ROLES"), []string{"owner", "admin", "member"}),
		Managers:      listOr(env.List("WORKSPACES_MANAGERS"), []string{"owner", "admin"}),
		UserKey:       env.String("WORKSPACES_USER_KEY", "id"),
		UserTable:     env.String("WORKSPACES_USER_TABLE", "users"),
		UserColumn:    "id",
		UserOwnerType: "user",
		InvitationTTL: env.Value("WORKSPACES_INVITATION_TTL", 7*24*time.Hour, time.ParseDuration),
	}
	for _, change := range w.configure {
		change(&cfg)
	}
	if err := check(cfg); err != nil {
		return err
	}
	w.cfg = cfg
	app.Services(w)
	app.Migrations(migrations.For(migrations.Users{Key: cfg.UserKey, Table: cfg.UserTable, Column: cfg.UserColumn})...)
	app.Errors(web.Errors{Render: func(_ *web.Request, err error) *web.Response { return Problem(err) }})

	return nil
}

// From returns the Workspaces that ctx's application installed.
func From(ctx context.Context) *Workspaces {
	return laravel.ServicesOf[*Workspaces](ctx)
}

func check(cfg Config) error {
	switch {
	case len(cfg.Roles) < 2:
		return errors.New("workspaces: configure at least an owner role and one other role")
	case len(slices.Compact(slices.Sorted(slices.Values(cfg.Roles)))) != len(cfg.Roles):
		return errors.New("workspaces: a role is listed twice")
	case !slices.Contains(cfg.Managers, cfg.Roles[0]):
		return fmt.Errorf("workspaces: the owner role %q must be a manager", cfg.Roles[0])
	case !slices.Contains([]string{"id", "uuid", "ulid", "string"}, cfg.UserKey):
		return fmt.Errorf("workspaces: WORKSPACES_USER_KEY %q must be id, uuid, ulid or string", cfg.UserKey)
	case cfg.InvitationTTL <= 0:
		return errors.New("workspaces: WORKSPACES_INVITATION_TTL must be positive")
	case cfg.UserOwnerType == "":
		return errors.New("workspaces: the personal owner type may not be empty")
	}
	for _, role := range append(slices.Clone(cfg.Roles), cfg.Managers...) {
		if role == "" || len(role) > 32 {
			return fmt.Errorf("workspaces: role %q must be 1 to 32 bytes", role)
		}
	}
	for _, manager := range cfg.Managers {
		if !slices.Contains(cfg.Roles, manager) {
			return fmt.Errorf("workspaces: manager role %q isn't one of the roles", manager)
		}
	}

	return nil
}

func listOr(values, fallback []string) []string {
	if len(values) == 0 {
		return fallback
	}

	return values
}
