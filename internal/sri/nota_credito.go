package sri

import (
	"errors"
	"fmt"
	"regexp"
	"time"
)

// NotaCredito es el comprobante 04 (ficha técnica, esquema NotaCredito
// v1.1.0). Modifica una factura autorizada: devolución, descuento posterior o
// corrección de valores. Los datos del comprador son los de la factura.
type NotaCredito struct {
	Emisor           Emisor
	Comprador        Comprador
	FechaEmision     time.Time
	Secuencial       int64
	ClaveAcceso      string
	NumDocModificado string    // 001-001-000000123
	FechaDocSustento time.Time // fecha de emisión de la factura
	Motivo           string
	Detalles         []Detalle
	InfoAdicional    []CampoAdicional
}

var reNumDoc = regexp.MustCompile(`^[0-9]{3}-[0-9]{3}-[0-9]{9}$`)

// XML devuelve la nota de crédito sin firmar, en forma canónica.
func (n *NotaCredito) XML() (string, error) {
	if err := n.validar(); err != nil {
		return "", err
	}
	t, err := Calcular(n.Detalles)
	if err != nil {
		return "", err
	}
	e := n.Emisor
	w := &xw{}
	w.open("notaCredito", "id", "comprobante", "version", "1.1.0")
	infoTributaria(w, e, n.ClaveAcceso, CodDocNotaCredito, n.Secuencial)

	w.open("infoNotaCredito")
	w.el("fechaEmision", n.FechaEmision.Format("02/01/2006"))
	w.opt("dirEstablecimiento", Limpiar(e.DirEstablecimiento))
	c := n.Comprador
	w.el("tipoIdentificacionComprador", c.TipoIdentificacion)
	w.el("razonSocialComprador", Limpiar(c.RazonSocial))
	w.el("identificacionComprador", c.Identificacion)
	w.opt("contribuyenteEspecial", e.ContribuyenteEspecial)
	if e.ObligadoContabilidad {
		w.el("obligadoContabilidad", "SI")
	} else {
		w.el("obligadoContabilidad", "NO")
	}
	w.el("codDocModificado", CodDocFactura)
	w.el("numDocModificado", n.NumDocModificado)
	w.el("fechaEmisionDocSustento", n.FechaDocSustento.Format("02/01/2006"))
	w.el("totalSinImpuestos", m2(t.TotalSinImpuestos))
	w.el("valorModificacion", m2(t.ImporteTotal))
	w.el("moneda", "DOLAR")
	w.open("totalConImpuestos")
	for _, g := range t.Grupos {
		w.open("totalImpuesto")
		w.el("codigo", CodigoImpuestoIVA)
		w.el("codigoPorcentaje", g.CodigoPorcentaje)
		w.el("baseImponible", m2(g.Base))
		w.el("valor", m2(g.Valor))
		w.close("totalImpuesto")
	}
	w.close("totalConImpuestos")
	w.el("motivo", Limpiar(n.Motivo))
	w.close("infoNotaCredito")

	w.open("detalles")
	for i, d := range n.Detalles {
		l := t.Lineas[i]
		w.open("detalle")
		w.opt("codigoInterno", Limpiar(d.CodigoPrincipal))
		w.el("descripcion", Limpiar(d.Descripcion))
		w.el("cantidad", m6(d.Cantidad))
		w.el("precioUnitario", m6(d.PrecioUnitario))
		w.el("descuento", m2(d.Descuento))
		w.el("precioTotalSinImpuesto", m2(l.Subtotal))
		w.open("impuestos")
		w.open("impuesto")
		w.el("codigo", CodigoImpuestoIVA)
		w.el("codigoPorcentaje", d.IVACodigoPorcentaje)
		w.el("tarifa", m2(l.IVATarifa))
		w.el("baseImponible", m2(l.Subtotal))
		w.el("valor", m2(l.IVAValor))
		w.close("impuesto")
		w.close("impuestos")
		w.close("detalle")
	}
	w.close("detalles")

	infoAdicional(w, n.InfoAdicional)
	w.close("notaCredito")
	return w.String(), nil
}

func (n *NotaCredito) validar() error {
	if err := validarComun(n.Emisor, n.ClaveAcceso, n.Comprador, n.InfoAdicional, n.Detalles); err != nil {
		return err
	}
	switch {
	case n.Comprador.TipoIdentificacion == IDConsumidorFinal:
		return errors.New("el SRI no acepta notas de crédito a consumidor final")
	case !reNumDoc.MatchString(n.NumDocModificado):
		return fmt.Errorf("número de la factura modificada inválido: %q", n.NumDocModificado)
	case n.FechaDocSustento.IsZero() || n.FechaDocSustento.After(n.FechaEmision):
		return errors.New("la fecha de la factura modificada falta o es posterior a la nota de crédito")
	case Limpiar(n.Motivo) == "":
		return errors.New("falta el motivo de la nota de crédito")
	case len([]rune(Limpiar(n.Motivo))) > 300:
		return errors.New("el motivo supera 300 caracteres")
	}
	return nil
}
