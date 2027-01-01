-- +goose Up
-- Accounts of /admin besides the one of the environment file. Each opens one
-- area of the dashboard (internal/admin/sharedui/menu).
CREATE TABLE admin_staff (
  username      TEXT    PRIMARY KEY,
  area          TEXT    NOT NULL,
  password_hash TEXT    NOT NULL,
  created_at    INTEGER NOT NULL,
  created_by    TEXT    NOT NULL
) STRICT;

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
