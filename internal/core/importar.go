package core

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"facturador/internal/sri"

	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

const (
	OrigenFacturador = "facturador"
	OrigenImportada  = "importada"
)

// ImportarInput es una factura hecha con otro sistema (por ejemplo el
// Facturador del SRI) que se guarda para tener el historial completo.
type ImportarInput struct {
	Numero            string `json:"numero"`                       // 001-001-000000001
	FechaEmision      string `json:"fecha_emision"`                // YYYY-MM-DD
	ClaveAcceso       string `json:"clave_acceso"`                 // 49 dígitos
	FechaAutorizacion string `json:"fecha_autorizacion,omitempty"` // RFC 3339; vacío si no se conoce
	Estado            string `json:"estado"`                       // autorizada o anulada
	MotivoAnulacion   string `json:"motivo_anulacion,omitempty"`
	Cliente           string `json:"cliente"` // identificación de un cliente ya guardado
	// Razón social y dirección tal como salen en la factura original, si
	// difieren de las del cliente guardado hoy.
	RazonSocialComprador string      `json:"razon_social_comprador,omitempty"`
	DireccionComprador   string      `json:"direccion_comprador,omitempty"`
	FormaPago            string      `json:"forma_pago,omitempty"`
	Items                []ItemInput `json:"items"`
	// TotalEsperado es el importe total del comprobante original: si lo
	// calculado no coincide, no se importa.
	TotalEsperado string `json:"total_esperado"`
	// XML es el comprobante firmado tal como lo devuelve el SRI, si se tiene.
	XML           string `json:"xml,omitempty"`
	Observaciones string `json:"observaciones,omitempty"`
}

// ImportarFactura guarda una factura emitida con otro sistema. Comprueba que
// la clave de acceso corresponda al emisor, al número y a la fecha, y que los
// totales coincidan con el original. Si ya existe esa clave, no hace nada y
// devuelve creada=false.
func (a *App) ImportarFactura(ctx context.Context, em *Emisor, in ImportarInput) (f *Factura, creada bool, err error) {
	partes := strings.Split(strings.TrimSpace(in.Numero), "-")
	if len(partes) != 3 || len(partes[0]) != 3 || len(partes[1]) != 3 || len(partes[2]) != 9 {
		return nil, false, fmt.Errorf("número %q inválido: usa 001-001-000000001", in.Numero)
	}
	sec, err := strconv.ParseInt(partes[2], 10, 64)
	if err != nil || sec <= 0 {
		return nil, false, fmt.Errorf("secuencial inválido en %q", in.Numero)
	}
	fecha, err := time.Parse("2006-01-02", in.FechaEmision)
	if err != nil {
		return nil, false, fmt.Errorf("%s: fecha_emision inválida (usa YYYY-MM-DD)", in.Numero)
	}
	clave := strings.TrimSpace(in.ClaveAcceso)
	if !sri.ValidarClaveAcceso(clave) {
		return nil, false, fmt.Errorf("%s: clave de acceso inválida", in.Numero)
	}
	// La clave dice fecha, tipo, RUC, ambiente, serie y secuencial: tienen que coincidir.
	esperado := fecha.Format("02012006") + sri.CodDocFactura + em.RUC
	if !strings.HasPrefix(clave, esperado) || clave[24:30] != partes[0]+partes[1] || clave[30:39] != partes[2] {
		return nil, false, fmt.Errorf("%s: la clave de acceso no corresponde a este número, fecha o emisor", in.Numero)
	}
	ambiente := int(clave[23] - '0')
	if ambiente != sri.AmbientePruebas && ambiente != sri.AmbienteProduccion {
		return nil, false, fmt.Errorf("%s: ambiente inválido en la clave", in.Numero)
	}
	if in.Estado != EstAutorizada && in.Estado != EstAnulada {
		return nil, false, fmt.Errorf("%s: estado debe ser autorizada o anulada", in.Numero)
	}
	if in.Estado == EstAnulada && sri.Limpiar(in.MotivoAnulacion) == "" {
		in.MotivoAnulacion = "Anulada en SRI en línea (importada)"
	}
	var fechaAut *time.Time
	if in.FechaAutorizacion != "" {
		t, err := time.Parse(time.RFC3339, in.FechaAutorizacion)
		if err != nil {
			return nil, false, fmt.Errorf("%s: fecha_autorizacion inválida (usa RFC 3339)", in.Numero)
		}
		fechaAut = &t
	}
	if in.XML != "" && !strings.Contains(in.XML, "<claveAcceso>"+clave+"</claveAcceso>") {
		return nil, false, fmt.Errorf("%s: el XML no corresponde a la clave de acceso", in.Numero)
	}

	var id int64
	err = a.enTx(ctx, func(tx pgx.Tx) error {
		var existe int64
		err := tx.QueryRow(ctx, `SELECT id FROM facturas WHERE clave_acceso = $1`, clave).Scan(&existe)
		if err == nil {
			id = existe
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		cli, err := a.ObtenerCliente(ctx, tx, em.ID, in.Cliente)
		if err != nil {
			return fmt.Errorf("%s: %w", in.Numero, err)
		}
		lineas, tot, err := a.resolverLineas(ctx, tx, em.ID, in.Items)
		if err != nil {
			return fmt.Errorf("%s: %w", in.Numero, err)
		}
		if in.TotalEsperado == "" {
			return fmt.Errorf("%s: falta total_esperado para comprobar los valores", in.Numero)
		}
		if esp, err := decimal.NewFromString(in.TotalEsperado); err != nil || !esp.Equal(tot.ImporteTotal) {
			return fmt.Errorf("%s: el total calculado %s no coincide con el original %s", in.Numero, tot.ImporteTotal.StringFixed(2), in.TotalEsperado)
		}
		razon, dir := cli.RazonSocial, cli.Direccion
		if r := sri.Limpiar(in.RazonSocialComprador); r != "" {
			razon = r
		}
		if d := sri.Limpiar(in.DireccionComprador); d != "" {
			dir = d
		}
		if in.FormaPago == "" {
			in.FormaPago = sri.FormaPagoPredeterminada
		}
		if sri.FormasPago[in.FormaPago] == "" {
			return fmt.Errorf("%s: forma de pago %q desconocida", in.Numero, in.FormaPago)
		}
		// Punto de emisión del otro sistema: se crea si no existe, sin volverlo el predeterminado.
		var pe int64
		if err := tx.QueryRow(ctx, `INSERT INTO puntos_emision (emisor_id, establecimiento, punto_emision)
			VALUES ($1, $2, $3) ON CONFLICT (emisor_id, establecimiento, punto_emision) DO UPDATE SET establecimiento = EXCLUDED.establecimiento
			RETURNING id`, em.ID, partes[0], partes[1]).Scan(&pe); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO facturas (origen, emisor_id, punto_emision_id, cliente_id, ambiente,
			comprador_tipo_id, comprador_identificacion, comprador_razon_social, comprador_direccion, comprador_email,
			forma_pago, subtotal, total_descuento, total_iva, importe_total, observaciones, creado_por)
			VALUES ('importada',$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16) RETURNING id`,
			em.ID, pe, cli.ID, ambiente, cli.TipoIdentificacion, cli.Identificacion, razon, dir, cli.Email,
			in.FormaPago, tot.TotalSinImpuestos, tot.TotalDescuento, tot.TotalIVA, tot.ImporteTotal, sri.Limpiar(in.Observaciones), actor(ctx)).Scan(&id); err != nil {
			return err
		}
		for _, l := range lineas {
			if _, err := tx.Exec(ctx, `INSERT INTO factura_lineas (factura_id, orden, producto_id, codigo, descripcion, cantidad,
				precio_unitario, descuento, iva_codigo_porcentaje, iva_tarifa, subtotal, iva_valor)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, id, l.Orden, l.ProductoID, l.Codigo, l.Descripcion, l.Cantidad,
				l.PrecioUnitario, l.Descuento, l.IVACodigoPorcentaje, l.IVATarifa, l.Subtotal, l.IVAValor); err != nil {
				return err
			}
		}
		var xml *string
		if in.XML != "" {
			xml = &in.XML
		}
		if _, err := tx.Exec(ctx, `UPDATE facturas SET estado = $2, secuencial = $3, clave_acceso = $4, fecha_emision = $5,
			numero_autorizacion = $9, fecha_autorizacion = $6, xml_firmado = $7, anulada_motivo = $8, emitida_en = $6
			WHERE id = $1`, id, in.Estado, sec, clave, fecha, fechaAut, xml, sri.Limpiar(in.MotivoAnulacion), clave); err != nil {
			return err
		}
		// Si algún día se emite por ese punto, la numeración sigue después de lo importado.
		if _, err := tx.Exec(ctx, `INSERT INTO secuenciales (punto_emision_id, ambiente, cod_doc, ultimo) VALUES ($1, $2, '01', $3)
			ON CONFLICT (punto_emision_id, ambiente, cod_doc) DO UPDATE SET ultimo = GREATEST(secuenciales.ultimo, EXCLUDED.ultimo)`,
			pe, ambiente, sec); err != nil {
			return err
		}
		creada = true
		return a.auditar(ctx, tx, em.ID, "importar", "factura", id, map[string]any{"numero": in.Numero, "clave_acceso": clave, "con_xml": in.XML != ""})
	})
	if err != nil {
		return nil, false, err
	}
	f, err = a.ObtenerFactura(ctx, em.ID, id)
	return f, creada, err
}
