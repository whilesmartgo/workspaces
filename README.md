# Workspaces

Workspaces with members, roles and email invitations for a [Laravel for Go](https://laravel.com/go/docs) application.

Works on PostgreSQL, MySQL, MariaDB and SQLite.

## Install

```shell
go get github.com/whilesmartgo/workspaces
```

List `workspaces.New()` in `Packages` in `bootstrap/app.go`. It adds its migrations to `migrate`.

## Settings

| Variable | Default | Meaning |
| --- | --- | --- |
| `WORKSPACES_ROLES` | `owner,admin,member` | Roles from most to least powerful. The first is the owner role. |
| `WORKSPACES_MANAGERS` | `owner,admin` | Roles that may invite, change and remove members |
| `WORKSPACES_USER_KEY` | `id` | The type of your users' primary key: `id`, `uuid`, `ulid` or `string` |
| `WORKSPACES_USER_TABLE` | `users` | The users table that members reference. Empty leaves out the foreign key. |
| `WORKSPACES_INVITATION_TTL` | `168h` | How long an invitation link works |

The migrations read the user settings when they first run, so set them before migrating. Changing them later needs a migration of your own.

`Config.AuthorizeOwner` decides whether a user may create a workspace that belongs to something other than themselves, such as an organization. Without it only personal workspaces can be created. `Config.AuthorizeAcceptance` may refuse an invitation, for example when a plan's seats are full.

## Ownership and roles

A workspace belongs to an owner record: the user for a personal workspace, or a record of your application. Separately, exactly one member holds the owner role.

- The owner role moves only with `Transfer`, which gives the previous owner the next role down.
- The owner can't leave, be removed or be demoted until they transfer.
- Managers change and remove members whose role is below their own, and grant roles no higher than their own.
- Any member may leave.
- Only the owner deletes the workspace.

Someone who isn't a member gets `ErrNotFound` for a workspace, the same as for one that doesn't exist.

## Invitations

```go
invitation, token, err := workspaces.From(r).Invite(r, actor, workspaceID, "dan@example.com", "member")
```

Put `token` in the link you email, or listen for the `workspaces.Invited` event, which carries it. Only a digest of the token is stored. Inviting an address again replaces its pending invitation, so only the newest link works.

To accept, pass the signed-in user as your authentication knows them:

```go
member, err := w.Accept(r, token, workspaces.Principal{UserID: id, Email: email, EmailVerified: verified})
```

The email must be verified and match the invitation. Each invitation works once. Someone who is already a member keeps their role. `Peek` shows which workspace a token is for before the user signs in, and `Decline` and `Revoke` end an invitation.

## Events

`Created`, `Joined`, `Left`, `Transferred` and `Invited` are dispatched inside the change's transaction.

## Errors

Handlers may return the errors with `web.Fail`. They answer with [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457) problem details whose `code` is stable: `workspace_not_found`, `workspace_forbidden`, `workspace_owner_required`, `workspace_member_not_found`, `invitation_invalid`, `email_unverified` and `invalid_workspace_input`.

## Tests

`go test ./...` runs on SQLite in memory. `make test` runs the suite on SQLite, PostgreSQL 17 and MySQL 8.4 in Docker.
