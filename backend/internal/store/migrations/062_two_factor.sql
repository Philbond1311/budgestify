-- Two-factor (ADR 0028). secret is sealed; confirmed_at is NULL until a first code proves the authenticator app has it.
-- last_step is the time step of the last code used: a code works once.
CREATE TABLE two_factors (
	user_id VARCHAR(191) PRIMARY KEY REFERENCES users (id),
	secret TEXT NOT NULL,
	confirmed_at BIGINT,
	last_step BIGINT NOT NULL DEFAULT 0
);
CREATE TABLE recovery_codes (
	user_id VARCHAR(191) NOT NULL REFERENCES users (id),
	code_hash VARCHAR(191) NOT NULL,
	PRIMARY KEY (user_id, code_hash)
);
