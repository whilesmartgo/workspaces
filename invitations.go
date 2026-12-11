package workspaces

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/mail"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
)

// Invitation asks someone, by email address, to join a workspace.
type Invitation struct {
	ID          string     `json:"id" db:",ulid"`
	WorkspaceID string     `json:"workspace_id"`
	Email       string     `json:"email"`
	Role        string     `json:"role"`
	InvitedBy   string     `json:"invited_by"`
	TokenDigest string     `json:"-"`
	ExpiresAt   time.Time  `json:"expires_at"`
	AcceptedAt  *time.Time `json:"accepted_at"`
	DeclinedAt  *time.Time `json:"declined_at"`
	RevokedAt   *time.Time `json:"revoked_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// TableName names the invitations table.
func (Invitation) TableName() string { return "workspace_invitations" }

// Invited is dispatched after an invitation is created or resent, with the
// token for the link. Listen for it to send the email.
type Invited struct {
	Invitation Invitation
	Token      string
}

// Invite asks email to join workspace id with role. Managers may invite to
// roles no higher than their own, never the owner role. Inviting an address
// with a pending invitation replaces it, so only the newest link works.
// The returned token goes in the link; only its digest is stored.
func (w *Workspaces) Invite(ctx context.Context, actor, id, email, role string) (Invitation, string, error) {
	email, ok := normalEmail(email)
	if !ok || !slices.Contains(w.cfg.Roles, role) {
		return Invitation{}, "", ErrInput
	}
	if role == w.ownerRole() {
		return Invitation{}, "", ErrOwner
	}
	var invitation Invitation
	var token string
	err := db.Transaction(ctx, func(ctx context.Context) error {
		acting, err := w.member(ctx, id, actor, true)
		if errors.Is(err, ErrMember) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !w.manages(acting.Role) || w.above(role, acting.Role) {
			return ErrForbidden
		}
		now := date.Now(ctx)
		if _, err := pending(ctx, now).Where("workspace_id", "=", id).Where("email", "=", email).
			Update(ctx, db.Values{"revoked_at": now, "updated_at": now}); err != nil {
			return err
		}
		var secret string
		invitation, secret = Invitation{
			WorkspaceID: id, Email: email, Role: role, InvitedBy: actor,
			ExpiresAt: now.Add(w.cfg.InvitationTTL),
		}, rand.Text()
		invitation.TokenDigest = digest(secret)
		if err := model.Create(ctx, &invitation); err != nil {
			return err
		}
		token = strings.ToLower(invitation.ID) + "_" + strings.ToLower(secret)

		return event.Dispatch(ctx, Invited{Invitation: invitation, Token: token})
	})
	if err != nil {
		return Invitation{}, "", err
	}

	return invitation, token, nil
}

// Invitations returns workspace id's pending invitations to a manager.
func (w *Workspaces) Invitations(ctx context.Context, actor, id string) ([]Invitation, error) {
	if err := w.requireManager(ctx, id, actor); err != nil {
		return nil, err
	}

	return pending(ctx, date.Now(ctx)).Where("workspace_id", "=", id).OrderBy("created_at").Get(ctx)
}

// Revoke cancels a pending invitation. Managers of its workspace may revoke.
func (w *Workspaces) Revoke(ctx context.Context, actor, invitationID string) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		now := date.Now(ctx)
		invitation, err := pending(ctx, now).Where("id", "=", strings.ToUpper(invitationID)).LockForUpdate().First(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInvitation
		}
		if err != nil {
			return err
		}
		if err := w.requireManager(ctx, invitation.WorkspaceID, actor); err != nil {
			if errors.Is(err, ErrNotFound) {
				return ErrInvitation
			}

			return err
		}

		return model.Update(ctx, &invitation, db.Values{"revoked_at": now})
	})
}

// Peek returns the pending invitation a token belongs to, so the
// application can show which workspace it is for before the user signs in.
func (w *Workspaces) Peek(ctx context.Context, token string) (Invitation, Workspace, error) {
	invitation, err := w.redeemable(ctx, token, false)
	if err != nil {
		return Invitation{}, Workspace{}, err
	}
	workspace, err := model.Find[Workspace](ctx, invitation.WorkspaceID)

	return invitation, workspace, err
}

// Accept makes principal a member with the invitation's role. Their email
// must be verified and match the invitation. Each invitation works once. A
// principal who is already a member keeps their current role.
func (w *Workspaces) Accept(ctx context.Context, token string, principal Principal) (Member, error) {
	var joined Member
	err := db.Transaction(ctx, func(ctx context.Context) error {
		invitation, err := w.claim(ctx, token, principal)
		if err != nil {
			return err
		}
		if w.cfg.AuthorizeAcceptance != nil {
			if err := w.cfg.AuthorizeAcceptance(ctx, invitation, principal); err != nil {
				return err
			}
		}
		now := date.Now(ctx)
		if err := model.Update(ctx, &invitation, db.Values{"accepted_at": now}); err != nil {
			return err
		}
		existing, err := w.member(ctx, invitation.WorkspaceID, principal.UserID, true)
		if err == nil {
			joined = existing

			return nil
		}
		if !errors.Is(err, ErrMember) {
			return err
		}
		joined = Member{WorkspaceID: invitation.WorkspaceID, UserID: principal.UserID, Role: invitation.Role}
		if err := model.Create(ctx, &joined); err != nil {
			return err
		}

		return event.Dispatch(ctx, Joined{Member: joined})
	})

	return joined, err
}

// Decline turns an invitation down. Like Accept, it needs the verified
// email the invitation was sent to.
func (w *Workspaces) Decline(ctx context.Context, token string, principal Principal) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		invitation, err := w.claim(ctx, token, principal)
		if err != nil {
			return err
		}

		return model.Update(ctx, &invitation, db.Values{"declined_at": date.Now(ctx)})
	})
}

func (w *Workspaces) claim(ctx context.Context, token string, principal Principal) (Invitation, error) {
	if principal.UserID == "" {
		return Invitation{}, ErrInvitation
	}
	if !principal.EmailVerified {
		return Invitation{}, ErrUnverified
	}
	invitation, err := w.redeemable(ctx, token, true)
	if err != nil {
		return Invitation{}, err
	}
	email, ok := normalEmail(principal.Email)
	if !ok || subtle.ConstantTimeCompare([]byte(email), []byte(invitation.Email)) != 1 {
		return Invitation{}, ErrInvitation
	}

	return invitation, nil
}

func (w *Workspaces) redeemable(ctx context.Context, token string, lock bool) (Invitation, error) {
	id, secret, ok := strings.Cut(token, "_")
	if !ok || len(id) != 26 || len(secret) != 26 {
		return Invitation{}, ErrInvitation
	}
	query := pending(ctx, date.Now(ctx)).Where("id", "=", strings.ToUpper(id))
	if lock {
		query = query.LockForUpdate()
	}
	invitation, err := query.First(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return Invitation{}, ErrInvitation
	}
	if err != nil {
		return Invitation{}, err
	}
	if subtle.ConstantTimeCompare([]byte(digest(strings.ToUpper(secret))), []byte(invitation.TokenDigest)) != 1 {
		return Invitation{}, ErrInvitation
	}

	return invitation, nil
}

func pending(_ context.Context, now time.Time) *model.Builder[Invitation] {
	return model.Query[Invitation]().
		WhereNull("accepted_at").
		WhereNull("declined_at").
		WhereNull("revoked_at").
		Where("expires_at", ">", now)
}

func digest(secret string) string {
	sum := sha256.Sum256([]byte(secret))

	return hex.EncodeToString(sum[:])
}

func normalEmail(value string) (string, bool) {
	value = strings.TrimSpace(value)
	address, err := mail.ParseAddress(value)
	if err != nil || address.Address != value || len(value) > 255 {
		return "", false
	}

	return strings.ToLower(value), true
}
