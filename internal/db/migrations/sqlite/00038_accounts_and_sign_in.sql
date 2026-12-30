-- SQLite migration 00038: media-server sign-in and account management.
-- Every column is nullable or defaulted, so an older binary ignores it.
-- - Sign-in with a media server is off until an operator turns it on. A NULL
--   default role means that sign-in never creates an account. The role store
--   refuses to delete a role that is a default here.
-- - match_usernames lets equal usernames link accounts to media users. It stays
--   on for servers that exist now, because operators with single sign-on rely on
--   it, and is off for servers registered later.
-- - created_by_media_sign_in marks accounts that a media-server sign-in made.
-- - never_match_username keeps an account out of username matching: its name says
--   nothing about who a media user is, because a sign-in made the account or its
--   creator may not read everyone's statistics.
-- - account_media_match_blocks remembers that an account is not the media user
--   with its name on one server, after the link that showed it is gone.
-- - sign_in_authorized_at lets a linked media user sign in as the account. Only
--   code that knows the column sets it, and it counts only while it equals
--   updated_at, so a link written by an older binary never authorizes.
-- - holder_removed_at equals suppressed_at when the account holder, and not an
--   administrator, removed the link.
-- - session_generation ends every earlier session of an account when it rises.
-- - sessions.account_id lets an account list and end its own sessions. The media
--   columns name the identity that signed in, so removing its link ends them.
--   All three stay NULL for sessions without that value.
-- - roles.manage_own_account holds the grant of account.manage.own, on for every
--   role that exists now. It is not a role_permissions row, because an older
--   binary fails on a permission that it does not know, for every account with
--   such a role. role_grants gives newer binaries the complete set.
-- - sign_in_refused_at says that the media user cannot sign in upstream: Bloom
--   disabled or deleted it, is about to, or the server said so. NULL means that it
--   can, as far as Bloom knows. sign_in_confirmed_at is when that was last true.
-- - account_media_users.sign_in_epoch ends the sessions of a media user when it
--   rises. media_servers.sign_in_epoch rises with every change that Bloom makes to a
--   user there, so an answer that was asked for before the change is discarded.

-- +goose Up
-- +goose StatementBegin
ALTER TABLE media_servers ADD COLUMN sign_in_enabled INTEGER NOT NULL DEFAULT 0 CHECK (sign_in_enabled IN (0, 1));
ALTER TABLE media_servers ADD COLUMN sign_in_default_role_id TEXT;
ALTER TABLE media_servers ADD COLUMN match_usernames INTEGER NOT NULL DEFAULT 0 CHECK (match_usernames IN (0, 1));
UPDATE media_servers SET match_usernames = 1;
ALTER TABLE account_media_users ADD COLUMN sign_in_authorized_at TEXT;
ALTER TABLE account_media_users ADD COLUMN holder_removed_at TEXT;
ALTER TABLE account_media_users ADD COLUMN sign_in_confirmed_at TEXT;
ALTER TABLE account_media_users ADD COLUMN sign_in_refused_at TEXT;
ALTER TABLE account_media_users ADD COLUMN sign_in_epoch INTEGER NOT NULL DEFAULT 0;
ALTER TABLE media_servers ADD COLUMN sign_in_epoch INTEGER NOT NULL DEFAULT 0;
ALTER TABLE accounts ADD COLUMN created_by_media_sign_in INTEGER NOT NULL DEFAULT 0 CHECK (created_by_media_sign_in IN (0, 1));
ALTER TABLE accounts ADD COLUMN session_generation INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN account_id TEXT;
ALTER TABLE sessions ADD COLUMN media_server_id TEXT;
ALTER TABLE sessions ADD COLUMN media_user_id TEXT;
ALTER TABLE accounts ADD COLUMN never_match_username INTEGER NOT NULL DEFAULT 0 CHECK (never_match_username IN (0, 1));
-- Whoever redeems an invite picks the media username, so it proves nothing.
UPDATE accounts SET never_match_username = 1
WHERE id IN (SELECT account_id FROM account_media_users WHERE source = 'invite');
CREATE TABLE account_media_match_blocks (
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    media_server_id TEXT NOT NULL REFERENCES media_servers(id) ON DELETE CASCADE,
    PRIMARY KEY (account_id, media_server_id)
) STRICT;
CREATE INDEX sessions_account_id_idx ON sessions (account_id) WHERE account_id IS NOT NULL;
CREATE INDEX sessions_media_user_idx ON sessions (media_server_id, media_user_id) WHERE media_user_id IS NOT NULL;
ALTER TABLE roles ADD COLUMN manage_own_account INTEGER NOT NULL DEFAULT 1 CHECK (manage_own_account IN (0, 1));
CREATE VIEW role_grants AS
SELECT role_id, permission FROM role_permissions
UNION
SELECT id AS role_id, 'account.manage.own' AS permission FROM roles WHERE manage_own_account = 1;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP VIEW role_grants;
ALTER TABLE roles DROP COLUMN manage_own_account;
DROP INDEX sessions_media_user_idx;
DROP INDEX sessions_account_id_idx;
DROP TABLE account_media_match_blocks;
ALTER TABLE accounts DROP COLUMN never_match_username;
ALTER TABLE sessions DROP COLUMN media_user_id;
ALTER TABLE sessions DROP COLUMN media_server_id;
ALTER TABLE sessions DROP COLUMN account_id;
ALTER TABLE accounts DROP COLUMN session_generation;
ALTER TABLE accounts DROP COLUMN created_by_media_sign_in;
ALTER TABLE media_servers DROP COLUMN sign_in_epoch;
ALTER TABLE account_media_users DROP COLUMN sign_in_epoch;
ALTER TABLE account_media_users DROP COLUMN sign_in_refused_at;
ALTER TABLE account_media_users DROP COLUMN sign_in_confirmed_at;
ALTER TABLE account_media_users DROP COLUMN holder_removed_at;
ALTER TABLE account_media_users DROP COLUMN sign_in_authorized_at;
ALTER TABLE media_servers DROP COLUMN match_usernames;
ALTER TABLE media_servers DROP COLUMN sign_in_default_role_id;
ALTER TABLE media_servers DROP COLUMN sign_in_enabled;
-- +goose StatementEnd
