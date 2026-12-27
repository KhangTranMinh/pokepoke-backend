-- +goose Up
-- The feature flag inapp became inapp_message (docs/api.md §13.1). Its settings
-- follow, so nobody has to switch it on again.
UPDATE feature_flags SET key = 'inapp_message' WHERE key = 'inapp';
UPDATE feature_flag_users SET key = 'inapp_message' WHERE key = 'inapp';
UPDATE feature_flag_history SET key = 'inapp_message' WHERE key = 'inapp';

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
