// Package migrations creates the workspace tables.
package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// Users describes the application's users table, which members and
// invitations refer to.
type Users struct {
	// Key is the type of the users' primary key: id (big integer), uuid,
	// ulid or string.
	Key string
	// Table is the users table. Empty leaves out the foreign keys.
	Table string
	// Column is the users' primary key column.
	Column string
}

// For returns the package's migrations for an application whose users are
// described by users.
func For(users Users) []db.Migration {
	return []db.Migration{
		{Name: "2026_12_11_120000_create_workspaces_table", Run: createWorkspaces},
		{Name: "2026_12_11_120001_create_workspace_members_table", Run: func(ctx context.Context) error {
			return schema.Create(ctx, "workspace_members", func(table *schema.Blueprint) {
				table.ID()
				table.ULID("workspace_id")
				userColumn(table, users, "user_id")
				table.String("role").Length(32)
				table.Timestamps()
				table.Unique("workspace_id", "user_id")
				table.Index("user_id")
				table.Foreign("workspace_id").References("workspaces", "id").CascadeOnDelete()
				if users.Table != "" {
					table.Foreign("user_id").References(users.Table, users.Column).CascadeOnDelete()
				}
			})
		}},
		{Name: "2026_12_11_120002_create_workspace_invitations_table", Run: func(ctx context.Context) error {
			return schema.Create(ctx, "workspace_invitations", func(table *schema.Blueprint) {
				table.ULID("id").Primary()
				table.ULID("workspace_id")
				table.String("email")
				table.String("role").Length(32)
				userColumn(table, users, "invited_by")
				table.String("token_digest").Length(64)
				table.Timestamp("expires_at")
				table.Timestamp("accepted_at").Nullable()
				table.Timestamp("declined_at").Nullable()
				table.Timestamp("revoked_at").Nullable()
				table.Timestamps()
				table.Index("workspace_id", "email")
				table.Foreign("workspace_id").References("workspaces", "id").CascadeOnDelete()
			})
		}},
	}
}

func createWorkspaces(ctx context.Context) error {
	return schema.Create(ctx, "workspaces", func(table *schema.Blueprint) {
		table.ULID("id").Primary()
		table.String("owner_type").Length(64)
		table.String("owner_id").Length(128)
		table.String("name")
		table.Timestamps()
		table.Index("owner_type", "owner_id")
	})
}

func userColumn(table *schema.Blueprint, users Users, name string) {
	switch users.Key {
	case "uuid":
		table.UUID(name)
	case "ulid":
		table.ULID(name)
	case "string":
		table.String(name).Length(128)
	default:
		table.BigInteger(name).Unsigned()
	}
}
