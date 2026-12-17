package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"facturador/internal/mail"
	"facturador/internal/sri"

	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

// Estados de una factura.
const (
	EstBorrador     = "borrador"
	EstFirmada      = "firmada"
	EstEnviada      = "enviada"
	EstAutorizada   = "autorizada"
	EstDevuelta     = "devuelta"
	EstNoAutorizada = "no_autorizada"
	EstAnulada      = "anulada"
)

// Editable dice si la factura todavía se puede corregir.
func Editable(estado string) bool {
	return estado == EstBorrador || estado == EstDevuelta || estado == EstNoAutorizada
}

type Linea struct {
	Orden               int             `json:"orden"`
	ProductoID          *int64          `json:"producto_id,omitempty"`
	Codigo              string          `json:"codigo,omitempty"`
	Descripcion         string          `json:"descripcion"`
	Cantidad            decimal.Decimal `json:"cantidad"`
	PrecioUnitario      decimal.Decimal `json:"precio_unitario"`
	Descuento           decimal.Decimal `json:"descuento"`
	IVACodigoPorcentaje string          `json:"iva"`
	IVATarifa           decimal.Decimal `json:"iva_tarifa"`
	Subtotal            decimal.Decimal `json:"subtotal"`
	IVAValor            decimal.Decimal `json:"iva_valor"`
}

type Factura struct {
	ID     int64  `json:"id"`
	CodDoc string `json:"cod_doc"`
	// Origen: "facturador" o "importada" (hecha con otro sistema).
	Origen          string `json:"origen"`
	DocModificadoID *int64 `json:"doc_modificado_id,omitempty"`
	Motivo          string `json:"motivo,omitempty"`
	// Solo en notas de crédito: número y fecha de la factura que modifican.
	DocModificado      string               `json:"doc_modificado,omitempty"`
	FechaDocModificado *time.Time           `json:"fecha_doc_modificado,omitempty"`
	EmisorID           int64                `json:"-"`
	PuntoEmisionID     int64                `json:"-"`
	ClienteID          int64                `json:"cliente_id"`
	Ambiente           int                  `json:"ambiente"`
	Estado             string               `json:"estado"`
	Numero             string               `json:"numero,omitempty"`
	Estab              string               `json:"-"`
	PtoEmi             string               `json:"-"`
	Secuencial         *int64               `json:"secuencial,omitempty"`
	ClaveAcceso        *string              `json:"clave_acceso,omitempty"`
	FechaEmision       *time.Time           `json:"fecha_emision,omitempty"`
	Comprador          sri.Comprador        `json:"comprador"`
	CompradorEmail     string               `json:"email,omitempty"`
	FormaPago          string               `json:"forma_pago"`
	PlazoDias          int                  `json:"plazo_dias,omitempty"`
	Subtotal           decimal.Decimal      `json:"subtotal"`
	TotalDescuento     decimal.Decimal      `json:"total_descuento"`
	TotalIVA           decimal.Decimal      `json:"total_iva"`
	ImporteTotal       decimal.Decimal      `json:"importe_total"`
	InfoAdicional      []sri.CampoAdicional `json:"info_adicional,omitempty"`
	Observaciones      string               `json:"observaciones,omitempty"`
	XMLFirmado         *string              `json:"-"`
	FirmaSerial        *string              `json:"-"`
	NumeroAutorizacion *string              `json:"numero_autorizacion,omitempty"`
	FechaAutorizacion  *time.Time           `json:"fecha_autorizacion,omitempty"`
	MensajesSRI        []sri.Mensaje        `json:"mensajes_sri,omitempty"`
	Intentos           int                  `json:"-"`
	ProximoIntento     *time.Time           `json:"-"`
	CorreoEnviadoEn    *time.Time           `json:"correo_enviado_en,omitempty"`
	CorreoError        string               `json:"correo_error,omitempty"`
	RecordatorioID     *int64               `json:"recordatorio_id,omitempty"`
	CreadoPor          string               `json:"creado_por"`
	EmitidoPor         string               `json:"emitido_por,omitempty"`
	AnuladaMotivo      string               `json:"anulada_motivo,omitempty"`
	CreadoEn           time.Time            `json:"creado_en"`
	Lineas             []Linea              `json:"lineas,omitempty"`
}

// ItemInput es una línea pedida desde el chat o un recordatorio.
type ItemInput struct {
	Producto       string   `json:"producto,omitempty" jsonschema:"código, id o nombre de un producto guardado"`
	Descripcion    string   `json:"descripcion,omitempty" jsonschema:"texto de la línea; obligatorio si no hay producto, y si hay producto reemplaza su descripción"`
	Cantidad       float64  `json:"cantidad,omitempty" jsonschema:"cantidad; por omisión 1"`
	PrecioUnitario *float64 `json:"precio_unitario,omitempty" jsonschema:"precio unitario sin IVA; por omisión el del producto"`
	Descuento      float64  `json:"descuento,omitempty" jsonschema:"descuento en dólares para la línea"`
	IVA            string   `json:"iva,omitempty" jsonschema:"código de IVA del SRI (4 = 15%, 0 = 0%); por omisión el del producto o 4"`
}

type FacturaInput struct {
	Cliente       string               `json:"cliente" jsonschema:"identificación, id o nombre del cliente; \"consumidor final\" para ventas sin datos"`
	Items         []ItemInput          `json:"items" jsonschema:"líneas de la factura"`
	FormaPago     string               `json:"forma_pago,omitempty" jsonschema:"código SRI de forma de pago; por omisión 20 (transferencia u otros con sistema financiero)"`
	PlazoDias     int                  `json:"plazo_dias,omitempty" jsonschema:"plazo de pago en días, si es a crédito"`
	Email         string               `json:"email,omitempty" jsonschema:"correo(s) a los que se enviará la factura; por omisión los del cliente"`
	InfoAdicional []sri.CampoAdicional `json:"info_adicional,omitempty" jsonschema:"campos adicionales que salen en la factura (p. ej. Orden de compra)"`
	Observaciones string               `json:"observaciones,omitempty" jsonschema:"nota interna, no sale en la factura"`
}

func numero(estab, pto string, sec *int64) string {
	if sec == nil {
		return ""
	}
	return fmt.Sprintf("%s-%s-%09d", estab, pto, *sec)
}

// EsNotaCredito dice si el comprobante es una nota de crédito.
func (f *Factura) EsNotaCredito() bool { return f.CodDoc == sri.CodDocNotaCredito }

// NombreDoc es "factura" o "nota de crédito", para mensajes.
func (f *Factura) NombreDoc() string { return NombreDoc(f.CodDoc) }

func NombreDoc(codDoc string) string {
	if codDoc == sri.CodDocNotaCredito {
		return "nota de crédito"
	}
	return "factura"
}

const facturaCols = `f.id, f.cod_doc, f.origen, f.doc_modificado_id, f.motivo, f.emisor_id, f.punto_emision_id, f.cliente_id, f.ambiente, f.estado, p.establecimiento, p.punto_emision,
	f.secuencial, f.clave_acceso, f.fecha_emision, f.comprador_tipo_id, f.comprador_identificacion, f.comprador_razon_social,
	f.comprador_direccion, f.comprador_email, f.forma_pago, f.plazo_dias, f.subtotal, f.total_descuento, f.total_iva,
	f.importe_total, f.info_adicional, f.observaciones, f.xml_firmado, f.firma_serial, f.numero_autorizacion,
	f.fecha_autorizacion, f.mensajes_sri, f.intentos, f.proximo_intento, f.correo_enviado_en, f.correo_error,
	f.recordatorio_id, f.creado_por, f.emitido_por, f.anulada_motivo, f.creado_en`

const facturaFrom = ` FROM facturas f JOIN puntos_emision p ON p.id = f.punto_emision_id `

func scanFactura(r pgx.Row) (*Factura, error) {
	var f Factura
	err := r.Scan(&f.ID, &f.CodDoc, &f.Origen, &f.DocModificadoID, &f.Motivo, &f.EmisorID, &f.PuntoEmisionID, &f.ClienteID, &f.Ambiente, &f.Estado, &f.Estab, &f.PtoEmi,
		&f.Secuencial, &f.ClaveAcceso, &f.FechaEmision, &f.Comprador.TipoIdentificacion, &f.Comprador.Identificacion,
		&f.Comprador.RazonSocial, &f.Comprador.Direccion, &f.CompradorEmail, &f.FormaPago, &f.PlazoDias, &f.Subtotal,
		&f.TotalDescuento, &f.TotalIVA, &f.ImporteTotal, &f.InfoAdicional, &f.Observaciones, &f.XMLFirmado, &f.FirmaSerial,
		&f.NumeroAutorizacion, &f.FechaAutorizacion, &f.MensajesSRI, &f.Intentos, &f.ProximoIntento, &f.CorreoEnviadoEn,
		&f.CorreoError, &f.RecordatorioID, &f.CreadoPor, &f.EmitidoPor, &f.AnuladaMotivo, &f.CreadoEn)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoEncontrado
	}
	if err != nil {
		return nil, err
	}
	f.Numero = numero(f.Estab, f.PtoEmi, f.Secuencial)
	return &f, nil
}

// cargarDocModificado completa número y fecha de la factura que modifica una
// nota de crédito.
func (a *App) cargarDocModificado(ctx context.Context, q dbtx, f *Factura) error {
	if f.DocModificadoID == nil {
		return nil
	}
	var estab, pto string
	var sec *int64
	if err := q.QueryRow(ctx, `SELECT p.establecimiento, p.punto_emision, f.secuencial, f.fecha_emision`+facturaFrom+` WHERE f.id = $1`,
		*f.DocModificadoID).Scan(&estab, &pto, &sec, &f.FechaDocModificado); err != nil {
		return err
	}
	f.DocModificado = numero(estab, pto, sec)
	return nil
}

func (a *App) cargarLineas(ctx context.Context, q dbtx, f *Factura) error {
	rows, err := q.Query(ctx, `SELECT orden, producto_id, codigo, descripcion, cantidad, precio_unitario, descuento,
		iva_codigo_porcentaje, iva_tarifa, subtotal, iva_valor FROM factura_lineas WHERE factura_id = $1 ORDER BY orden`, f.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	f.Lineas = nil
	for rows.Next() {
		var l Linea
		if err := rows.Scan(&l.Orden, &l.ProductoID, &l.Codigo, &l.Descripcion, &l.Cantidad, &l.PrecioUnitario, &l.Descuento,
			&l.IVACodigoPorcentaje, &l.IVATarifa, &l.Subtotal, &l.IVAValor); err != nil {
			return err
		}
		f.Lineas = append(f.Lineas, l)
	}
	return rows.Err()
}

func (a *App) ObtenerFactura(ctx context.Context, emisorID, id int64) (*Factura, error) {
	f, err := scanFactura(a.DB.QueryRow(ctx, `SELECT `+facturaCols+facturaFrom+` WHERE f.id = $1 AND f.emisor_id = $2`, id, emisorID))
	if errors.Is(err, ErrNoEncontrado) {
		return nil, fmt.Errorf("no existe la factura %d", id)
	}
	if err != nil {
		return nil, err
	}
	if err := a.cargarDocModificado(ctx, a.DB, f); err != nil {
		return nil, err
	}
	return f, a.cargarLineas(ctx, a.DB, f)
}

// BuscarFacturaPorNumero acepta "001-001-000000123" o solo el secuencial.
func (a *App) BuscarFacturaPorNumero(ctx context.Context, emisorID int64, num string) (*Factura, error) {
	return a.BuscarComprobantePorNumero(ctx, emisorID, sri.CodDocFactura, num)
}

// BuscarComprobantePorNumero busca una factura (01) o nota de crédito (04)
// por su número. La numeración es independiente por tipo.
func (a *App) BuscarComprobantePorNumero(ctx context.Context, emisorID int64, codDoc, num string) (*Factura, error) {
	num = strings.TrimSpace(num)
	partes := strings.Split(num, "-")
	var sec int64
	if _, err := fmt.Sscan(partes[len(partes)-1], &sec); err != nil {
		return nil, fmt.Errorf("número de factura inválido: %q", num)
	}
	q := `SELECT f.id` + facturaFrom + ` WHERE f.emisor_id = $1 AND f.secuencial = $2 AND f.cod_doc = $3`
	args := []any{emisorID, sec, codDoc}
	if len(partes) == 3 {
		q += ` AND p.establecimiento = $4 AND p.punto_emision = $5`
		args = append(args, partes[0], partes[1])
	}
	q += ` ORDER BY f.ambiente DESC, f.id DESC LIMIT 1`
	var id int64
	if err := a.DB.QueryRow(ctx, q, args...).Scan(&id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("no existe la %s %s", NombreDoc(codDoc), num)
		}
		return nil, err
	}
	return a.ObtenerFactura(ctx, emisorID, id)
}

// resolverLineas convierte lo pedido en líneas con precio, IVA y totales.
func (a *App) resolverLineas(ctx context.Context, q dbtx, emisorID int64, items []ItemInput) ([]Linea, sri.Totales, error) {
	if len(items) == 0 {
		return nil, sri.Totales{}, errors.New("la factura necesita al menos una línea en items")
	}
	var lineas []Linea
	var dets []sri.Detalle
	for i, it := range items {
		l := Linea{Orden: i + 1, IVACodigoPorcentaje: sri.IVAGeneral}
		if it.Producto != "" {
			p, err := a.ObtenerProducto(ctx, q, emisorID, it.Producto)
			if err != nil {
				return nil, sri.Totales{}, fmt.Errorf("línea %d: %w", i+1, err)
			}
			l.ProductoID = &p.ID
			l.Codigo = p.Codigo
			l.Descripcion = p.Descripcion
			l.PrecioUnitario = p.PrecioUnitario
			l.IVACodigoPorcentaje = p.IVA
		}
		if d := sri.Limpiar(it.Descripcion); d != "" {
			l.Descripcion = d
		}
		if l.Descripcion == "" {
			return nil, sri.Totales{}, fmt.Errorf("línea %d: indica un producto o una descripción", i+1)
		}
		if it.PrecioUnitario != nil {
			l.PrecioUnitario = decimal.NewFromFloat(*it.PrecioUnitario).Round(6)
		} else if l.ProductoID == nil {
			return nil, sri.Totales{}, fmt.Errorf("línea %d (%s): falta precio_unitario", i+1, l.Descripcion)
		}
		l.Cantidad = decimal.NewFromInt(1)
		if it.Cantidad != 0 {
			l.Cantidad = decimal.NewFromFloat(it.Cantidad).Round(6)
		}
		l.Descuento = decimal.NewFromFloat(it.Descuento).Round(2)
		if it.IVA != "" {
			l.IVACodigoPorcentaje = it.IVA
		}
		lineas = append(lineas, l)
		dets = append(dets, sri.Detalle{CodigoPrincipal: l.Codigo, Descripcion: l.Descripcion, Cantidad: l.Cantidad,
			PrecioUnitario: l.PrecioUnitario, Descuento: l.Descuento, IVACodigoPorcentaje: l.IVACodigoPorcentaje})
	}
	tot, err := sri.Calcular(dets)
	if err != nil {
		return nil, tot, err
	}
	for i := range lineas {
		lineas[i].Subtotal = tot.Lineas[i].Subtotal
		lineas[i].IVATarifa = tot.Lineas[i].IVATarifa
		lineas[i].IVAValor = tot.Lineas[i].IVAValor
	}
	return lineas, tot, nil
}

func validarInfoAdicional(cs []sri.CampoAdicional) ([]sri.CampoAdicional, error) {
	var out []sri.CampoAdicional
	for _, c := range cs {
		n, v := sri.Limpiar(c.Nombre), sri.Limpiar(c.Valor)
		if n == "" || v == "" {
			continue
		}
		if len([]rune(n)) > 300 || len([]rune(v)) > 300 {
			return nil, fmt.Errorf("el campo adicional %q pasa de 300 caracteres", n)
		}
		out = append(out, sri.CampoAdicional{Nombre: n, Valor: v})
	}
	if len(out) > 14 {
		return nil, errors.New("máximo 14 campos adicionales (uno queda para el correo)")
	}
	if out == nil {
		out = []sri.CampoAdicional{}
	}
	return out, nil
}

func (a *App) validarTope(c sri.Comprador, total decimal.Decimal) error {
	if c.TipoIdentificacion == sri.IDConsumidorFinal && total.GreaterThan(a.Cfg.ConsumidorFinalTope) {
		return fmt.Errorf("una factura a consumidor final no puede superar USD %s (esta suma %s); pide los datos del cliente",
			a.Cfg.ConsumidorFinalTope.StringFixed(2), total.StringFixed(2))
	}
	return nil
}

// guardarBorrador crea (id == 0) o reemplaza el contenido de una factura editable.
func (a *App) guardarBorrador(ctx context.Context, tx pgx.Tx, em *Emisor, id int64, in FacturaInput, recordatorioID *int64) (int64, error) {
	cli, err := a.ObtenerCliente(ctx, tx, em.ID, in.Cliente)
	if err != nil {
		return 0, err
	}
	lineas, tot, err := a.resolverLineas(ctx, tx, em.ID, in.Items)
	if err != nil {
		return 0, err
	}
	comp := sri.Comprador{TipoIdentificacion: cli.TipoIdentificacion, Identificacion: cli.Identificacion, RazonSocial: cli.RazonSocial, Direccion: cli.Direccion}
	if err := a.validarTope(comp, tot.ImporteTotal); err != nil {
		return 0, err
	}
	if in.FormaPago == "" {
		in.FormaPago = sri.FormaPagoPredeterminada
	}
	if sri.FormasPago[in.FormaPago] == "" {
		return 0, fmt.Errorf("forma de pago %q desconocida; usa catalogos_sri", in.FormaPago)
	}
	if in.PlazoDias < 0 {
		return 0, errors.New("plazo_dias no puede ser negativo")
	}
	email := cli.Email
	if in.Email != "" {
		ds, err := mail.ParseDestinatarios(in.Email)
		if err != nil {
			return 0, err
		}
		email = strings.Join(ds, ", ")
	}
	info, err := validarInfoAdicional(in.InfoAdicional)
	if err != nil {
		return 0, err
	}

	if id == 0 {
		err = tx.QueryRow(ctx, `INSERT INTO facturas (emisor_id, punto_emision_id, cliente_id, ambiente,
			comprador_tipo_id, comprador_identificacion, comprador_razon_social, comprador_direccion, comprador_email,
			forma_pago, plazo_dias, subtotal, total_descuento, total_iva, importe_total, info_adicional, observaciones,
			recordatorio_id, creado_por)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19) RETURNING id`,
			em.ID, em.Punto.ID, cli.ID, em.Ambiente, comp.TipoIdentificacion, comp.Identificacion, comp.RazonSocial,
			comp.Direccion, email, in.FormaPago, in.PlazoDias, tot.TotalSinImpuestos, tot.TotalDescuento, tot.TotalIVA,
			tot.ImporteTotal, info, sri.Limpiar(in.Observaciones), recordatorioID, actor(ctx)).Scan(&id)
		if err != nil {
			return 0, err
		}
	} else {
		if _, err := tx.Exec(ctx, `UPDATE facturas SET cliente_id = $2, comprador_tipo_id = $3, comprador_identificacion = $4,
			comprador_razon_social = $5, comprador_direccion = $6, comprador_email = $7, forma_pago = $8, plazo_dias = $9,
			subtotal = $10, total_descuento = $11, total_iva = $12, importe_total = $13, info_adicional = $14, observaciones = $15
			WHERE id = $1`, id, cli.ID, comp.TipoIdentificacion, comp.Identificacion, comp.RazonSocial, comp.Direccion, email,
			in.FormaPago, in.PlazoDias, tot.TotalSinImpuestos, tot.TotalDescuento, tot.TotalIVA, tot.ImporteTotal, info,
			sri.Limpiar(in.Observaciones)); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM factura_lineas WHERE factura_id = $1`, id); err != nil {
			return 0, err
		}
	}
	for _, l := range lineas {
		if _, err := tx.Exec(ctx, `INSERT INTO factura_lineas (factura_id, orden, producto_id, codigo, descripcion, cantidad,
			precio_unitario, descuento, iva_codigo_porcentaje, iva_tarifa, subtotal, iva_valor)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, id, l.Orden, l.ProductoID, l.Codigo, l.Descripcion, l.Cantidad,
			l.PrecioUnitario, l.Descuento, l.IVACodigoPorcentaje, l.IVATarifa, l.Subtotal, l.IVAValor); err != nil {
			return 0, err
		}
	}
	return id, nil
}

// CrearFactura guarda una factura en borrador. No consume secuencial ni va al SRI.
func (a *App) CrearFactura(ctx context.Context, em *Emisor, in FacturaInput) (*Factura, error) {
	var id int64
	err := a.enTx(ctx, func(tx pgx.Tx) error {
		var err error
		id, err = a.guardarBorrador(ctx, tx, em, 0, in, nil)
		if err != nil {
			return err
		}
		return a.auditar(ctx, tx, em.ID, "crear", "factura", id, in)
	})
	if err != nil {
		return nil, err
	}
	return a.ObtenerFactura(ctx, em.ID, id)
}

// EditarFactura reemplaza cliente, líneas y condiciones de una factura que
// todavía se puede corregir (borrador, devuelta o no autorizada).
func (a *App) EditarFactura(ctx context.Context, em *Emisor, id int64, in FacturaInput) (*Factura, error) {
	err := a.enTx(ctx, func(tx pgx.Tx) error {
		var estado, codDoc string
		if err := tx.QueryRow(ctx, `SELECT estado, cod_doc FROM facturas WHERE id = $1 AND emisor_id = $2 FOR UPDATE`, id, em.ID).Scan(&estado, &codDoc); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("no existe la factura %d", id)
			}
			return err
		}
		if codDoc != sri.CodDocFactura {
			return fmt.Errorf("el comprobante %d es una nota de crédito: corrígela con editar_nota_credito", id)
		}
		if !Editable(estado) {
			return fmt.Errorf("la factura %d está %s y ya no se puede editar", id, estado)
		}
		if _, err := a.guardarBorrador(ctx, tx, em, id, in, nil); err != nil {
			return err
		}
		return a.auditar(ctx, tx, em.ID, "editar", "factura", id, in)
	})
	if err != nil {
		return nil, err
	}
	return a.ObtenerFactura(ctx, em.ID, id)
}

func (a *App) EliminarBorrador(ctx context.Context, emisorID, id int64) error {
	return a.enTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM facturas WHERE id = $1 AND emisor_id = $2 AND estado = 'borrador'`, id, emisorID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return fmt.Errorf("la factura %d no existe o ya no es un borrador", id)
		}
		return a.auditar(ctx, tx, emisorID, "eliminar", "factura", id, nil)
	})
}

type FiltroFacturas struct {
	Tipo    string `json:"tipo,omitempty" jsonschema:"factura o nota_credito; vacío lista ambos"`
	Estado  string `json:"estado,omitempty" jsonschema:"borrador, firmada, enviada, autorizada, devuelta, no_autorizada o anulada"`
	Cliente string `json:"cliente,omitempty" jsonschema:"identificación o parte del nombre del cliente"`
	Desde   string `json:"desde,omitempty" jsonschema:"fecha inicial YYYY-MM-DD"`
	Hasta   string `json:"hasta,omitempty" jsonschema:"fecha final YYYY-MM-DD"`
	Limite  int    `json:"limite,omitempty" jsonschema:"máximo de resultados; por omisión 30"`
}

type FacturaResumen struct {
	ID           int64           `json:"id"`
	Tipo         string          `json:"tipo"`
	Numero       string          `json:"numero,omitempty"`
	Estado       string          `json:"estado"`
	Ambiente     int             `json:"ambiente"`
	Fecha        *time.Time      `json:"fecha_emision,omitempty"`
	Cliente      string          `json:"cliente"`
	ClienteID    string          `json:"identificacion"`
	ImporteTotal decimal.Decimal `json:"importe_total"`
	CreadoEn     time.Time       `json:"creado_en"`
	Problema     string          `json:"problema,omitempty"`
}

func (a *App) ListarFacturas(ctx context.Context, emisorID int64, fl FiltroFacturas) ([]FacturaResumen, error) {
	if fl.Limite <= 0 || fl.Limite > 500 {
		fl.Limite = 30
	}
	var desde, hasta *time.Time
	for _, p := range []struct {
		s   string
		dst **time.Time
	}{{fl.Desde, &desde}, {fl.Hasta, &hasta}} {
		if p.s == "" {
			continue
		}
		t, err := time.Parse("2006-01-02", p.s)
		if err != nil {
			return nil, fmt.Errorf("fecha inválida %q (usa YYYY-MM-DD)", p.s)
		}
		*p.dst = &t
	}
	codDoc := ""
	switch fl.Tipo {
	case "":
	case "factura", sri.CodDocFactura:
		codDoc = sri.CodDocFactura
	case "nota_credito", "nota de crédito", "nota_de_credito", sri.CodDocNotaCredito:
		codDoc = sri.CodDocNotaCredito
	default:
		return nil, fmt.Errorf("tipo %q desconocido: usa factura o nota_credito", fl.Tipo)
	}
	rows, err := a.DB.Query(ctx, `SELECT f.id, f.cod_doc, p.establecimiento, p.punto_emision, f.secuencial, f.estado, f.ambiente, f.fecha_emision,
		f.comprador_razon_social, f.comprador_identificacion, f.importe_total, f.creado_en, f.mensajes_sri`+facturaFrom+`
		WHERE f.emisor_id = $1
		  AND ($2 = '' OR f.estado = $2)
		  AND ($3 = '' OR f.comprador_identificacion = $3 OR f.comprador_razon_social ILIKE '%' || $3 || '%')
		  AND ($4::date IS NULL OR COALESCE(f.fecha_emision, f.creado_en::date) >= $4)
		  AND ($5::date IS NULL OR COALESCE(f.fecha_emision, f.creado_en::date) <= $5)
		  AND ($7 = '' OR f.cod_doc = $7)
		ORDER BY COALESCE(f.fecha_emision, f.creado_en::date) DESC, f.id DESC LIMIT $6`,
		emisorID, fl.Estado, strings.TrimSpace(fl.Cliente), desde, hasta, fl.Limite, codDoc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FacturaResumen{}
	for rows.Next() {
		var r FacturaResumen
		var estab, pto, cod string
		var sec *int64
		var ms []sri.Mensaje
		if err := rows.Scan(&r.ID, &cod, &estab, &pto, &sec, &r.Estado, &r.Ambiente, &r.Fecha, &r.Cliente, &r.ClienteID, &r.ImporteTotal, &r.CreadoEn, &ms); err != nil {
			return nil, err
		}
		r.Numero = numero(estab, pto, sec)
		r.Tipo = NombreDoc(cod)
		if (r.Estado == EstDevuelta || r.Estado == EstNoAutorizada) && len(ms) > 0 {
			r.Problema = ms[0].String()
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
