-- +goose Up
-- The deeplinks store and store/subscription became me/credit and
-- me/subscription (docs/api.md §22): saved campaigns follow. Messages have no
-- link of their own, they read the campaign's.
UPDATE campaigns SET link = 'me/credit' WHERE link = 'store';
UPDATE campaigns SET link = 'me/subscription' WHERE link = 'store/subscription';

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
