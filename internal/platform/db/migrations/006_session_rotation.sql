-- +goose Up
-- Refresh token rotation (docs/plan.md §7.1): from now on sessions.token_hash is
-- the hash of the CURRENT refresh token.
ALTER TABLE sessions ADD COLUMN prev_token_hash BLOB;    -- hash of the refresh token just before the last rotation
ALTER TABLE sessions ADD COLUMN rotated_at      INTEGER; -- last rotation (epoch millis); NULL = never rotated
CREATE INDEX sessions_prev_token ON sessions(prev_token_hash);

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
