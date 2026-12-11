package workspaces_test

import (
	"database/sql"
	"errors"
	ws "github.com/whilesmartgo/workspaces"
	"testing"
)

func TestTenantMembership(t *testing.T) {
	db := testDB(t)
	s := ws.Store{DB: db}
	ctx := t.Context()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	a, err := s.Create(ctx, "alice", "First")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Create(ctx, "bob", "Second")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Invite(ctx, b, "alice", "member@example.org"); !errors.Is(err, ws.ErrForbidden) {
		t.Fatal(err)
	}
	token, err := s.Invite(ctx, a, "alice", "Member@example.org")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Accept(ctx, token, "bob", "bob@example.org"); !errors.Is(err, ws.ErrInvitation) {
		t.Fatal(err)
	}
	id, err := s.Accept(ctx, token, "member", "member@example.org")
	if err != nil || id != a {
		t.Fatal(id, err)
	}
	if _, err := s.Accept(ctx, token, "member", "member@example.org"); !errors.Is(err, ws.ErrInvitation) {
		t.Fatal(err)
	}
	if role, err := s.Role(ctx, a, "member"); err != nil || role != "member" {
		t.Fatal(role, err)
	}
	if _, err := s.Invite(ctx, a, "member", "third@example.org"); !errors.Is(err, ws.ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := s.Role(ctx, b, "member"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
}
