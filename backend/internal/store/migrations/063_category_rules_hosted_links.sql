-- A personal rule that shares may start from the category a line has, or any category under it (ADR 0011 amendment).
ALTER TABLE categorisation_rules ADD COLUMN from_category_id VARCHAR(191) REFERENCES categories (id) ON DELETE CASCADE;
-- Link flows opened on the provider's own page (ADR 0008 amendment). link_token is sealed. connection_id is the
-- connection to update, or the one the flow created; done once its outcome was read.
CREATE TABLE hosted_links (
	id VARCHAR(191) NOT NULL PRIMARY KEY,
	user_id VARCHAR(191) NOT NULL REFERENCES users (id) ON DELETE CASCADE,
	link_token TEXT NOT NULL,
	connection_id VARCHAR(191) REFERENCES bank_connections (id) ON DELETE CASCADE,
	add_investments BOOLEAN NOT NULL,
	done BOOLEAN NOT NULL,
	created_at BIGINT NOT NULL
);
CREATE INDEX hosted_links_user ON hosted_links (user_id);
