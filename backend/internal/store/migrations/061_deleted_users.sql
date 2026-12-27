-- A deleted User keeps a row with only their name: the Shared lines and the History of a Household name them as author.
ALTER TABLE users ADD COLUMN deleted_at BIGINT;
