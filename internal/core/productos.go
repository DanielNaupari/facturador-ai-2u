package core

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"facturador/internal/sri"

	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

type Producto struct {
	ID             int64           `json:"id"`
	Codigo         string          `json:"codigo"`
	Descripcion    string          `json:"descripcion"`
	PrecioUnitario decimal.Decimal `json:"precio_unitario"`
	IVA            string          `json:"iva"`
	IVANombre      string          `json:"iva_nombre"`
	Activo         bool            `json:"activo"`
}

type ProductoInput struct {
	Codigo         string   `json:"codigo,omitempty" jsonschema:"código del producto o servicio; si se omite al crear se genera uno"`
	Descripcion    *string  `json:"descripcion,omitempty" jsonschema:"nombre o descripción; obligatorio al crear"`
	PrecioUnitario *float64 `json:"precio_unitario,omitempty" jsonschema:"precio unitario sin IVA, en dólares"`
	IVA            *string  `json:"iva,omitempty" jsonschema:"código de porcentaje de IVA del SRI: 4 = 15%, 0 = 0%, 5 = 5%, 6 = no objeto, 7 = exento. Por omisión 4"`
	Activo         *bool    `json:"activo,omitempty"`
}

const productoCols = `id, codigo, descripcion, precio_unitario, iva_codigo_porcentaje, activo`

func scanProducto(r pgx.Row) (*Producto, error) {
	var p Producto
	err := r.Scan(&p.ID, &p.Codigo, &p.Descripcion, &p.PrecioUnitario, &p.IVA, &p.Activo)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoEncontrado
	}
	p.IVANombre = sri.TarifasIVA[p.IVA].Nombre
	return &p, err
}

func (a *App) GuardarProducto(ctx context.Context, emisorID int64, in ProductoInput) (p *Producto, creado bool, err error) {
	in.Codigo = strings.TrimSpace(in.Codigo)
	if len([]rune(in.Codigo)) > 25 {
		return nil, false, errors.New("el código no puede pasar de 25 caracteres")
	}
	if in.IVA != nil {
		if _, ok := sri.TarifasIVA[*in.IVA]; !ok {
			return nil, false, fmt.Errorf("código de IVA %q no soportado; usa catalogos_sri para ver los códigos", *in.IVA)
		}
	}
	var precio *decimal.Decimal
	if in.PrecioUnitario != nil {
		if *in.PrecioUnitario < 0 {
			return nil, false, errors.New("el precio no puede ser negativo")
		}
		precio = ptr(decimal.NewFromFloat(*in.PrecioUnitario).Round(6))
	}
	var desc *string
	if in.Descripcion != nil {
		desc = ptr(sri.Limpiar(*in.Descripcion))
		if *desc == "" || len([]rune(*desc)) > 300 {
			return nil, false, errors.New("la descripción debe tener entre 1 y 300 caracteres")
		}
	}

	err = a.enTx(ctx, func(tx pgx.Tx) error {
		var id int64
		err := errors.New("nuevo")
		if in.Codigo != "" {
			err = tx.QueryRow(ctx, `SELECT id FROM productos WHERE emisor_id = $1 AND lower(codigo) = lower($2) FOR UPDATE`, emisorID, in.Codigo).Scan(&id)
		}
		if err != nil {
			if in.Codigo != "" && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if desc == nil || precio == nil {
				return errors.New("para crear el producto hacen falta descripcion y precio_unitario")
			}
			if in.Codigo == "" {
				var n int
				if err := tx.QueryRow(ctx, `SELECT count(*) + 1 FROM productos WHERE emisor_id = $1`, emisorID).Scan(&n); err != nil {
					return err
				}
				for {
					in.Codigo = fmt.Sprintf("P%04d", n)
					var existe bool
					if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM productos WHERE emisor_id = $1 AND codigo = $2)`, emisorID, in.Codigo).Scan(&existe); err != nil {
						return err
					}
					if !existe {
						break
					}
					n++
				}
			}
			iva := sri.IVAGeneral
			if in.IVA != nil {
				iva = *in.IVA
			}
			creado = true
			if err := tx.QueryRow(ctx, `INSERT INTO productos (emisor_id, codigo, descripcion, precio_unitario, iva_codigo_porcentaje)
				VALUES ($1, $2, $3, $4, $5) RETURNING id`, emisorID, in.Codigo, *desc, *precio, iva).Scan(&id); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE productos SET
			descripcion = COALESCE($2, descripcion),
			precio_unitario = COALESCE($3, precio_unitario),
			iva_codigo_porcentaje = COALESCE($4, iva_codigo_porcentaje),
			activo = COALESCE($5, activo),
			actualizado_en = now()
			WHERE id = $1`, id, desc, precio, in.IVA, in.Activo); err != nil {
			return err
		}
		accion := "actualizar"
		if creado {
			accion = "crear"
		}
		if err := a.auditar(ctx, tx, emisorID, accion, "producto", id, in); err != nil {
			return err
		}
		p, err = scanProducto(tx.QueryRow(ctx, `SELECT `+productoCols+` FROM productos WHERE id = $1`, id))
		return err
	})
	return p, creado, err
}

func (a *App) BuscarProductos(ctx context.Context, emisorID int64, q string, incluirInactivos bool, limite int) ([]Producto, error) {
	if limite <= 0 || limite > 200 {
		limite = 50
	}
	rows, err := a.DB.Query(ctx, `SELECT `+productoCols+` FROM productos
		WHERE emisor_id = $1 AND (activo OR $3)
		  AND ($2 = '' OR codigo ILIKE $2 || '%' OR descripcion ILIKE '%' || $2 || '%')
		ORDER BY descripcion LIMIT $4`, emisorID, strings.TrimSpace(q), incluirInactivos, limite)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Producto{}
	for rows.Next() {
		p, err := scanProducto(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// ObtenerProducto busca por código, id o descripción (si es única).
func (a *App) ObtenerProducto(ctx context.Context, q dbtx, emisorID int64, ref string) (*Producto, error) {
	ref = strings.TrimSpace(ref)
	p, err := scanProducto(q.QueryRow(ctx, `SELECT `+productoCols+` FROM productos WHERE emisor_id = $1 AND lower(codigo) = lower($2)`, emisorID, ref))
	if !errors.Is(err, ErrNoEncontrado) {
		return p, err
	}
	if id, perr := strconv.ParseInt(strings.TrimPrefix(ref, "#"), 10, 64); perr == nil {
		p, err = scanProducto(q.QueryRow(ctx, `SELECT `+productoCols+` FROM productos WHERE emisor_id = $1 AND id = $2`, emisorID, id))
		if !errors.Is(err, ErrNoEncontrado) {
			return p, err
		}
	}
	rows, err := q.Query(ctx, `SELECT `+productoCols+` FROM productos WHERE emisor_id = $1 AND activo AND descripcion ILIKE '%' || $2 || '%' ORDER BY descripcion LIMIT 6`, emisorID, ref)
	if err != nil {
		return nil, err
	}
	var cands []Producto
	for rows.Next() {
		p, err := scanProducto(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		cands = append(cands, *p)
	}
	rows.Close()
	switch len(cands) {
	case 0:
		return nil, fmt.Errorf("no encontré el producto %q; créalo con guardar_producto o pasa descripcion y precio_unitario en la línea", ref)
	case 1:
		return &cands[0], nil
	}
	var ns []string
	for _, p := range cands {
		ns = append(ns, fmt.Sprintf("%s (%s)", p.Descripcion, p.Codigo))
	}
	return nil, fmt.Errorf("hay varios productos que coinciden con %q: %s. Indica el código", ref, strings.Join(ns, "; "))
}
