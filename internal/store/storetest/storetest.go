// Package storetest starts a disposable PostgreSQL for tests. It needs Docker.
package storetest

import (
	"context"
	"fmt"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/lbernardo/k12r/internal/store"
)

// Start runs PostgreSQL 17 in a container and returns a migrated Store and a
// function that closes it and removes the container.
func Start(ctx context.Context) (*store.Store, func(), error) {
	pg, err := postgres.Run(ctx, "postgres:17-alpine",
		postgres.WithDatabase("k12r"),
		postgres.WithUsername("k12r"),
		postgres.WithPassword("k12r"),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("start postgres: %w", err)
	}
	terminate := func() { _ = testcontainers.TerminateContainer(pg) }
	dsn, err := pg.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		terminate()
		return nil, nil, fmt.Errorf("connection string: %w", err)
	}
	s, err := store.Open(ctx, dsn)
	if err != nil {
		terminate()
		return nil, nil, err
	}
	return s, func() { s.Close(); terminate() }, nil
}
