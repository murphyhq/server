-- +goose Up
CREATE TABLE connections (
  id CHAR(36) NOT NULL,
  name VARCHAR(255) NOT NULL,
  type VARCHAR(32) NOT NULL,
  settings BLOB NOT NULL,
  secret TEXT NOT NULL,
  status VARCHAR(16) NOT NULL,
  problem TEXT NOT NULL,
  checked_at DATETIME(6),
  created_at DATETIME(6) NOT NULL,
  updated_at DATETIME(6) NOT NULL,
  CONSTRAINT connections_pkey PRIMARY KEY (id),
  CONSTRAINT connections_name_key UNIQUE (name),
  CONSTRAINT connections_type_key UNIQUE (type),
  CONSTRAINT connections_type_check CHECK (type IN ('email')),
  CONSTRAINT connections_status_check CHECK (status IN ('pending', 'ready', 'failing'))
) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;
