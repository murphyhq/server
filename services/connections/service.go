package connections

import (
	"context"
	"fmt"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/internal/pagination"
	"github.com/murphyhq/server/internal/telemetry"
	"github.com/murphyhq/server/internal/tracer"
)

type Repository interface {
	CreateConnection(ctx context.Context, connection *murphy.Connection) error
	GetConnection(ctx context.Context, id string) (*murphy.Connection, error)
	ListConnections(ctx context.Context, before string, limit int) ([]*murphy.Connection, error)
	AllConnections(ctx context.Context) ([]*murphy.Connection, error)
	UpdateConnection(ctx context.Context, connection *murphy.Connection) error
	DeleteConnection(ctx context.Context, id string) error
	RecordCheck(ctx context.Context, connection *murphy.Connection) error
}

type Service struct {
	repo Repository
}

func New(repo Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) CreateConnection(ctx context.Context, in *murphy.Connection) (_ *murphy.Connection, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	now := murphy.Now()
	connection := settled(in, murphy.NewID(), now)
	connection.CreatedAt = now
	ctx = span.Set(ctx, telemetry.WithField("connection.id", connection.GetId()))
	if err := connection.Validate(); err != nil {
		return nil, err
	}
	if err := s.repo.CreateConnection(ctx, connection); err != nil {
		return nil, fmt.Errorf("create connection: %w", err)
	}
	return connection, nil
}

func (s *Service) GetConnection(ctx context.Context, id string) (_ *murphy.Connection, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("connection.id", id))
	defer span.End(&err)

	connection, err := s.repo.GetConnection(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get connection: %w", err)
	}
	return connection, nil
}

func (s *Service) ListConnections(ctx context.Context, page pagination.Page) (_ []*murphy.Connection, _ string, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	window, err := pagination.Resolve(page)
	if err != nil {
		return nil, "", err
	}
	connections, err := s.repo.ListConnections(ctx, window.Before, window.Rows())
	if err != nil {
		return nil, "", fmt.Errorf("list connections: %w", err)
	}
	items, next := pagination.Trim(connections, window)
	return items, next, nil
}

func (s *Service) UpdateConnection(ctx context.Context, in *murphy.Connection) (_ *murphy.Connection, err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("connection.id", in.GetId()))
	defer span.End(&err)

	current, err := s.GetConnection(ctx, in.GetId())
	if err != nil {
		return nil, err
	}
	connection := settled(in, current.GetId(), murphy.Now())
	connection.CreatedAt = current.GetCreatedAt()
	if err := connection.Validate(); err != nil {
		return nil, err
	}
	if err := s.repo.UpdateConnection(ctx, connection); err != nil {
		return nil, fmt.Errorf("update connection: %w", err)
	}
	return connection, nil
}

func (s *Service) DeleteConnection(ctx context.Context, id string) (err error) {
	ctx, span := tracer.Span(ctx)
	ctx = span.Set(ctx, telemetry.WithField("connection.id", id))
	defer span.End(&err)

	if err := s.repo.DeleteConnection(ctx, id); err != nil {
		return fmt.Errorf("delete connection: %w", err)
	}
	return nil
}

func settled(in *murphy.Connection, id string, now *timestamppb.Timestamp) *murphy.Connection {
	return &murphy.Connection{
		Id: id, Name: in.GetName(), Type: in.GetType(), Settings: in.GetSettings(), Secret: in.GetSecret(),
		Status: murphy.ConnectionStatus_CONNECTION_STATUS_PENDING, UpdatedAt: now,
	}
}
