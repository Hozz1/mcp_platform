package main

import (
	"embed"
	"errors"
	"log"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

//go:embed *.sql
var migrationsFS embed.FS

func main() {
	dsn := "pgx5://postgres:admi2222@localhost:5432/mcp_platform?sslmode=disable"

	sourceDriver, err := iofs.New(migrationsFS, ".")
	if err != nil {
		log.Fatalf("failed to create migrations source: %v", err)
	}

	m, err := migrate.NewWithSourceInstance("iofs", sourceDriver, dsn)
	if err != nil {
		log.Fatalf("failed to init migrator: %v", err)
	}

	if err := m.Force(-1); err != nil {
		m.Close()
		log.Fatalf("failed to force migration version: %v", err)
	}

	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		m.Close()
		log.Fatalf("failed to run migrations: %v", err)
	}
	m.Close()
	log.Println("database migrations applied successfully")

}
