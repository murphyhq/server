-- +goose Up
CREATE TABLE connections (
  id uuid NOT NULL,
  name text NOT NULL,
  type text NOT NULL,
  settings bytea NOT NULL,
  secret text NOT NULL,
  status text NOT NULL,
  problem text NOT NULL,
  checked_at timestamptz,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  CONSTRAINT connections_pkey PRIMARY KEY (id),
  CONSTRAINT connections_name_key UNIQUE (name),
  CONSTRAINT connections_type_key UNIQUE (type),
  CONSTRAINT connections_type_check CHECK (type IN ('email')),
  CONSTRAINT connections_status_check CHECK (status IN ('pending', 'ready', 'failing'))
);
