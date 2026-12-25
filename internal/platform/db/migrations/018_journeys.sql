-- +goose Up
-- User journeys (docs/plan.md §13.8) and the demo data of local / dev. A demo
-- row is flagged: other admin pages leave it out, and the triggers below keep a
-- demo account from ever signing in. Older binaries never write the columns, so
-- everything they add stays demo = 0.
ALTER TABLE users ADD COLUMN demo INTEGER NOT NULL DEFAULT 0;
ALTER TABLE events ADD COLUMN demo INTEGER NOT NULL DEFAULT 0;
ALTER TABLE client_installations ADD COLUMN demo INTEGER NOT NULL DEFAULT 0;

CREATE INDEX users_demo ON users(id) WHERE demo = 1;
CREATE INDEX events_demo ON events(occurred_at) WHERE demo = 1;
CREATE INDEX client_installations_demo ON client_installations(installation_id) WHERE demo = 1;
-- The devices of one account, on the profile (also the ON DELETE SET NULL of users).
CREATE INDEX client_installations_user ON client_installations(user_id);

-- +goose StatementBegin
CREATE TRIGGER demo_user_has_no_identity BEFORE INSERT ON user_identities
WHEN (SELECT demo FROM users WHERE id = NEW.user_id) = 1
BEGIN
  SELECT RAISE(ABORT, 'a demo account can not sign in');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER demo_user_has_no_session BEFORE INSERT ON sessions
WHEN (SELECT demo FROM users WHERE id = NEW.user_id) = 1
BEGIN
  SELECT RAISE(ABORT, 'a demo account can not sign in');
END;
-- +goose StatementEnd

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
