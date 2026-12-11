CREATE TABLE IF NOT EXISTS workspaces (
    id VARBINARY(255) PRIMARY KEY,
    owner_type VARBINARY(255) NOT NULL,
    owner_id VARBINARY(255) NOT NULL,
    name TEXT NOT NULL,
    INDEX workspaces_by_owner (owner_type,owner_id)
) ENGINE=InnoDB;
CREATE TABLE IF NOT EXISTS workspace_members (
    workspace_id VARBINARY(255) NOT NULL,
    FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    user_id VARBINARY(255) NOT NULL,
    role VARCHAR(16) NOT NULL CHECK (role IN ('owner','admin','member')),
    PRIMARY KEY (workspace_id,user_id)
) ENGINE=InnoDB;
CREATE TABLE IF NOT EXISTS workspace_invitations (
    digest VARBINARY(64) PRIMARY KEY,
    workspace_id VARBINARY(255) NOT NULL,
    FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    email VARBINARY(320) NOT NULL,
    expires_at BIGINT NOT NULL
) ENGINE=InnoDB;
