// Package db abre el pool de Postgres y aplica las migraciones embebidas.
package db

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	pgxdecimal "github.com/jackc/pgx-shopspring-decimal"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migraciones embed.FS

func Abrir(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("DATABASE_URL inválida: %w", err)
	}
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		pgxdecimal.Register(c.TypeMap())
		return nil
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("no hay conexión con Postgres (¿levantaste `docker compose up -d`?): %w", err)
	}
	return pool, nil
}

// Migrar aplica en orden las migraciones que falten. Usa un advisory lock
// para que dos procesos (MCP y servidor) no migren a la vez.
func Migrar(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(727001)`); err != nil {
		return nil, err
	}
	defer conn.Exec(context.Background(), `SELECT pg_advisory_unlock(727001)`) //nolint:errcheck

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migraciones (
		version text PRIMARY KEY, aplicada_en timestamptz NOT NULL DEFAULT now())`); err != nil {
		return nil, err
	}
	archivos, err := fs.Glob(migraciones, "migrations/*.sql")
	if err != nil {
		return nil, err
	}
	sort.Strings(archivos)
	var aplicadas []string
	for _, a := range archivos {
		version := strings.TrimSuffix(strings.TrimPrefix(a, "migrations/"), ".sql")
		var existe bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migraciones WHERE version = $1)`, version).Scan(&existe); err != nil {
			return nil, err
		}
		if existe {
			continue
		}
		sql, err := migraciones.ReadFile(a)
		if err != nil {
			return nil, err
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, string(sql)); err != nil {
			tx.Rollback(ctx) //nolint:errcheck
			return nil, fmt.Errorf("migración %s: %w", version, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migraciones (version) VALUES ($1)`, version); err != nil {
			tx.Rollback(ctx) //nolint:errcheck
			return nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
		aplicadas = append(aplicadas, version)
	}
	return aplicadas, nil
}
