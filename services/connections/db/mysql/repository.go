package mysql

import (
	"context"
	"embed"
	"fmt"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/murphyhq/server"
	murphymysql "github.com/murphyhq/server/internal/mysql"
	"github.com/murphyhq/server/internal/tracer"
)

//go:embed migrations/*.sql
var migrations embed.FS

type Repository struct {
	*murphymysql.Database[struct{}]
	queries *Queries
}

func Open(ctx context.Context, url string) (*Repository, error) {
	db, err := murphymysql.OpenDatabase(ctx, murphymysql.DatabaseConfig[struct{}]{
		URL:        url,
		Service:    "connections",
		Migrations: migrations,
		Tx:         func(tx murphymysql.DBTX) struct{} { return struct{}{} },
	})
	if err != nil {
		return nil, err
	}
	return &Repository{Database: db, queries: New(db.DB())}, nil
}

func (r *Repository) CreateConnection(ctx context.Context, connection *murphy.Connection) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	settings, err := encodeSettings(connection)
	if err != nil {
		return err
	}
	return murphymysql.Error("connection", r.queries.CreateConnection(ctx, CreateConnectionParams{
		ID: connection.GetId(), Name: connection.GetName(), Type: connection.GetType().Text(), Settings: settings,
		Secret: connection.GetSecret(), Status: connection.GetStatus().Text(),
		CreatedAt: connection.GetCreatedAt().AsTime(), UpdatedAt: connection.GetUpdatedAt().AsTime(),
	}))
}

func (r *Repository) GetConnection(ctx context.Context, id string) (_ *murphy.Connection, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	row, err := r.queries.GetConnection(ctx, id)
	if err != nil {
		return nil, murphymysql.Error("connection", err)
	}
	return toConnection(row)
}

func (r *Repository) ListConnections(ctx context.Context, before string, limit int) (_ []*murphy.Connection, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.ListConnections(ctx, ListConnectionsParams{Before: before, Limit: int32(limit)})
	if err != nil {
		return nil, murphymysql.Error("connection", err)
	}
	return toConnections(rows)
}

func (r *Repository) AllConnections(ctx context.Context) (_ []*murphy.Connection, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.AllConnections(ctx)
	if err != nil {
		return nil, murphymysql.Error("connection", err)
	}
	return toConnections(rows)
}

func (r *Repository) UpdateConnection(ctx context.Context, connection *murphy.Connection) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	settings, err := encodeSettings(connection)
	if err != nil {
		return err
	}
	rows, err := r.queries.UpdateConnection(ctx, UpdateConnectionParams{
		ID: connection.GetId(), Name: connection.GetName(), Type: connection.GetType().Text(), Settings: settings,
		Secret: connection.GetSecret(), Status: connection.GetStatus().Text(), UpdatedAt: connection.GetUpdatedAt().AsTime(),
	})
	return murphymysql.Changed("connection", rows, err)
}

func (r *Repository) DeleteConnection(ctx context.Context, id string) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	rows, err := r.queries.DeleteConnection(ctx, id)
	return murphymysql.Changed("connection", rows, err)
}

func (r *Repository) RecordCheck(ctx context.Context, connection *murphy.Connection) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	checked := connection.GetCheckedAt().AsTime()
	return murphymysql.Error("connection", r.queries.RecordCheck(ctx, RecordCheckParams{
		ID: connection.GetId(), Status: connection.GetStatus().Text(), Problem: connection.GetProblem(),
		CheckedAt: &checked, UpdatedAt: connection.GetUpdatedAt().AsTime(),
	}))
}

func encodeSettings(connection *murphy.Connection) ([]byte, error) {
	settings, err := proto.Marshal(&murphy.Connection{Settings: connection.GetSettings()})
	if err != nil {
		return nil, fmt.Errorf("encode the connection's settings: %w", err)
	}
	return settings, nil
}

func toConnections(rows []Connection) ([]*murphy.Connection, error) {
	out := make([]*murphy.Connection, len(rows))
	for i, row := range rows {
		connection, err := toConnection(row)
		if err != nil {
			return nil, err
		}
		out[i] = connection
	}
	return out, nil
}

func toConnection(row Connection) (*murphy.Connection, error) {
	connection := &murphy.Connection{}
	if err := proto.Unmarshal(row.Settings, connection); err != nil {
		return nil, fmt.Errorf("decode the connection's settings: %w", err)
	}
	connection.Id, connection.Name, connection.Secret, connection.Problem = row.ID, row.Name, row.Secret, row.Problem
	connection.Type, connection.Status = murphy.ConnectionTypeFromText(row.Type), murphy.ConnectionStatusFromText(row.Status)
	connection.CreatedAt, connection.UpdatedAt = timestamppb.New(row.CreatedAt), timestamppb.New(row.UpdatedAt)
	if row.CheckedAt != nil {
		connection.CheckedAt = timestamppb.New(*row.CheckedAt)
	}
	return connection, nil
}
