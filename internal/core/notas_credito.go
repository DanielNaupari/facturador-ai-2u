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

// NotaCreditoInput es lo que se pide para crear o corregir una nota de crédito.
type NotaCreditoInput struct {
	Factura       string               `json:"factura" jsonschema:"factura autorizada que se modifica: id o número (001-001-000000123)"`
	Motivo        string               `json:"motivo" jsonschema:"razón de la nota de crédito, sale en el comprobante (p. ej. Devolución del servicio, Descuento por pronto pago)"`
	Items         []ItemInput          `json:"items,omitempty" jsonschema:"líneas a acreditar; vacío copia todas las líneas de la factura (nota de crédito por el total)"`
	InfoAdicional []sri.CampoAdicional `json:"info_adicional,omitempty" jsonschema:"campos adicionales que salen en la nota de crédito"`
	Observaciones string               `json:"observaciones,omitempty" jsonschema:"nota interna, no sale en el comprobante"`
}

// facturaSustento resuelve la factura que se va a modificar y comprueba que se pueda.
func (a *App) facturaSustento(ctx context.Context, q dbtx, em *Emisor, ref string) (*Factura, error) {
	ref = strings.TrimSpace(strings.TrimPrefix(ref, "#"))
	if ref == "" {
		return nil, errors.New("indica la factura que modifica la nota de crédito (id o número)")
	}
	var f *Factura
	var err error
	if id, perr := strconv.ParseInt(ref, 10, 64); perr == nil && !strings.Contains(ref, "-") && len(ref) < 9 {
		f, err = a.ObtenerFactura(ctx, em.ID, id)
	} else {
		f, err = a.BuscarComprobantePorNumero(ctx, em.ID, sri.CodDocFactura, ref)
	}
	if err != nil {
		return nil, err
	}
	switch {
	case f.CodDoc != sri.CodDocFactura:
		return nil, fmt.Errorf("el comprobante %d es una nota de crédito; indica la factura", f.ID)
	case f.Estado != EstAutorizada:
		return nil, fmt.Errorf("la factura %s está %s: solo se emiten notas de crédito sobre facturas autorizadas", etiquetaNumero(f), f.Estado)
	case f.Ambiente != em.Ambiente:
		return nil, fmt.Errorf("la factura %s es del ambiente de %s y el emisor está en %s", f.Numero, map[int]string{1: "pruebas", 2: "producción"}[f.Ambiente], em.NombreAmbiente())
	case f.Comprador.TipoIdentificacion == sri.IDConsumidorFinal:
		return nil, errors.New("el SRI no acepta notas de crédito a consumidor final")
	}
	return f, nil
}

func etiquetaNumero(f *Factura) string {
	if f.Numero != "" {
		return f.Numero
	}
	return fmt.Sprintf("#%d", f.ID)
}

// acreditado suma lo que ya cubren otras notas de crédito vigentes de la factura.
func (a *App) acreditado(ctx context.Context, q dbtx, facturaID, excepto int64) (decimal.Decimal, error) {
	var total decimal.Decimal
	err := q.QueryRow(ctx, `SELECT COALESCE(sum(importe_total), 0) FROM facturas
		WHERE doc_modificado_id = $1 AND id <> $2 AND estado IN ('firmada', 'enviada', 'autorizada')`, facturaID, excepto).Scan(&total)
	return total, err
}

func (a *App) validarSaldo(ctx context.Context, q dbtx, fac *Factura, excepto int64, total decimal.Decimal) error {
	previo, err := a.acreditado(ctx, q, fac.ID, excepto)
	if err != nil {
		return err
	}
	if saldo := fac.ImporteTotal.Sub(previo); total.GreaterThan(saldo) {
		return fmt.Errorf("la nota de crédito suma %s y a la factura %s solo le quedan %s por acreditar (total %s, ya acreditado %s)",
			total.StringFixed(2), fac.Numero, saldo.StringFixed(2), fac.ImporteTotal.StringFixed(2), previo.StringFixed(2))
	}
	return nil
}

// lineasDeFactura copia las líneas de la factura para una nota de crédito por el total.
func lineasDeFactura(fac *Factura) ([]Linea, sri.Totales, error) {
	var lineas []Linea
	var dets []sri.Detalle
	for i, l := range fac.Lineas {
		n := l
		n.Orden = i + 1
		lineas = append(lineas, n)
		dets = append(dets, sri.Detalle{CodigoPrincipal: l.Codigo, Descripcion: l.Descripcion, Cantidad: l.Cantidad,
			PrecioUnitario: l.PrecioUnitario, Descuento: l.Descuento, IVACodigoPorcentaje: l.IVACodigoPorcentaje})
	}
	tot, err := sri.Calcular(dets)
	return lineas, tot, err
}

// guardarNotaCredito crea (id == 0) o reemplaza una nota de crédito editable.
// El comprador es siempre el de la factura, no el del cliente actual.
func (a *App) guardarNotaCredito(ctx context.Context, tx pgx.Tx, em *Emisor, id int64, in NotaCreditoInput) (int64, error) {
	motivo := sri.Limpiar(in.Motivo)
	if motivo == "" {
		return 0, errors.New("indica el motivo de la nota de crédito (sale en el comprobante)")
	}
	if len([]rune(motivo)) > 300 {
		return 0, errors.New("el motivo supera 300 caracteres")
	}
	fac, err := a.facturaSustento(ctx, tx, em, in.Factura)
	if err != nil {
		return 0, err
	}
	var lineas []Linea
	var tot sri.Totales
	if len(in.Items) == 0 {
		lineas, tot, err = lineasDeFactura(fac)
	} else {
		lineas, tot, err = a.resolverLineas(ctx, tx, em.ID, in.Items)
	}
	if err != nil {
		return 0, err
	}
	if err := a.validarSaldo(ctx, tx, fac, id, tot.ImporteTotal); err != nil {
		return 0, err
	}
	info, err := validarInfoAdicional(in.InfoAdicional)
	if err != nil {
		return 0, err
	}
	c := fac.Comprador
	if id == 0 {
		err = tx.QueryRow(ctx, `INSERT INTO facturas (cod_doc, doc_modificado_id, motivo, emisor_id, punto_emision_id, cliente_id, ambiente,
			comprador_tipo_id, comprador_identificacion, comprador_razon_social, comprador_direccion, comprador_email,
			forma_pago, subtotal, total_descuento, total_iva, importe_total, info_adicional, observaciones, creado_por)
			VALUES ('04',$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19) RETURNING id`,
			fac.ID, motivo, em.ID, em.Punto.ID, fac.ClienteID, em.Ambiente, c.TipoIdentificacion, c.Identificacion, c.RazonSocial,
			c.Direccion, fac.CompradorEmail, fac.FormaPago, tot.TotalSinImpuestos, tot.TotalDescuento, tot.TotalIVA, tot.ImporteTotal,
			info, sri.Limpiar(in.Observaciones), actor(ctx)).Scan(&id)
		if err != nil {
			return 0, err
		}
	} else {
		var actual int64
		if err := tx.QueryRow(ctx, `SELECT doc_modificado_id FROM facturas WHERE id = $1`, id).Scan(&actual); err != nil {
			return 0, err
		}
		if actual != fac.ID {
			return 0, fmt.Errorf("la nota de crédito %d modifica otra factura; para cambiar de factura elimina el borrador y crea uno nuevo", id)
		}
		if _, err := tx.Exec(ctx, `UPDATE facturas SET motivo = $2, subtotal = $3, total_descuento = $4, total_iva = $5,
			importe_total = $6, info_adicional = $7, observaciones = $8 WHERE id = $1`,
			id, motivo, tot.TotalSinImpuestos, tot.TotalDescuento, tot.TotalIVA, tot.ImporteTotal, info, sri.Limpiar(in.Observaciones)); err != nil {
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

// CrearNotaCredito deja una nota de crédito en borrador. No va al SRI ni
// consume numeración.
func (a *App) CrearNotaCredito(ctx context.Context, em *Emisor, in NotaCreditoInput) (*Factura, error) {
	var id int64
	err := a.enTx(ctx, func(tx pgx.Tx) error {
		var err error
		if id, err = a.guardarNotaCredito(ctx, tx, em, 0, in); err != nil {
			return err
		}
		return a.auditar(ctx, tx, em.ID, "crear", "nota_credito", id, in)
	})
	if err != nil {
		return nil, err
	}
	return a.ObtenerFactura(ctx, em.ID, id)
}

// EditarNotaCredito reemplaza motivo y líneas de una nota de crédito en
// borrador, devuelta o no autorizada.
func (a *App) EditarNotaCredito(ctx context.Context, em *Emisor, id int64, in NotaCreditoInput) (*Factura, error) {
	err := a.enTx(ctx, func(tx pgx.Tx) error {
		var estado, codDoc string
		if err := tx.QueryRow(ctx, `SELECT estado, cod_doc FROM facturas WHERE id = $1 AND emisor_id = $2 FOR UPDATE`, id, em.ID).Scan(&estado, &codDoc); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("no existe la nota de crédito %d", id)
			}
			return err
		}
		if codDoc != sri.CodDocNotaCredito {
			return fmt.Errorf("el comprobante %d es una factura: corrígela con editar_factura", id)
		}
		if !Editable(estado) {
			return fmt.Errorf("la nota de crédito %d está %s y ya no se puede editar", id, estado)
		}
		if _, err := a.guardarNotaCredito(ctx, tx, em, id, in); err != nil {
			return err
		}
		return a.auditar(ctx, tx, em.ID, "editar", "nota_credito", id, in)
	})
	if err != nil {
		return nil, err
	}
	return a.ObtenerFactura(ctx, em.ID, id)
}

// NotasDeFactura lista las notas de crédito que modifican una factura.
func (a *App) NotasDeFactura(ctx context.Context, emisorID, facturaID int64) ([]FacturaResumen, error) {
	rows, err := a.DB.Query(ctx, `SELECT f.id, p.establecimiento, p.punto_emision, f.secuencial, f.estado, f.ambiente, f.fecha_emision,
		f.comprador_razon_social, f.comprador_identificacion, f.importe_total, f.creado_en`+facturaFrom+`
		WHERE f.emisor_id = $1 AND f.doc_modificado_id = $2 ORDER BY f.id`, emisorID, facturaID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (FacturaResumen, error) {
		var x FacturaResumen
		var estab, pto string
		var sec *int64
		err := r.Scan(&x.ID, &estab, &pto, &sec, &x.Estado, &x.Ambiente, &x.Fecha, &x.Cliente, &x.ClienteID, &x.ImporteTotal, &x.CreadoEn)
		x.Numero = numero(estab, pto, sec)
		x.Tipo = NombreDoc(sri.CodDocNotaCredito)
		return x, err
	})
}
