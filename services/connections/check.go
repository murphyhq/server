package connections

import (
	"context"
	"fmt"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/internal/telemetry"
	"github.com/murphyhq/server/internal/tracer"
)

type Secrets interface {
	Read(ctx context.Context, reference string) (string, error)
}

type Connector interface {
	Use(ctx context.Context, connection *murphy.Connection, secret string) error
	Stop()
}

type Check struct {
	repo       Repository
	secrets    Secrets
	connectors map[murphy.ConnectionType]Connector
}

func NewCheck(repo Repository, secrets Secrets, connectors map[murphy.ConnectionType]Connector) *Check {
	return &Check{repo: repo, secrets: secrets, connectors: connectors}
}

func (c *Check) Run(ctx context.Context) (err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	all, err := c.repo.AllConnections(ctx)
	if err != nil {
		return fmt.Errorf("list connections: %w", err)
	}
	ofType := map[murphy.ConnectionType]*murphy.Connection{}
	for _, connection := range all {
		ofType[connection.GetType()] = connection
	}
	for kind, connector := range c.connectors {
		connection, found := ofType[kind]
		if !found {
			connector.Stop()
			continue
		}
		connection.Status, connection.Problem, connection.CheckedAt = murphy.ConnectionStatus_CONNECTION_STATUS_READY, "", murphy.Now()
		if problem := c.try(ctx, connector, connection); problem != nil {
			connection.Status, connection.Problem = murphy.ConnectionStatus_CONNECTION_STATUS_FAILING, problem.Error()
			span.Set(ctx, telemetry.WithField("connection.problem", connection.GetProblem()))
		}
		if err := c.repo.RecordCheck(ctx, connection); err != nil {
			return fmt.Errorf("record the connection's check: %w", err)
		}
	}
	return nil
}

func (c *Check) try(ctx context.Context, connector Connector, connection *murphy.Connection) error {
	var secret string
	if connection.GetSecret() != "" {
		read, err := c.secrets.Read(ctx, connection.GetSecret())
		if err != nil {
			return fmt.Errorf("couldn't read the secret: %w", err)
		}
		secret = read
	}
	return connector.Use(ctx, connection, secret)
}

type RefusedError struct {
	Reason string
}

func (e *RefusedError) Error() string {
	return e.Reason
}
