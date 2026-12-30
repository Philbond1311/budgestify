-- Several Connectors at once, and logins on a page that sends the browser back (ADR 0029).
-- bank_id: the Connector's own id of the bank, to log in to it again; '' for a Connector whose window picks the bank.
ALTER TABLE bank_connections ADD COLUMN bank_id VARCHAR(191) NOT NULL DEFAULT '';
ALTER TABLE hosted_links ADD COLUMN provider VARCHAR(32) NOT NULL DEFAULT 'plaid';
-- The id is the state the provider brings back. token is sealed. connection_id is the connection to log in to again, or
-- the one the login created; done once its outcome was read.
CREATE TABLE bank_logins (
	id VARCHAR(191) NOT NULL PRIMARY KEY,
	user_id VARCHAR(191) NOT NULL REFERENCES users (id) ON DELETE CASCADE,
	provider VARCHAR(32) NOT NULL,
	bank_id VARCHAR(191) NOT NULL,
	token TEXT NOT NULL,
	connection_id VARCHAR(191) REFERENCES bank_connections (id) ON DELETE CASCADE,
	done BOOLEAN NOT NULL,
	created_at BIGINT NOT NULL
);
CREATE INDEX bank_logins_user ON bank_logins (user_id);
