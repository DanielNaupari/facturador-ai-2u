package sri

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"time"

	"github.com/shopspring/decimal"
)

// Emisor son los datos tributarios que van en infoTributaria e infoFactura.
type Emisor struct {
	Ambiente              int
	RUC                   string
	RazonSocial           string
	NombreComercial       string
	DirMatriz             string
	DirEstablecimiento    string
	Estab                 string
	PtoEmi                string
	ContribuyenteEspecial string // número de resolución
	ObligadoContabilidad  bool
	AgenteRetencion       string // número de resolución
	Regimen               string
}

type Comprador struct {
	TipoIdentificacion string `json:"tipo_identificacion"`
	Identificacion     string `json:"identificacion"`
	RazonSocial        string `json:"razon_social"`
	Direccion          string `json:"direccion,omitempty"`
}

type Detalle struct {
	CodigoPrincipal     string
	Descripcion         string
	Cantidad            decimal.Decimal
	PrecioUnitario      decimal.Decimal
	Descuento           decimal.Decimal
	IVACodigoPorcentaje string
}

type Pago struct {
	FormaPago    string
	Total        decimal.Decimal
	Plazo        int
	UnidadTiempo string
}

type CampoAdicional struct {
	Nombre string `json:"nombre"`
	Valor  string `json:"valor"`
}

type Factura struct {
	Emisor        Emisor
	Comprador     Comprador
	FechaEmision  time.Time
	Secuencial    int64
	ClaveAcceso   string
	Detalles      []Detalle
	FormaPago     string
	PlazoDias     int
	InfoAdicional []CampoAdicional
}

// LineaCalculada es una línea con sus valores ya redondeados.
type LineaCalculada struct {
	Subtotal  decimal.Decimal // precioTotalSinImpuesto
	IVATarifa decimal.Decimal
	IVAValor  decimal.Decimal
}

// GrupoIVA es un totalImpuesto: base y valor por código de porcentaje.
type GrupoIVA struct {
	CodigoPorcentaje string          `json:"codigo_porcentaje"`
	Nombre           string          `json:"nombre"`
	Tarifa           decimal.Decimal `json:"tarifa"`
	Base             decimal.Decimal `json:"base"`
	Valor            decimal.Decimal `json:"valor"`
}

type Totales struct {
	Lineas            []LineaCalculada
	Grupos            []GrupoIVA
	TotalSinImpuestos decimal.Decimal
	TotalDescuento    decimal.Decimal
	TotalIVA          decimal.Decimal
	ImporteTotal      decimal.Decimal
}

var cien = decimal.NewFromInt(100)

// Calcular redondea cada línea a 2 decimales y agrupa el IVA por tarifa.
// El IVA de cada grupo se calcula sobre la base del grupo (no sumando el IVA
// de las líneas), que es como lo recalcula el SRI.
func Calcular(detalles []Detalle) (Totales, error) {
	var t Totales
	if len(detalles) == 0 {
		return t, errors.New("la factura no tiene líneas")
	}
	grupos := map[string]*GrupoIVA{}
	for i, d := range detalles {
		tarifa, ok := TarifasIVA[d.IVACodigoPorcentaje]
		if !ok {
			return t, fmt.Errorf("línea %d: código de IVA %q no soportado", i+1, d.IVACodigoPorcentaje)
		}
		if !d.Cantidad.IsPositive() {
			return t, fmt.Errorf("línea %d: la cantidad debe ser mayor que cero", i+1)
		}
		if d.PrecioUnitario.IsNegative() || d.Descuento.IsNegative() {
			return t, fmt.Errorf("línea %d: precio y descuento no pueden ser negativos", i+1)
		}
		bruto := d.Cantidad.Mul(d.PrecioUnitario).Round(2)
		desc := d.Descuento.Round(2)
		if desc.GreaterThan(bruto) {
			return t, fmt.Errorf("línea %d: el descuento supera el valor de la línea", i+1)
		}
		sub := bruto.Sub(desc)
		iva := sub.Mul(tarifa.Porcentaje).Div(cien).Round(2)
		t.Lineas = append(t.Lineas, LineaCalculada{Subtotal: sub, IVATarifa: tarifa.Porcentaje, IVAValor: iva})
		t.TotalSinImpuestos = t.TotalSinImpuestos.Add(sub)
		t.TotalDescuento = t.TotalDescuento.Add(desc)
		g := grupos[tarifa.Codigo]
		if g == nil {
			g = &GrupoIVA{CodigoPorcentaje: tarifa.Codigo, Nombre: tarifa.Nombre, Tarifa: tarifa.Porcentaje}
			grupos[tarifa.Codigo] = g
		}
		g.Base = g.Base.Add(sub)
	}
	for _, g := range grupos {
		g.Valor = g.Base.Mul(g.Tarifa).Div(cien).Round(2)
		t.TotalIVA = t.TotalIVA.Add(g.Valor)
		t.Grupos = append(t.Grupos, *g)
	}
	sort.Slice(t.Grupos, func(i, j int) bool {
		a, _ := strconv.Atoi(t.Grupos[i].CodigoPorcentaje)
		b, _ := strconv.Atoi(t.Grupos[j].CodigoPorcentaje)
		return a < b
	})
	t.ImporteTotal = t.TotalSinImpuestos.Add(t.TotalIVA)
	return t, nil
}

func m2(d decimal.Decimal) string { return d.StringFixed(2) }
func m6(d decimal.Decimal) string { return d.StringFixed(6) }

// XML devuelve el comprobante sin firmar, ya en forma canónica y sin la
// declaración <?xml?>. Es lo que se firma.
func (f *Factura) XML() (string, error) {
	if err := f.validar(); err != nil {
		return "", err
	}
	t, err := Calcular(f.Detalles)
	if err != nil {
		return "", err
	}
	e := f.Emisor
	w := &xw{}
	w.open("factura", "id", "comprobante", "version", "1.1.0")
	infoTributaria(w, e, f.ClaveAcceso, CodDocFactura, f.Secuencial)

	w.open("infoFactura")
	w.el("fechaEmision", f.FechaEmision.Format("02/01/2006"))
	w.opt("dirEstablecimiento", Limpiar(e.DirEstablecimiento))
	w.opt("contribuyenteEspecial", e.ContribuyenteEspecial)
	if e.ObligadoContabilidad {
		w.el("obligadoContabilidad", "SI")
	} else {
		w.el("obligadoContabilidad", "NO")
	}
	c := f.Comprador
	w.el("tipoIdentificacionComprador", c.TipoIdentificacion)
	w.el("razonSocialComprador", Limpiar(c.RazonSocial))
	w.el("identificacionComprador", c.Identificacion)
	w.opt("direccionComprador", Limpiar(c.Direccion))
	w.el("totalSinImpuestos", m2(t.TotalSinImpuestos))
	w.el("totalDescuento", m2(t.TotalDescuento))
	w.open("totalConImpuestos")
	for _, g := range t.Grupos {
		w.open("totalImpuesto")
		w.el("codigo", CodigoImpuestoIVA)
		w.el("codigoPorcentaje", g.CodigoPorcentaje)
		w.el("baseImponible", m2(g.Base))
		w.el("tarifa", m2(g.Tarifa))
		w.el("valor", m2(g.Valor))
		w.close("totalImpuesto")
	}
	w.close("totalConImpuestos")
	w.el("propina", "0.00")
	w.el("importeTotal", m2(t.ImporteTotal))
	w.el("moneda", "DOLAR")
	w.open("pagos")
	w.open("pago")
	w.el("formaPago", f.FormaPago)
	w.el("total", m2(t.ImporteTotal))
	if f.PlazoDias > 0 {
		w.el("plazo", strconv.Itoa(f.PlazoDias))
		w.el("unidadTiempo", "dias")
	}
	w.close("pago")
	w.close("pagos")
	w.close("infoFactura")

	w.open("detalles")
	for i, d := range f.Detalles {
		l := t.Lineas[i]
		w.open("detalle")
		w.opt("codigoPrincipal", Limpiar(d.CodigoPrincipal))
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

	infoAdicional(w, f.InfoAdicional)
	w.close("factura")
	return w.String(), nil
}

// infoTributaria es el bloque común a todos los comprobantes.
func infoTributaria(w *xw, e Emisor, clave, codDoc string, secuencial int64) {
	w.open("infoTributaria")
	w.el("ambiente", strconv.Itoa(e.Ambiente))
	w.el("tipoEmision", "1")
	w.el("razonSocial", Limpiar(e.RazonSocial))
	w.opt("nombreComercial", Limpiar(e.NombreComercial))
	w.el("ruc", e.RUC)
	w.el("claveAcceso", clave)
	w.el("codDoc", codDoc)
	w.el("estab", e.Estab)
	w.el("ptoEmi", e.PtoEmi)
	w.el("secuencial", fmt.Sprintf("%09d", secuencial))
	w.el("dirMatriz", Limpiar(e.DirMatriz))
	w.opt("agenteRetencion", e.AgenteRetencion)
	w.opt("contribuyenteRimpe", LeyendaRimpe(e.Regimen))
	w.close("infoTributaria")
}

func infoAdicional(w *xw, cs []CampoAdicional) {
	var extra []CampoAdicional
	for _, ca := range cs {
		n, v := Limpiar(ca.Nombre), Limpiar(ca.Valor)
		if n != "" && v != "" {
			extra = append(extra, CampoAdicional{n, v})
		}
	}
	if len(extra) > 0 {
		w.open("infoAdicional")
		for _, ca := range extra {
			w.el("campoAdicional", ca.Valor, "nombre", ca.Nombre)
		}
		w.close("infoAdicional")
	}
}

func (f *Factura) validar() error {
	if err := validarComun(f.Emisor, f.ClaveAcceso, f.Comprador, f.InfoAdicional, f.Detalles); err != nil {
		return err
	}
	if FormasPago[f.FormaPago] == "" {
		return fmt.Errorf("forma de pago %q desconocida", f.FormaPago)
	}
	return nil
}

// validarComun revisa lo que comparten factura y nota de crédito.
func validarComun(e Emisor, clave string, c Comprador, info []CampoAdicional, detalles []Detalle) error {
	switch {
	case e.Ambiente != AmbientePruebas && e.Ambiente != AmbienteProduccion:
		return errors.New("ambiente inválido")
	case len(e.RUC) != 13:
		return errors.New("RUC del emisor inválido")
	case Limpiar(e.RazonSocial) == "" || Limpiar(e.DirMatriz) == "":
		return errors.New("faltan razón social o dirección matriz del emisor")
	case !ValidarClaveAcceso(clave):
		return errors.New("clave de acceso inválida")
	case len(info) > 15:
		return errors.New("máximo 15 campos adicionales")
	case Limpiar(c.RazonSocial) == "":
		return errors.New("falta la razón social del comprador")
	}
	for i, d := range detalles {
		if Limpiar(d.Descripcion) == "" {
			return fmt.Errorf("línea %d sin descripción", i+1)
		}
		if len([]rune(Limpiar(d.Descripcion))) > 300 {
			return fmt.Errorf("línea %d: la descripción supera 300 caracteres", i+1)
		}
		if len([]rune(d.CodigoPrincipal)) > 25 {
			return fmt.Errorf("línea %d: el código supera 25 caracteres", i+1)
		}
	}
	return nil
}
