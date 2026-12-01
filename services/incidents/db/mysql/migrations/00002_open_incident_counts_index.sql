-- +goose Up
CREATE INDEX incidents_status_service_id_idx ON incidents (status, service_id);

-- +goose Down
DROP INDEX incidents_status_service_id_idx ON incidents;
