// Package core tiene los casos de uso del facturador. Lo usan por igual el
// servidor MCP (el chat), el dashboard web y el worker en segundo plano.
package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"facturador/internal/config"
	"facturador/internal/mail"
	"facturador/internal/secrets"
	"facturador/internal/sri"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Correo envía mensajes. Es nil cuando no hay SMTP configurado.
type Correo interface {
	Enviar(ctx context.Context, m mail.Mensaje) error
}

type App struct {
	DB      *pgxpool.Pool
	Cfg     *config.Config
	Secrets secrets.Store
	Correo  Correo
	Log     *slog.Logger
	// Ahora y SRI se pueden reemplazar en pruebas.
	Ahora func() time.Time
	SRI   func(ambiente int) *sri.Cliente
	// Pausa entre consultas de autorización cuando se espera la respuesta.
	PausaAutorizacion time.Duration
	// ConsultaRUC busca un RUC en el catastro del SRI. nil la desactiva.
	ConsultaRUC func(ctx context.Context, ruc string) (*sri.InfoRUC, error)
}

func Nueva(pool *pgxpool.Pool, cfg *config.Config, log *slog.Logger) *App {
	a := &App{
		DB:                pool,
		Cfg:               cfg,
		Secrets:           secrets.Env{BaseDir: cfg.BaseDir},
		Log:               log,
		Ahora:             time.Now,
		PausaAutorizacion: 3 * time.Second,
	}
	a.SRI = func(amb int) *sri.Cliente { return sri.NuevoCliente(amb, cfg.SRIURLPruebas, cfg.SRIURLProduccion) }
	a.ConsultaRUC = sri.NuevaConsultaRUC("").Consultar
	if cfg.CorreoConfigurado() {
		a.Correo = &mail.SMTP{Host: cfg.SMTPHost, Port: cfg.SMTPPort, Usuario: cfg.SMTPUsuario, Clave: cfg.SMTPClave, Remitente: cfg.SMTPRemitente}
	}
	return a
}

// dbtx es lo común entre el pool y una transacción.
type dbtx interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

var ErrNoEncontrado = errors.New("no encontrado")

type ctxActor struct{}

// ConActor marca quién hace la operación, para la auditoría.
func ConActor(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, ctxActor{}, actor)
}

func actor(ctx context.Context) string {
	if s, ok := ctx.Value(ctxActor{}).(string); ok && s != "" {
		return s
	}
	return "sistema"
}

// hoy es la fecha actual en la zona del emisor, como fecha pura (UTC 00:00).
func (a *App) hoy() time.Time {
	t := a.Ahora().In(a.Cfg.Zona)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func (a *App) auditar(ctx context.Context, q dbtx, emisorID int64, accion, entidad string, id int64, detalle any) error {
	if detalle == nil {
		detalle = map[string]any{}
	}
	b, err := json.Marshal(detalle)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO auditoria (emisor_id, actor, accion, entidad, entidad_id, detalle)
		VALUES ($1, $2, $3, $4, $5, $6)`, emisorID, actor(ctx), accion, entidad, id, b)
	return err
}

func (a *App) avisar(ctx context.Context, q dbtx, emisorID int64, tipo, mensaje string, facturaID, recordatorioID *int64) error {
	_, err := q.Exec(ctx, `INSERT INTO avisos (emisor_id, tipo, mensaje, factura_id, recordatorio_id)
		VALUES ($1, $2, $3, $4, $5)`, emisorID, tipo, mensaje, facturaID, recordatorioID)
	return err
}

func (a *App) enTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := a.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func ptr[T any](v T) *T { return &v }

func errf(format string, args ...any) error { return fmt.Errorf(format, args...) }
