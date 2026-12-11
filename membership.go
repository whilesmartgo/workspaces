package workspaces

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
)

// Workspace is a space whose members share the application's records.
type Workspace struct {
	ID        string    `json:"id" db:",ulid"`
	OwnerType string    `json:"owner_type"`
	OwnerID   string    `json:"owner_id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Owner returns who the workspace belongs to.
func (w Workspace) Owner() Owner { return Owner{Type: w.OwnerType, ID: w.OwnerID} }

// Member is a user's place in a workspace.
type Member struct {
	ID          int64     `json:"-"`
	WorkspaceID string    `json:"workspace_id"`
	UserID      string    `json:"user_id"`
	Role        string    `json:"role"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// TableName names the members table.
func (Member) TableName() string { return "workspace_members" }

// Created is dispatched after a workspace is created.
type Created struct{ Workspace Workspace }

// Joined is dispatched after a user becomes a member.
type Joined struct{ Member Member }

// Left is dispatched after a member leaves or is removed.
type Left struct{ Member Member }

// Transferred is dispatched after the owner role moves to another member.
type Transferred struct {
	WorkspaceID    string
	PreviousUserID string
	UserID         string
}

// Create makes a workspace whose owner role actor holds. A nil owner makes
// actor's personal workspace; another owner needs Config.AuthorizeOwner to
// allow it.
func (w *Workspaces) Create(ctx context.Context, actor, name string, owner *Owner) (Workspace, error) {
	name = strings.TrimSpace(name)
	if actor == "" || name == "" || len(name) > 255 {
		return Workspace{}, ErrInput
	}
	personal := Owner{Type: w.cfg.UserOwnerType, ID: actor}
	if owner == nil {
		owner = &personal
	}
	if owner.Type == "" || owner.ID == "" || len(owner.Type) > 64 || len(owner.ID) > 128 {
		return Workspace{}, ErrInput
	}
	var created Workspace
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if *owner != personal {
			if w.cfg.AuthorizeOwner == nil {
				return ErrForbidden
			}
			if err := w.cfg.AuthorizeOwner(ctx, actor, *owner); err != nil {
				return err
			}
		}
		created = Workspace{OwnerType: owner.Type, OwnerID: owner.ID, Name: name}
		if err := model.Create(ctx, &created); err != nil {
			return err
		}
		member := Member{WorkspaceID: created.ID, UserID: actor, Role: w.ownerRole()}
		if err := model.Create(ctx, &member); err != nil {
			return err
		}
		if err := event.Dispatch(ctx, Created{Workspace: created}); err != nil {
			return err
		}

		return event.Dispatch(ctx, Joined{Member: member})
	})

	return created, err
}

// Personal returns actor's oldest personal workspace, creating one named
// name when they have none.
func (w *Workspaces) Personal(ctx context.Context, actor, name string) (Workspace, error) {
	existing, err := model.Query[Workspace]().
		Where("owner_type", "=", w.cfg.UserOwnerType).
		Where("owner_id", "=", actor).
		OrderBy("created_at").OrderBy("id").
		First(ctx)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Workspace{}, err
	}

	return w.Create(ctx, actor, name, nil)
}

// Get returns workspace id when user is a member of it.
func (w *Workspaces) Get(ctx context.Context, user, id string) (Workspace, error) {
	if _, err := w.Role(ctx, id, user); err != nil {
		return Workspace{}, err
	}
	found, err := model.Find[Workspace](ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Workspace{}, ErrNotFound
	}

	return found, err
}

// ForUser returns the workspaces user is a member of, oldest first.
func (w *Workspaces) ForUser(ctx context.Context, user string) ([]Workspace, error) {
	ids, err := db.Table("workspace_members").Where("user_id", "=", user).Pluck[string](ctx, "workspace_id")
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return []Workspace{}, nil
	}

	return model.Query[Workspace]().WhereIn("id", ids).OrderBy("created_at").OrderBy("id").Get(ctx)
}

// Role returns user's role in workspace id, or ErrNotFound when they aren't
// a member.
func (w *Workspaces) Role(ctx context.Context, id, user string) (string, error) {
	member, err := w.member(ctx, id, user, false)
	if errors.Is(err, ErrMember) {
		return "", ErrNotFound
	}

	return member.Role, err
}

// Members returns workspace id's members when actor is one of them.
func (w *Workspaces) Members(ctx context.Context, actor, id string) ([]Member, error) {
	if _, err := w.Role(ctx, id, actor); err != nil {
		return nil, err
	}

	return model.Query[Member]().Where("workspace_id", "=", id).OrderBy("id").Get(ctx)
}

// Rename changes workspace id's name. Managers may rename.
func (w *Workspaces) Rename(ctx context.Context, actor, id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 255 {
		return ErrInput
	}
	if err := w.requireManager(ctx, id, actor); err != nil {
		return err
	}
	_, err := model.Query[Workspace]().Where("id", "=", id).Update(ctx, map[string]any{"name": name, "updated_at": date.Now(ctx)})

	return err
}

// Delete removes workspace id with its members and invitations. Only the
// owner may delete.
func (w *Workspaces) Delete(ctx context.Context, actor, id string) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		member, err := w.member(ctx, id, actor, true)
		if errors.Is(err, ErrMember) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if member.Role != w.ownerRole() {
			return ErrForbidden
		}
		for _, table := range []string{"workspace_invitations", "workspace_members"} {
			if _, err := db.Table(table).Where("workspace_id", "=", id).Delete(ctx); err != nil {
				return err
			}
		}
		_, err = db.Table("workspaces").Where("id", "=", id).Delete(ctx)

		return err
	})
}

// SetRole gives user another role in workspace id. Managers may change
// members whose role is below their own, to a role no higher than their
// own. The owner role moves only with Transfer.
func (w *Workspaces) SetRole(ctx context.Context, actor, id, user, role string) error {
	if !slices.Contains(w.cfg.Roles, role) {
		return ErrInput
	}
	if role == w.ownerRole() {
		return ErrOwner
	}

	return db.Transaction(ctx, func(ctx context.Context) error {
		acting, target, err := w.pair(ctx, id, actor, user)
		if err != nil {
			return err
		}
		if target.Role == w.ownerRole() {
			return ErrOwner
		}
		if !w.manages(acting.Role) || !w.above(acting.Role, target.Role) || w.above(role, acting.Role) {
			return ErrForbidden
		}

		return model.Update(ctx, &target, map[string]any{"role": role})
	})
}

// Remove takes user out of workspace id. Members may remove themselves;
// managers may remove members whose role is below their own. The owner
// must transfer ownership before leaving.
func (w *Workspaces) Remove(ctx context.Context, actor, id, user string) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		acting, target, err := w.pair(ctx, id, actor, user)
		if err != nil {
			return err
		}
		if target.Role == w.ownerRole() {
			return ErrOwner
		}
		if actor != user && (!w.manages(acting.Role) || !w.above(acting.Role, target.Role)) {
			return ErrForbidden
		}
		if err := model.Delete(ctx, &target); err != nil {
			return err
		}

		return event.Dispatch(ctx, Left{Member: target})
	})
}

// Transfer moves the owner role from actor to user, another member, and
// gives actor the next role down.
func (w *Workspaces) Transfer(ctx context.Context, actor, id, user string) error {
	if actor == user {
		return ErrInput
	}

	return db.Transaction(ctx, func(ctx context.Context) error {
		acting, target, err := w.pair(ctx, id, actor, user)
		if err != nil {
			return err
		}
		if acting.Role != w.ownerRole() {
			return ErrForbidden
		}
		if err := model.Update(ctx, &acting, map[string]any{"role": w.cfg.Roles[1]}); err != nil {
			return err
		}
		if err := model.Update(ctx, &target, map[string]any{"role": w.ownerRole()}); err != nil {
			return err
		}

		return event.Dispatch(ctx, Transferred{WorkspaceID: id, PreviousUserID: actor, UserID: user})
	})
}

func (w *Workspaces) ownerRole() string { return w.cfg.Roles[0] }

func (w *Workspaces) manages(role string) bool { return slices.Contains(w.cfg.Managers, role) }

// above reports whether role a outranks role b.
func (w *Workspaces) above(a, b string) bool {
	return slices.Index(w.cfg.Roles, a) < slices.Index(w.cfg.Roles, b)
}

func (w *Workspaces) requireManager(ctx context.Context, id, actor string) error {
	role, err := w.Role(ctx, id, actor)
	if err != nil {
		return err
	}
	if !w.manages(role) {
		return ErrForbidden
	}

	return nil
}

func (w *Workspaces) member(ctx context.Context, id, user string, lock bool) (Member, error) {
	if id == "" || user == "" {
		return Member{}, ErrMember
	}
	query := model.Query[Member]().Where("workspace_id", "=", id).Where("user_id", "=", user)
	if lock {
		query = query.LockForUpdate()
	}
	member, err := query.First(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return Member{}, ErrMember
	}

	return member, err
}

// pair locks the acting member and the member they act on. An actor who
// isn't a member sees ErrNotFound; a target who isn't one, ErrMember.
func (w *Workspaces) pair(ctx context.Context, id, actor, user string) (Member, Member, error) {
	acting, err := w.member(ctx, id, actor, true)
	if errors.Is(err, ErrMember) {
		return Member{}, Member{}, ErrNotFound
	}
	if err != nil {
		return Member{}, Member{}, err
	}
	if actor == user {
		return acting, acting, nil
	}
	target, err := w.member(ctx, id, user, true)

	return acting, target, err
}
