package main

import (
	"embed"
	"errors"
	"log"
	"os"
	"strings"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

//go:embed *.sql
var migrationsFS embed.FS

func main() {
	migrateDSN, err := toPGX5MigrateDSN(os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatalf("invalid database irl: %v", err)
	}

	sourceDriver, err := iofs.New(migrationsFS, ".")
	if err != nil {
		log.Fatalf("failed to create migrations source: %v", err)
	}

	m, err := migrate.NewWithSourceInstance("iofs", sourceDriver, migrateDSN)
	if err != nil {
		log.Fatalf("failed to init migrator: %v", err)
	}

	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		m.Close()
		log.Fatalf("failed to run migrations: %v", err)
	}
	m.Close()
	log.Println("database migrations applied successfully")

}

func toPGX5MigrateDSN(raw string) (string, error) {
	dsn := strings.TrimSpace(raw)
	if dsn == "" {
		return "", errors.New("DATABASE_URL is empty")
	}

	switch {
	case strings.HasPrefix(dsn, "pgx5://"), strings.HasPrefix(dsn, "pgx5+"):
		return dsn, nil
	case strings.HasPrefix(dsn, "postgres://"):
		return "pgx5://" + strings.TrimPrefix(dsn, "postgres://"), nil
	case strings.HasPrefix(dsn, "postgresql://"):
		return "pgx5://" + strings.TrimPrefix(dsn, "postgresql://"), nil
	default:
		return dsn, nil
	}

}
