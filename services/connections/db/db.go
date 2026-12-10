package db

import (
	"context"
	"errors"
	"strings"

	"github.com/murphyhq/server/services/connections"
	"github.com/murphyhq/server/services/connections/db/mysql"
	"github.com/murphyhq/server/services/connections/db/postgres"
)

type Storage interface {
	connections.Repository
	Migrate(ctx context.Context) error
	Ping(ctx context.Context) error
	Close()
}

func Open(ctx context.Context, url string) (Storage, error) {
	scheme, _, _ := strings.Cut(url, "://")
	switch scheme {
	case "postgres", "postgresql":
		engine, err := postgres.Open(ctx, url)
		if err != nil {
			return nil, err
		}
		return engine, nil
	case "mysql":
		engine, err := mysql.Open(ctx, url)
		if err != nil {
			return nil, err
		}
		return engine, nil
	default:
		return nil, errors.New("unsupported database")
	}
}
