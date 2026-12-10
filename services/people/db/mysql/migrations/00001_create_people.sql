-- +goose Up
CREATE TABLE users (
  id CHAR(36) NOT NULL,
  name VARCHAR(255) COLLATE utf8mb4_0900_ai_ci NOT NULL,
  email VARCHAR(320) COLLATE utf8mb4_0900_ai_ci NOT NULL,
  time_zone VARCHAR(64) NOT NULL,
  status VARCHAR(16) NOT NULL,
  role VARCHAR(16) NOT NULL,
  created_at DATETIME(6) NOT NULL,
  updated_at DATETIME(6) NOT NULL,
  CONSTRAINT users_pkey PRIMARY KEY (id),
  CONSTRAINT users_email_key UNIQUE (email),
  CONSTRAINT users_status_check CHECK (status IN ('active', 'deactivated')),
  CONSTRAINT users_role_check CHECK (role IN ('admin', 'member'))
) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;

CREATE TABLE contact_methods (
  id CHAR(36) NOT NULL,
  user_id CHAR(36) NOT NULL,
  type VARCHAR(16) NOT NULL,
  address VARCHAR(2048) NOT NULL,
  push_platform VARCHAR(16),
  created_at DATETIME(6) NOT NULL,
  updated_at DATETIME(6) NOT NULL,
  disabled_at DATETIME(6) NULL,
  disabled_reason TEXT NULL,
  CONSTRAINT contact_methods_pkey PRIMARY KEY (id),
  CONSTRAINT contact_methods_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
  CONSTRAINT contact_methods_type_check CHECK (type IN ('email', 'sms', 'voice', 'webhook', 'push')),
  CONSTRAINT contact_methods_push_platform_check CHECK ((type = 'push' AND COALESCE(push_platform, '') IN ('ios', 'android')) OR (type <> 'push' AND push_platform IS NULL))
) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;

CREATE FULLTEXT INDEX users_name_email_ngram_idx ON users (name, email) WITH PARSER ngram;
CREATE INDEX contact_methods_user_id_id_idx ON contact_methods (user_id, id);

CREATE TABLE notification_rules (
  id CHAR(36) NOT NULL,
  user_id CHAR(36) NOT NULL,
  urgency VARCHAR(16) NOT NULL,
  position INT NOT NULL,
  contact_method_id CHAR(36) NOT NULL,
  delay_seconds INT NOT NULL,
  created_at DATETIME(6) NOT NULL,
  CONSTRAINT notification_rules_pkey PRIMARY KEY (id),
  CONSTRAINT notification_rules_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
  CONSTRAINT notification_rules_contact_method_id_fkey FOREIGN KEY (contact_method_id) REFERENCES contact_methods (id) ON DELETE CASCADE,
  CONSTRAINT notification_rules_urgency_check CHECK (urgency IN ('high', 'low')),
  CONSTRAINT notification_rules_delay_seconds_check CHECK (delay_seconds >= 0),
  CONSTRAINT notification_rules_user_id_urgency_position_key UNIQUE (user_id, urgency, position)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;

CREATE TABLE notification_preferences (
  id CHAR(36) NOT NULL,
  user_id CHAR(36) NOT NULL,
  kind VARCHAR(32) NOT NULL,
  push BOOLEAN NOT NULL,
  email BOOLEAN NOT NULL,
  webhook BOOLEAN NOT NULL,
  created_at DATETIME(6) NOT NULL,
  updated_at DATETIME(6) NOT NULL,
  CONSTRAINT notification_preferences_pkey PRIMARY KEY (id),
  CONSTRAINT notification_preferences_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
  CONSTRAINT notification_preferences_kind_check CHECK (kind IN ('incident_updates', 'shift_reminders', 'covers')),
  CONSTRAINT notification_preferences_user_id_kind_key UNIQUE (user_id, kind)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;

CREATE TABLE teams (
  id CHAR(36) NOT NULL,
  name VARCHAR(255) NOT NULL,
  created_at DATETIME(6) NOT NULL,
  updated_at DATETIME(6) NOT NULL,
  CONSTRAINT teams_pkey PRIMARY KEY (id),
  CONSTRAINT teams_name_key UNIQUE (name)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;

CREATE TABLE team_memberships (
  id CHAR(36) NOT NULL,
  team_id CHAR(36) NOT NULL,
  user_id CHAR(36) NOT NULL,
  role VARCHAR(16) NOT NULL,
  created_at DATETIME(6) NOT NULL,
  updated_at DATETIME(6) NOT NULL,
  CONSTRAINT team_memberships_pkey PRIMARY KEY (id),
  CONSTRAINT team_memberships_team_id_user_id_key UNIQUE (team_id, user_id),
  CONSTRAINT team_memberships_team_id_fkey FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE CASCADE,
  CONSTRAINT team_memberships_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
  CONSTRAINT team_memberships_role_check CHECK (role IN ('manager', 'responder', 'observer'))
) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;

CREATE INDEX team_memberships_user_id_idx ON team_memberships (user_id);

CREATE TABLE identities (
  id CHAR(36) NOT NULL,
  user_id CHAR(36) NOT NULL,
  issuer VARCHAR(512) NOT NULL,
  subject VARCHAR(255) NOT NULL,
  created_at DATETIME(6) NOT NULL,
  updated_at DATETIME(6) NOT NULL,
  CONSTRAINT identities_pkey PRIMARY KEY (id),
  CONSTRAINT identities_issuer_subject_key UNIQUE (issuer, subject),
  CONSTRAINT identities_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;

CREATE INDEX identities_user_id_idx ON identities (user_id);

CREATE TABLE sessions (
  id CHAR(36) NOT NULL,
  user_id CHAR(36) NOT NULL,
  token_hash VARBINARY(32) NOT NULL,
  client VARCHAR(16) NOT NULL,
  expires_at DATETIME(6) NOT NULL,
  renewable_until DATETIME(6) NOT NULL,
  revoked_at DATETIME(6),
  created_at DATETIME(6) NOT NULL,
  updated_at DATETIME(6) NOT NULL,
  CONSTRAINT sessions_pkey PRIMARY KEY (id),
  CONSTRAINT sessions_token_hash_key UNIQUE (token_hash),
  CONSTRAINT sessions_client_check CHECK (client IN ('browser', 'app', 'token')),
  CONSTRAINT sessions_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;

CREATE INDEX sessions_user_id_idx ON sessions (user_id);

CREATE TABLE sign_ins (
  id CHAR(36) NOT NULL,
  state_hash VARBINARY(32) NOT NULL,
  nonce VARCHAR(64) NOT NULL,
  verifier VARCHAR(128) NOT NULL,
  return_to VARCHAR(2048),
  code_challenge VARCHAR(128),
  expires_at DATETIME(6) NOT NULL,
  used_at DATETIME(6),
  created_at DATETIME(6) NOT NULL,
  updated_at DATETIME(6) NOT NULL,
  CONSTRAINT sign_ins_pkey PRIMARY KEY (id),
  CONSTRAINT sign_ins_state_hash_key UNIQUE (state_hash)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;

CREATE INDEX sign_ins_expires_at_idx ON sign_ins (expires_at);

CREATE TABLE one_time_codes (
  id CHAR(36) NOT NULL,
  code_hash VARBINARY(32) NOT NULL,
  user_id CHAR(36) NOT NULL,
  purpose VARCHAR(32) NOT NULL,
  code_challenge VARCHAR(128),
  expires_at DATETIME(6) NOT NULL,
  used_at DATETIME(6),
  created_at DATETIME(6) NOT NULL,
  updated_at DATETIME(6) NOT NULL,
  CONSTRAINT one_time_codes_pkey PRIMARY KEY (id),
  CONSTRAINT one_time_codes_code_hash_key UNIQUE (code_hash),
  CONSTRAINT one_time_codes_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
  CONSTRAINT one_time_codes_purpose_check CHECK (purpose IN ('app_sign_in', 'connect', 'set_password'))
) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;

CREATE INDEX one_time_codes_user_id_idx ON one_time_codes (user_id);

CREATE TABLE passwords (
  id CHAR(36) NOT NULL,
  user_id CHAR(36) NOT NULL,
  hash TEXT NOT NULL,
  created_at DATETIME(6) NOT NULL,
  updated_at DATETIME(6) NOT NULL,
  CONSTRAINT passwords_pkey PRIMARY KEY (id),
  CONSTRAINT passwords_user_id_key UNIQUE (user_id),
  CONSTRAINT passwords_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;

CREATE TABLE service_accounts (
  id CHAR(36) NOT NULL,
  name VARCHAR(255) NOT NULL,
  created_at DATETIME(6) NOT NULL,
  updated_at DATETIME(6) NOT NULL,
  CONSTRAINT service_accounts_pkey PRIMARY KEY (id),
  CONSTRAINT service_accounts_name_key UNIQUE (name)
) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;

CREATE TABLE api_tokens (
  id CHAR(36) NOT NULL,
  service_account_id CHAR(36) NOT NULL,
  name VARCHAR(255) NOT NULL,
  token_hash VARBINARY(32) NOT NULL,
  expires_at DATETIME(6),
  last_used_at DATETIME(6),
  created_at DATETIME(6) NOT NULL,
  updated_at DATETIME(6) NOT NULL,
  CONSTRAINT api_tokens_pkey PRIMARY KEY (id),
  CONSTRAINT api_tokens_token_hash_key UNIQUE (token_hash),
  CONSTRAINT api_tokens_service_account_id_fkey FOREIGN KEY (service_account_id) REFERENCES service_accounts (id) ON DELETE CASCADE
) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;

CREATE INDEX api_tokens_service_account_id_id_idx ON api_tokens (service_account_id, id);
