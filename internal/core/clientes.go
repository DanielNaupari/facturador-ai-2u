package core

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"facturador/internal/mail"
	"facturador/internal/sri"

	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

type Cliente struct {
	ID                 int64     `json:"id"`
	TipoIdentificacion string    `json:"tipo_identificacion"`
	Identificacion     string    `json:"identificacion"`
	RazonSocial        string    `json:"razon_social"`
	Email              string    `json:"email,omitempty"`
	Telefono           string    `json:"telefono,omitempty"`
	Direccion          string    `json:"direccion,omitempty"`
	Notas              string    `json:"notas,omitempty"`
	CreadoEn           time.Time `json:"creado_en"`
}

type ClienteInput struct {
	Identificacion     string  `json:"identificacion" jsonschema:"RUC, cédula o pasaporte del cliente"`
	TipoIdentificacion string  `json:"tipo_identificacion,omitempty" jsonschema:"04 RUC, 05 cédula, 06 pasaporte, 08 exterior; se deduce si no se indica"`
	RazonSocial        *string `json:"razon_social,omitempty" jsonschema:"razón social o nombres completos; obligatorio al crear"`
	Email              *string `json:"email,omitempty" jsonschema:"correo(s) donde enviar las facturas, separados por coma"`
	Telefono           *string `json:"telefono,omitempty"`
	Direccion          *string `json:"direccion,omitempty"`
	Notas              *string `json:"notas,omitempty" jsonschema:"notas internas, no salen en la factura"`
}

const clienteCols = `id, tipo_identificacion, identificacion, razon_social, email, telefono, direccion, notas, creado_en`

func scanCliente(r pgx.Row) (*Cliente, error) {
	var c Cliente
	err := r.Scan(&c.ID, &c.TipoIdentificacion, &c.Identificacion, &c.RazonSocial, &c.Email, &c.Telefono, &c.Direccion, &c.Notas, &c.CreadoEn)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoEncontrado
	}
	return &c, err
}

// GuardarCliente crea el cliente o actualiza los campos indicados si ya
// existe uno con esa identificación.
func (a *App) GuardarCliente(ctx context.Context, emisorID int64, in ClienteInput) (c *Cliente, creado bool, advertencia string, err error) {
	in.Identificacion = strings.ToUpper(strings.TrimSpace(in.Identificacion))
	if in.Identificacion == "" {
		return nil, false, "", errors.New("falta la identificación del cliente")
	}
	if in.TipoIdentificacion == "" {
		in.TipoIdentificacion = sri.TipoPorIdentificacion(in.Identificacion)
	}
	if in.TipoIdentificacion == sri.IDConsumidorFinal {
		return nil, false, "", errors.New("el consumidor final no se guarda como cliente; en la factura usa cliente = \"consumidor final\"")
	}
	advertencia, err = sri.ValidarIdentificacion(in.TipoIdentificacion, in.Identificacion)
	if err != nil {
		return nil, false, "", err
	}
	if in.Email != nil {
		ds, err := mail.ParseDestinatarios(*in.Email)
		if err != nil {
			return nil, false, "", err
		}
		in.Email = ptr(strings.Join(ds, ", "))
	}
	limpiar := func(p *string) *string {
		if p == nil {
			return nil
		}
		return ptr(sri.Limpiar(*p))
	}

	err = a.enTx(ctx, func(tx pgx.Tx) error {
		var id int64
		err := tx.QueryRow(ctx, `SELECT id FROM clientes WHERE emisor_id = $1 AND identificacion = $2 FOR UPDATE`, emisorID, in.Identificacion).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			if in.RazonSocial == nil || sri.Limpiar(*in.RazonSocial) == "" {
				return errors.New("para crear el cliente hace falta razon_social")
			}
			creado = true
			err = tx.QueryRow(ctx, `INSERT INTO clientes (emisor_id, tipo_identificacion, identificacion, razon_social)
				VALUES ($1, $2, $3, $4) RETURNING id`, emisorID, in.TipoIdentificacion, in.Identificacion, sri.Limpiar(*in.RazonSocial)).Scan(&id)
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE clientes SET
			tipo_identificacion = $2,
			razon_social = COALESCE($3, razon_social),
			email = COALESCE($4, email),
			telefono = COALESCE($5, telefono),
			direccion = COALESCE($6, direccion),
			notas = COALESCE($7, notas),
			actualizado_en = now()
			WHERE id = $1`, id, in.TipoIdentificacion, limpiar(in.RazonSocial), in.Email, limpiar(in.Telefono), limpiar(in.Direccion), in.Notas); err != nil {
			return err
		}
		accion := "actualizar"
		if creado {
			accion = "crear"
		}
		if err := a.auditar(ctx, tx, emisorID, accion, "cliente", id, in); err != nil {
			return err
		}
		c, err = scanCliente(tx.QueryRow(ctx, `SELECT `+clienteCols+` FROM clientes WHERE id = $1`, id))
		return err
	})
	return c, creado, advertencia, err
}

func (a *App) BuscarClientes(ctx context.Context, emisorID int64, q string, limite int) ([]Cliente, error) {
	if limite <= 0 || limite > 200 {
		limite = 50
	}
	q = strings.TrimSpace(q)
	rows, err := a.DB.Query(ctx, `SELECT `+clienteCols+` FROM clientes
		WHERE emisor_id = $1 AND tipo_identificacion <> '07'
		  AND ($2 = '' OR identificacion LIKE $2 || '%' OR razon_social ILIKE '%' || $2 || '%' OR email ILIKE '%' || $2 || '%')
		ORDER BY razon_social LIMIT $3`, emisorID, q, limite)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Cliente{}
	for rows.Next() {
		c, err := scanCliente(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func esConsumidorFinal(ref string) bool {
	r := strings.ToLower(strings.TrimSpace(ref))
	return r == sri.ConsumidorFinalID || r == "consumidor final" || r == "consumidor_final" || r == "cf"
}

// ObtenerCliente busca por identificación, id o nombre (si es único).
func (a *App) ObtenerCliente(ctx context.Context, q dbtx, emisorID int64, ref string) (*Cliente, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, errors.New("indica el cliente (identificación, id o nombre)")
	}
	if esConsumidorFinal(ref) {
		if _, err := q.Exec(ctx, `INSERT INTO clientes (emisor_id, tipo_identificacion, identificacion, razon_social)
			VALUES ($1, '07', $2, $3) ON CONFLICT (emisor_id, identificacion) DO NOTHING`,
			emisorID, sri.ConsumidorFinalID, sri.ConsumidorFinalNombre); err != nil {
			return nil, err
		}
		ref = sri.ConsumidorFinalID
	}
	c, err := scanCliente(q.QueryRow(ctx, `SELECT `+clienteCols+` FROM clientes WHERE emisor_id = $1 AND identificacion = $2`, emisorID, strings.ToUpper(ref)))
	if !errors.Is(err, ErrNoEncontrado) {
		return c, err
	}
	if id, perr := strconv.ParseInt(strings.TrimPrefix(ref, "#"), 10, 64); perr == nil && len(ref) < 10 {
		c, err = scanCliente(q.QueryRow(ctx, `SELECT `+clienteCols+` FROM clientes WHERE emisor_id = $1 AND id = $2`, emisorID, id))
		if !errors.Is(err, ErrNoEncontrado) {
			return c, err
		}
	}
	rows, err := q.Query(ctx, `SELECT `+clienteCols+` FROM clientes WHERE emisor_id = $1 AND razon_social ILIKE '%' || $2 || '%' ORDER BY razon_social LIMIT 6`, emisorID, ref)
	if err != nil {
		return nil, err
	}
	var cands []Cliente
	for rows.Next() {
		c, err := scanCliente(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		cands = append(cands, *c)
	}
	rows.Close()
	switch len(cands) {
	case 0:
		return nil, fmt.Errorf("no encontré el cliente %q; créalo con guardar_cliente", ref)
	case 1:
		return &cands[0], nil
	}
	var ns []string
	for _, c := range cands {
		ns = append(ns, fmt.Sprintf("%s (%s)", c.RazonSocial, c.Identificacion))
	}
	return nil, fmt.Errorf("hay varios clientes que coinciden con %q: %s. Indica la identificación", ref, strings.Join(ns, "; "))
}

type ClienteTotales struct {
	Cliente
	Facturas  int             `json:"facturas"`
	Facturado decimal.Decimal `json:"facturado"`
	Ultima    *time.Time      `json:"ultima_factura,omitempty"`
}

// ClientesConTotales lista clientes con lo facturado (autorizado) en el ambiente actual.
func (a *App) ClientesConTotales(ctx context.Context, emisorID int64, q string) ([]ClienteTotales, error) {
	rows, err := a.DB.Query(ctx, `SELECT c.id, c.tipo_identificacion, c.identificacion, c.razon_social, c.email, c.telefono,
		c.direccion, c.notas, c.creado_en, count(f.id), COALESCE(sum(f.importe_total), 0), max(f.fecha_emision)
		FROM clientes c
		JOIN emisores e ON e.id = c.emisor_id
		LEFT JOIN facturas f ON f.cliente_id = c.id AND f.estado = 'autorizada' AND f.ambiente = e.ambiente
		WHERE c.emisor_id = $1 AND c.tipo_identificacion <> '07'
		  AND ($2 = '' OR c.identificacion LIKE $2 || '%' OR c.razon_social ILIKE '%' || $2 || '%')
		GROUP BY c.id ORDER BY c.razon_social`, emisorID, strings.TrimSpace(q))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (ClienteTotales, error) {
		var c ClienteTotales
		return c, r.Scan(&c.ID, &c.TipoIdentificacion, &c.Identificacion, &c.RazonSocial, &c.Email, &c.Telefono,
			&c.Direccion, &c.Notas, &c.CreadoEn, &c.Facturas, &c.Facturado, &c.Ultima)
	})
}
