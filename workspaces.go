package workspaces

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"errors"
	"net/mail"
	"strings"
	"time"
)

//go:embed migration.sql
var migration string

type Owner struct{ Type, ID string }

type Store struct {
	DB             *sql.DB
	AuthorizeOwner func(context.Context, *sql.Tx, string, Owner) error
}

var ErrOwnerAccess = errors.New("owner access denied")

func (s Store) Migrate(ctx context.Context) error {
	for statement := range strings.SplitSeq(migration, ";") {
		if strings.TrimSpace(statement) == "" {
			continue
		}
		if _, err := s.DB.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func (s Store) Create(ctx context.Context, actor, name string) (string, error) {
	return s.CreateOwned(ctx, actor, name, Owner{Type: "user", ID: actor})
}

func (s Store) CreateOwned(ctx context.Context, actor, name string, owner Owner) (string, error) {
	name = strings.TrimSpace(name)
	if actor == "" || name == "" || strings.TrimSpace(owner.Type) == "" || strings.TrimSpace(owner.ID) == "" {
		return "", errors.New("actor, name and owner are required")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if owner != (Owner{Type: "user", ID: actor}) {
		if s.AuthorizeOwner == nil {
			return "", ErrOwnerAccess
		}
		if err := s.AuthorizeOwner(ctx, tx, actor, owner); err != nil {
			return "", err
		}
	}
	id := rand.Text()
	if _, err := tx.ExecContext(ctx, "INSERT INTO workspaces (id,name,owner_type,owner_id) VALUES (?,?,?,?)", id, name, owner.Type, owner.ID); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO workspace_members (workspace_id,user_id,role) VALUES (?,?,'owner')", id, actor); err != nil {
		return "", err
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	return id, nil
}

func (s Store) Role(ctx context.Context, workspaceID, user string) (string, error) {
	var role string
	err := s.DB.QueryRowContext(ctx, "SELECT role FROM workspace_members WHERE workspace_id=? AND user_id=?", workspaceID, user).Scan(&role)
	return role, err
}

func hash(token string) string { h := sha256.Sum256([]byte(token)); return hex.EncodeToString(h[:]) }

var ErrForbidden = errors.New("workspace manager required")
var ErrInvitation = errors.New("invitation is invalid or expired")

func (s Store) Invite(ctx context.Context, workspaceID, actor, email string) (string, error) {
	email = strings.TrimSpace(email)
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email {
		return "", errors.New("valid email required")
	}
	token := rand.Text()
	result, err := s.DB.ExecContext(ctx, `INSERT INTO workspace_invitations (digest,email,expires_at,workspace_id)
 SELECT ?,?,?,workspace_id FROM workspace_members WHERE workspace_id=? AND user_id=? AND role IN ('owner','admin')`, hash(token), strings.ToLower(email), time.Now().Add(7*24*time.Hour).Unix(), workspaceID, actor)
	if err != nil {
		return "", err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return "", err
	}
	if n == 0 {
		return "", ErrForbidden
	}
	return token, nil
}

// Accept requires the email verified by the host's authentication provider.
func (s Store) Accept(ctx context.Context, token, user, verifiedEmail string) (string, error) {
	if user == "" {
		return "", ErrInvitation
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var workspaceID string
	err = tx.QueryRowContext(ctx, `SELECT workspace_id FROM workspace_invitations WHERE digest=? AND email=? AND expires_at>? FOR UPDATE`, hash(token), strings.ToLower(verifiedEmail), time.Now().Unix()).Scan(&workspaceID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrInvitation
	}
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM workspace_invitations WHERE digest=?", hash(token)); err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO workspace_members (workspace_id,user_id,role) VALUES (?,?,'member') ON DUPLICATE KEY UPDATE role=workspace_members.role`, workspaceID, user)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return workspaceID, nil
}
