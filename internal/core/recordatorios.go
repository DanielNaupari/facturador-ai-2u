package core

import (
	"context"
	"errors"
	"fmt"
	"time"

	"facturador/internal/sri"

	"github.com/jackc/pgx/v5"
)

const (
	AccionAvisar   = "avisar"
	AccionBorrador = "borrador"
	AccionEmitir   = "emitir"
)

type Recordatorio struct {
	ID              int64       `json:"id"`
	ClienteID       int64       `json:"cliente_id"`
	Cliente         string      `json:"cliente"`
	Identificacion  string      `json:"identificacion"`
	Nombre          string      `json:"nombre"`
	DiaMes          int         `json:"dia_mes"`
	Accion          string      `json:"accion"`
	Items           []ItemInput `json:"items"`
	FormaPago       string      `json:"forma_pago"`
	PlazoDias       int         `json:"plazo_dias,omitempty"`
	Activo          bool        `json:"activo"`
	ProximaFecha    time.Time   `json:"proxima_fecha"`
	UltimaEjecucion *time.Time  `json:"ultima_ejecucion,omitempty"`
	UltimaFacturaID *int64      `json:"ultima_factura_id,omitempty"`
}

type RecordatorioInput struct {
	ID           int64       `json:"id,omitempty" jsonschema:"id de un recordatorio existente para modificarlo; vacío para crear"`
	Cliente      string      `json:"cliente,omitempty" jsonschema:"identificación, id o nombre del cliente; obligatorio al crear"`
	Nombre       string      `json:"nombre,omitempty" jsonschema:"nombre corto, p. ej. Mensualidad soporte"`
	DiaMes       int         `json:"dia_mes,omitempty" jsonschema:"día del mes en que toca facturar (1-31; en meses más cortos se usa el último día)"`
	Accion       string      `json:"accion,omitempty" jsonschema:"avisar = solo recordar; borrador = dejar la factura lista en borrador (por omisión); emitir = emitirla sola"`
	Items        []ItemInput `json:"items,omitempty" jsonschema:"líneas de la factura; obligatorias para borrador y emitir"`
	FormaPago    string      `json:"forma_pago,omitempty"`
	PlazoDias    *int        `json:"plazo_dias,omitempty"`
	Activo       *bool       `json:"activo,omitempty" jsonschema:"false para pausarlo"`
	ProximaFecha string      `json:"proxima_fecha,omitempty" jsonschema:"YYYY-MM-DD de la próxima ejecución; por omisión la próxima vez que llegue dia_mes"`
}

const recCols = `r.id, r.cliente_id, c.razon_social, c.identificacion, r.nombre, r.dia_mes, r.accion, r.lineas, r.forma_pago,
	r.plazo_dias, r.activo, r.proxima_fecha, r.ultima_ejecucion, r.ultima_factura_id`
const recFrom = ` FROM recordatorios r JOIN clientes c ON c.id = r.cliente_id `

func scanRec(r pgx.Row) (*Recordatorio, error) {
	var x Recordatorio
	err := r.Scan(&x.ID, &x.ClienteID, &x.Cliente, &x.Identificacion, &x.Nombre, &x.DiaMes, &x.Accion, &x.Items, &x.FormaPago,
		&x.PlazoDias, &x.Activo, &x.ProximaFecha, &x.UltimaEjecucion, &x.UltimaFacturaID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoEncontrado
	}
	if x.Items == nil {
		x.Items = []ItemInput{}
	}
	return &x, err
}

// ocurrencia devuelve la fecha con ese día en el mes de t (o el último día del mes).
func ocurrencia(dia int, anio int, mes time.Month) time.Time {
	ultimo := time.Date(anio, mes+1, 0, 0, 0, 0, 0, time.UTC).Day()
	return time.Date(anio, mes, min(dia, ultimo), 0, 0, 0, 0, time.UTC)
}

// SiguienteFecha es la primera ocurrencia de dia estrictamente después de desde
// (o igual, si inclusivo).
func SiguienteFecha(dia int, desde time.Time, inclusivo bool) time.Time {
	c := ocurrencia(dia, desde.Year(), desde.Month())
	if c.After(desde) || (inclusivo && c.Equal(desde)) {
		return c
	}
	return ocurrencia(dia, desde.Year(), desde.Month()+1)
}

func (a *App) GuardarRecordatorio(ctx context.Context, em *Emisor, in RecordatorioInput) (*Recordatorio, error) {
	if in.Accion != "" && in.Accion != AccionAvisar && in.Accion != AccionBorrador && in.Accion != AccionEmitir {
		return nil, errors.New("accion debe ser avisar, borrador o emitir")
	}
	if in.DiaMes != 0 && (in.DiaMes < 1 || in.DiaMes > 31) {
		return nil, errors.New("dia_mes va de 1 a 31")
	}
	if in.FormaPago != "" && sri.FormasPago[in.FormaPago] == "" {
		return nil, fmt.Errorf("forma de pago %q desconocida", in.FormaPago)
	}
	var proxima *time.Time
	if in.ProximaFecha != "" {
		t, err := time.Parse("2006-01-02", in.ProximaFecha)
		if err != nil {
			return nil, errors.New("proxima_fecha debe ser YYYY-MM-DD")
		}
		if t.Before(a.hoy()) {
			return nil, errors.New("proxima_fecha no puede estar en el pasado")
		}
		proxima = &t
	}
	var id int64
	err := a.enTx(ctx, func(tx pgx.Tx) error {
		var actual *Recordatorio
		if in.ID != 0 {
			var err error
			actual, err = scanRec(tx.QueryRow(ctx, `SELECT `+recCols+recFrom+` WHERE r.id = $1 AND r.emisor_id = $2 FOR UPDATE OF r`, in.ID, em.ID))
			if errors.Is(err, ErrNoEncontrado) {
				return fmt.Errorf("no existe el recordatorio %d", in.ID)
			}
			if err != nil {
				return err
			}
		}
		// Valores finales, combinando lo existente con lo nuevo.
		r := Recordatorio{Accion: AccionBorrador, FormaPago: sri.FormaPagoPredeterminada, Activo: true}
		if actual != nil {
			r = *actual
		}
		if in.Cliente != "" {
			cli, err := a.ObtenerCliente(ctx, tx, em.ID, in.Cliente)
			if err != nil {
				return err
			}
			r.ClienteID = cli.ID
		}
		if r.ClienteID == 0 {
			return errors.New("indica el cliente del recordatorio")
		}
		if in.Nombre != "" {
			r.Nombre = sri.Limpiar(in.Nombre)
		}
		if in.DiaMes != 0 {
			r.DiaMes = in.DiaMes
		}
		if r.DiaMes == 0 {
			return errors.New("indica dia_mes")
		}
		if in.Accion != "" {
			r.Accion = in.Accion
		}
		if in.Items != nil {
			r.Items = in.Items
		}
		if in.FormaPago != "" {
			r.FormaPago = in.FormaPago
		}
		if in.PlazoDias != nil {
			r.PlazoDias = *in.PlazoDias
		}
		if in.Activo != nil {
			r.Activo = *in.Activo
		}
		if r.Accion != AccionAvisar {
			if len(r.Items) == 0 {
				return errors.New("para crear la factura automáticamente hacen falta items; o usa accion = avisar")
			}
			// Valida que los productos existan y el cálculo cuadre.
			if _, _, err := a.resolverLineas(ctx, tx, em.ID, r.Items); err != nil {
				return err
			}
		}
		if r.Nombre == "" {
			r.Nombre = "Facturación mensual"
		}
		switch {
		case proxima != nil:
			r.ProximaFecha = *proxima
		case actual == nil || in.DiaMes != 0:
			r.ProximaFecha = SiguienteFecha(r.DiaMes, a.hoy(), true)
		}
		if r.Items == nil {
			r.Items = []ItemInput{}
		}
		if actual == nil {
			err := tx.QueryRow(ctx, `INSERT INTO recordatorios (emisor_id, cliente_id, nombre, dia_mes, accion, lineas, forma_pago, plazo_dias, activo, proxima_fecha)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`, em.ID, r.ClienteID, r.Nombre, r.DiaMes, r.Accion, r.Items,
				r.FormaPago, r.PlazoDias, r.Activo, r.ProximaFecha).Scan(&id)
			if err != nil {
				return err
			}
		} else {
			id = actual.ID
			if _, err := tx.Exec(ctx, `UPDATE recordatorios SET cliente_id = $2, nombre = $3, dia_mes = $4, accion = $5, lineas = $6,
				forma_pago = $7, plazo_dias = $8, activo = $9, proxima_fecha = $10, actualizado_en = now() WHERE id = $1`,
				id, r.ClienteID, r.Nombre, r.DiaMes, r.Accion, r.Items, r.FormaPago, r.PlazoDias, r.Activo, r.ProximaFecha); err != nil {
				return err
			}
		}
		accion := "crear"
		if actual != nil {
			accion = "actualizar"
		}
		return a.auditar(ctx, tx, em.ID, accion, "recordatorio", id, in)
	})
	if err != nil {
		return nil, err
	}
	return scanRec(a.DB.QueryRow(ctx, `SELECT `+recCols+recFrom+` WHERE r.id = $1`, id))
}

func (a *App) ListarRecordatorios(ctx context.Context, emisorID int64, soloActivos bool) ([]Recordatorio, error) {
	rows, err := a.DB.Query(ctx, `SELECT `+recCols+recFrom+` WHERE r.emisor_id = $1 AND (r.activo OR NOT $2) ORDER BY r.activo DESC, r.proxima_fecha`, emisorID, soloActivos)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Recordatorio{}
	for rows.Next() {
		r, err := scanRec(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func (a *App) EliminarRecordatorio(ctx context.Context, emisorID, id int64) error {
	return a.enTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM recordatorios WHERE id = $1 AND emisor_id = $2`, id, emisorID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return fmt.Errorf("no existe el recordatorio %d", id)
		}
		return a.auditar(ctx, tx, emisorID, "eliminar", "recordatorio", id, nil)
	})
}

// ProcesarRecordatorios ejecuta los recordatorios que ya vencieron. Es
// idempotente: cada recordatorio se bloquea y su próxima fecha avanza en la
// misma transacción que crea el borrador.
func (a *App) ProcesarRecordatorios(ctx context.Context) (int, error) {
	hoy := a.hoy()
	n := 0
	for {
		var emitir *[2]int64 // emisor, factura
		var procesado bool
		var notif struct {
			emisor        int64
			asunto, texto string
		}
		err := a.enTx(ctx, func(tx pgx.Tx) error {
			var emisorID int64
			r, err := func() (*Recordatorio, error) {
				row := tx.QueryRow(ctx, `SELECT r.emisor_id, `+recCols+recFrom+`
					WHERE r.activo AND r.proxima_fecha <= $1 ORDER BY r.proxima_fecha LIMIT 1 FOR UPDATE OF r SKIP LOCKED`, hoy)
				var x Recordatorio
				err := row.Scan(&emisorID, &x.ID, &x.ClienteID, &x.Cliente, &x.Identificacion, &x.Nombre, &x.DiaMes, &x.Accion, &x.Items,
					&x.FormaPago, &x.PlazoDias, &x.Activo, &x.ProximaFecha, &x.UltimaEjecucion, &x.UltimaFacturaID)
				if errors.Is(err, pgx.ErrNoRows) {
					return nil, nil
				}
				return &x, err
			}()
			if err != nil || r == nil {
				return err
			}
			procesado = true
			em, err := a.emisorPorID(ctx, tx, emisorID)
			if err != nil {
				return err
			}
			siguiente := SiguienteFecha(r.DiaMes, hoy, false)
			mes := mesES(r.ProximaFecha)
			var facturaID *int64
			var texto string
			if r.Accion == AccionAvisar {
				texto = fmt.Sprintf("Toca facturar a %s: %s (%s).", r.Cliente, r.Nombre, mes)
			} else {
				// Un savepoint: si el borrador falla, el recordatorio igual avanza y queda el aviso.
				sp, err := tx.Begin(ctx)
				if err != nil {
					return err
				}
				id, errB := a.guardarBorrador(ConActor(ctx, "recordatorio"), sp, em, 0, FacturaInput{
					Cliente: r.Identificacion, Items: r.Items, FormaPago: r.FormaPago, PlazoDias: r.PlazoDias,
					Observaciones: r.Nombre + " — " + mes,
				}, &r.ID)
				if errB != nil {
					sp.Rollback(ctx) //nolint:errcheck
					texto = fmt.Sprintf("No pude preparar la factura de %s (%s, %s): %s", r.Cliente, r.Nombre, mes, errB)
				} else {
					if err := sp.Commit(ctx); err != nil {
						return err
					}
					facturaID = &id
					if r.Accion == AccionEmitir {
						emitir = &[2]int64{emisorID, id}
						texto = fmt.Sprintf("Emití automáticamente la factura de %s (%s, %s). Revisa su estado.", r.Cliente, r.Nombre, mes)
					} else {
						texto = fmt.Sprintf("Dejé lista en borrador la factura %d de %s (%s, %s). Revísala y emítela.", id, r.Cliente, r.Nombre, mes)
					}
				}
			}
			if _, err := tx.Exec(ctx, `UPDATE recordatorios SET proxima_fecha = $2, ultima_ejecucion = now(),
				ultima_factura_id = COALESCE($3, ultima_factura_id) WHERE id = $1`, r.ID, siguiente, facturaID); err != nil {
				return err
			}
			if err := a.avisar(ctx, tx, emisorID, "recordatorio", texto, facturaID, &r.ID); err != nil {
				return err
			}
			notif.emisor, notif.asunto, notif.texto = emisorID, "Recordatorio: "+r.Nombre, texto
			return a.auditar(ConActor(ctx, "recordatorio"), tx, emisorID, "ejecutar", "recordatorio", r.ID, map[string]any{"factura_id": facturaID, "siguiente": siguiente.Format("2006-01-02")})
		})
		if err != nil {
			return n, err
		}
		if !procesado {
			return n, nil
		}
		n++
		a.notificarEmisor(ctx, notif.emisor, notif.asunto, notif.texto)
		if emitir != nil {
			if _, err := a.EmitirFactura(ConActor(ctx, "recordatorio"), emitir[0], emitir[1]); err != nil {
				id := emitir[1]
				msg := fmt.Sprintf("No se pudo emitir la factura %d del recordatorio: %s. Quedó en borrador.", id, err)
				a.avisar(ctx, a.DB, emitir[0], "error_emision", msg, &id, nil) //nolint:errcheck
				a.notificarEmisor(ctx, emitir[0], "No se pudo emitir una factura", msg)
			}
		}
	}
}

var mesesES = []string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"}

func mesES(t time.Time) string {
	return mesesES[t.Month()-1] + " " + fmt.Sprint(t.Year())
}

// NombreMes da "noviembre 2026".
func NombreMes(t time.Time) string { return mesES(t) }
