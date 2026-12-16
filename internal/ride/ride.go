// Package ride genera el RIDE: la representación impresa (PDF) de la factura
// o de la nota de crédito.
package ride

import (
	"bytes"
	"fmt"
	"image/png"
	"strings"
	"time"

	"facturador/internal/sri"

	"github.com/boombuler/barcode"
	"github.com/boombuler/barcode/code128"
	"github.com/go-pdf/fpdf"
	"github.com/shopspring/decimal"
)

type Linea struct {
	Codigo         string
	Descripcion    string
	Cantidad       decimal.Decimal
	PrecioUnitario decimal.Decimal
	Descuento      decimal.Decimal
	Subtotal       decimal.Decimal
}

type Datos struct {
	// CodDoc es el tipo de comprobante: 01 factura (por omisión) o 04 nota de crédito.
	CodDoc string
	// Solo en notas de crédito.
	DocModificado      string
	FechaDocModificado *time.Time
	Motivo             string

	Emisor             sri.Emisor
	Comprador          sri.Comprador
	Email              string
	Numero             string
	ClaveAcceso        string
	NumeroAutorizacion string
	FechaAutorizacion  *time.Time
	FechaEmision       time.Time
	Lineas             []Linea
	Grupos             []sri.GrupoIVA
	TotalSinImpuestos  decimal.Decimal
	TotalDescuento     decimal.Decimal
	TotalIVA           decimal.Decimal
	ImporteTotal       decimal.Decimal
	FormaPago          string
	PlazoDias          int
	InfoAdicional      []sri.CampoAdicional
	// Marca de agua cuando todavía no es un comprobante válido.
	Marca string
}

const (
	mx    = 10.0
	ancho = 190.0
)

func Generar(d Datos) ([]byte, error) {
	if d.CodDoc == "" {
		d.CodDoc = sri.CodDocFactura
	}
	esNC := d.CodDoc == sri.CodDocNotaCredito
	titulo := sri.NombresDoc[d.CodDoc]
	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.SetMargins(mx, mx, mx)
	pdf.SetAutoPageBreak(true, 15)
	pdf.SetCreator("Facturador - desarrollado por AI-2U (ai-2u.com)", true)
	tr := pdf.UnicodeTranslatorFromDescriptor("")
	pdf.SetDrawColor(120, 120, 120)
	pdf.SetLineWidth(0.25)
	pdf.SetFooterFunc(func() {
		pdf.SetY(-10)
		pdf.SetFont("Helvetica", "", 7)
		pdf.SetTextColor(120, 120, 120)
		pie := "Factura"
		if esNC {
			pie = "Nota de crédito"
		}
		pdf.CellFormat(0, 4, tr(fmt.Sprintf("%s %s · página %d", pie, d.Numero, pdf.PageNo())), "", 0, "R", false, 0, "")
		pdf.SetTextColor(0, 0, 0)
	})
	pdf.AddPage()

	if d.Marca != "" {
		pdf.SetFont("Helvetica", "B", 46)
		pdf.SetTextColor(235, 235, 235)
		pdf.TransformBegin()
		pdf.TransformRotate(35, 105, 160)
		pdf.Text(30, 175, tr(d.Marca))
		pdf.TransformEnd()
		pdf.SetTextColor(0, 0, 0)
	}

	e := d.Emisor
	top := mx

	// Columna izquierda: emisor.
	izqW := 94.0
	pdf.SetXY(mx, top)
	nombre := e.NombreComercial
	if nombre == "" {
		nombre = e.RazonSocial
	}
	pdf.SetFont("Helvetica", "B", 16)
	pdf.MultiCell(izqW, 7, tr(nombre), "", "L", false)
	yCaja := pdf.GetY() + 3
	pdf.SetXY(mx+2, yCaja+2)
	campo := func(et, val string) {
		if val == "" {
			return
		}
		pdf.SetX(mx + 2)
		pdf.SetFont("Helvetica", "B", 8)
		pdf.MultiCell(izqW-4, 4, tr(et), "", "L", false)
		pdf.SetX(mx + 2)
		pdf.SetFont("Helvetica", "", 8)
		pdf.MultiCell(izqW-4, 4, tr(val), "", "L", false)
		pdf.Ln(1)
	}
	pdf.SetFont("Helvetica", "B", 9)
	pdf.MultiCell(izqW-4, 4.5, tr(e.RazonSocial), "", "L", false)
	pdf.Ln(1)
	campo("Dirección matriz", e.DirMatriz)
	if e.DirEstablecimiento != "" && e.DirEstablecimiento != e.DirMatriz {
		campo("Dirección sucursal", e.DirEstablecimiento)
	}
	if e.ContribuyenteEspecial != "" {
		campo("Contribuyente especial nro.", e.ContribuyenteEspecial)
	}
	campo("Obligado a llevar contabilidad", siNo(e.ObligadoContabilidad))
	if l := sri.LeyendaRimpe(e.Regimen); l != "" {
		pdf.SetX(mx + 2)
		pdf.SetFont("Helvetica", "B", 8)
		pdf.MultiCell(izqW-4, 4, tr(l), "", "L", false)
		pdf.Ln(1)
	}
	if e.AgenteRetencion != "" {
		campo("Agente de retención", "Resolución nro. "+e.AgenteRetencion)
	}
	yIzq := pdf.GetY() + 1
	pdf.Rect(mx, yCaja, izqW, yIzq-yCaja, "D")

	// Columna derecha: datos del comprobante.
	derX := mx + izqW + 4
	derW := ancho - izqW - 4
	pdf.SetXY(derX+2, top+2)
	linea := func(txt string, est string, tam float64) {
		pdf.SetX(derX + 2)
		pdf.SetFont("Helvetica", est, tam)
		pdf.MultiCell(derW-4, tam*0.5, tr(txt), "", "L", false)
	}
	linea("R.U.C.: "+e.RUC, "B", 10)
	pdf.Ln(1)
	linea(titulo, "B", 12)
	linea("No. "+d.Numero, "", 10)
	pdf.Ln(1)
	linea("NÚMERO DE AUTORIZACIÓN", "B", 8)
	aut := d.NumeroAutorizacion
	if aut == "" {
		aut = "PENDIENTE"
	}
	linea(aut, "", 8)
	pdf.Ln(1)
	fa := "PENDIENTE"
	if d.FechaAutorizacion != nil {
		fa = d.FechaAutorizacion.Format("02/01/2006 15:04:05")
	}
	linea("FECHA Y HORA DE AUTORIZACIÓN: "+fa, "", 8)
	amb := "PRUEBAS"
	if e.Ambiente == sri.AmbienteProduccion {
		amb = "PRODUCCIÓN"
	}
	linea("AMBIENTE: "+amb, "", 8)
	linea("EMISIÓN: NORMAL", "", 8)
	pdf.Ln(1)
	linea("CLAVE DE ACCESO", "B", 8)
	if d.ClaveAcceso != "" {
		if img, err := codigoBarras(d.ClaveAcceso); err == nil {
			pdf.RegisterImageOptionsReader("barcode", fpdf.ImageOptions{ImageType: "PNG"}, bytes.NewReader(img))
			y := pdf.GetY() + 1
			pdf.ImageOptions("barcode", derX+2, y, derW-4, 12, false, fpdf.ImageOptions{ImageType: "PNG"}, 0, "")
			pdf.SetY(y + 13)
		}
		pdf.SetX(derX + 2)
		pdf.SetFont("Courier", "", 7.5)
		pdf.CellFormat(derW-4, 4, d.ClaveAcceso, "", 1, "C", false, 0, "")
	} else {
		linea("PENDIENTE", "", 8)
	}
	yDer := pdf.GetY() + 2
	pdf.Rect(derX, top, derW, yDer-top, "D")

	// Comprador.
	y := max(yIzq, yDer) + 4
	pdf.SetXY(mx, y)
	fila := func(et1, v1, et2, v2 string) {
		pdf.SetX(mx + 2)
		pdf.SetFont("Helvetica", "B", 8)
		pdf.CellFormat(42, 5, tr(et1), "", 0, "L", false, 0, "")
		pdf.SetFont("Helvetica", "", 8)
		pdf.CellFormat(78, 5, tr(recortar(v1, 60)), "", 0, "L", false, 0, "")
		pdf.SetFont("Helvetica", "B", 8)
		pdf.CellFormat(28, 5, tr(et2), "", 0, "L", false, 0, "")
		pdf.SetFont("Helvetica", "", 8)
		pdf.CellFormat(38, 5, tr(v2), "", 1, "L", false, 0, "")
	}
	pdf.Ln(1)
	fila("Razón social / Nombres:", d.Comprador.RazonSocial, "Identificación:", d.Comprador.Identificacion)
	if esNC {
		fila("Fecha de emisión:", d.FechaEmision.Format("02/01/2006"), "", "")
	} else {
		fila("Fecha de emisión:", d.FechaEmision.Format("02/01/2006"), "Guía de remisión:", "")
	}
	if d.Comprador.Direccion != "" {
		fila("Dirección:", d.Comprador.Direccion, "", "")
	}
	if esNC {
		pdf.Line(mx+2, pdf.GetY()+0.5, mx+ancho-2, pdf.GetY()+0.5)
		pdf.Ln(1)
		fsus := ""
		if d.FechaDocModificado != nil {
			fsus = d.FechaDocModificado.Format("02/01/2006")
		}
		fila("Comprobante que se modifica:", "FACTURA "+d.DocModificado, "Fecha emisión:", fsus)
		pdf.SetX(mx + 2)
		pdf.SetFont("Helvetica", "B", 8)
		pdf.CellFormat(42, 5, tr("Razón de modificación:"), "", 0, "L", false, 0, "")
		pdf.SetFont("Helvetica", "", 8)
		pdf.MultiCell(ancho-46, 5, tr(d.Motivo), "", "L", false)
	}
	pdf.Rect(mx, y, ancho, pdf.GetY()+1-y, "D")

	// Detalle.
	pdf.SetY(pdf.GetY() + 5)
	cols := []struct {
		t     string
		w     float64
		align string
	}{
		{"Cód. principal", 24, "L"}, {"Cant.", 18, "R"}, {"Descripción", 86, "L"},
		{"P. unitario", 22, "R"}, {"Descuento", 18, "R"}, {"P. total", 22, "R"},
	}
	pdf.SetFillColor(238, 238, 238)
	pdf.SetFont("Helvetica", "B", 7.5)
	for _, c := range cols {
		pdf.CellFormat(c.w, 6, tr(c.t), "1", 0, "C", true, 0, "")
	}
	pdf.Ln(-1)
	pdf.SetFont("Helvetica", "", 7.5)
	for _, l := range d.Lineas {
		desc := partir(pdf, tr(l.Descripcion), cols[2].w-2.5)
		h := 4.5 * float64(max(1, len(desc)))
		if pdf.GetY()+h > 270 {
			pdf.AddPage()
		}
		x0, y0 := pdf.GetX(), pdf.GetY()
		vals := []string{l.Codigo, cantidad(l.Cantidad), "", precio(l.PrecioUnitario), l.Descuento.StringFixed(2), l.Subtotal.StringFixed(2)}
		x := x0
		for i, c := range cols {
			pdf.Rect(x, y0, c.w, h, "D")
			if i == 2 {
				for k, txt := range desc {
					pdf.SetXY(x, y0+float64(k)*4.5)
					pdf.CellFormat(c.w, 4.5, txt, "", 0, "L", false, 0, "")
				}
			} else {
				pdf.SetXY(x, y0)
				pdf.CellFormat(c.w, 4.5, tr(vals[i]), "", 0, c.align, false, 0, "")
			}
			x += c.w
		}
		pdf.SetXY(x0, y0+h)
	}

	// Pie: información adicional y forma de pago a la izquierda; totales a la derecha.
	if pdf.GetY() > 215 {
		pdf.AddPage()
	}
	yPie := pdf.GetY() + 5
	infoW := 110.0
	pdf.SetXY(mx, yPie)
	pdf.SetFont("Helvetica", "B", 8)
	pdf.CellFormat(infoW, 6, tr("Información adicional"), "1", 1, "C", true, 0, "")
	info := append([]sri.CampoAdicional{}, d.InfoAdicional...)
	if d.Email != "" && !tieneCampo(info, "email") {
		info = append([]sri.CampoAdicional{{Nombre: "Email", Valor: d.Email}}, info...)
	}
	yInfo := pdf.GetY()
	for _, ca := range info {
		pdf.SetX(mx + 2)
		pdf.SetFont("Helvetica", "B", 7.5)
		pdf.CellFormat(30, 4.5, tr(ca.Nombre+":"), "", 0, "L", false, 0, "")
		pdf.SetFont("Helvetica", "", 7.5)
		pdf.MultiCell(infoW-34, 4.5, tr(ca.Valor), "", "L", false)
	}
	pdf.Rect(mx, yInfo, infoW, max(pdf.GetY()-yInfo, 6)+1, "D")
	pdf.SetY(max(pdf.GetY(), yInfo+6) + 4)
	// La nota de crédito no lleva forma de pago.
	if !esNC {
		pdf.SetFont("Helvetica", "B", 8)
		pdf.CellFormat(80, 6, tr("Forma de pago"), "1", 0, "C", true, 0, "")
		pdf.CellFormat(30, 6, tr("Valor"), "1", 1, "C", true, 0, "")
		pdf.SetFont("Helvetica", "", 7.5)
		fp := fmt.Sprintf("%s - %s", d.FormaPago, sri.FormasPago[d.FormaPago])
		if d.PlazoDias > 0 {
			fp = fmt.Sprintf("%s · %d días", fp, d.PlazoDias)
		}
		pdf.SetFont("Helvetica", "", 6.5)
		pdf.CellFormat(80, 6, tr(recortar(fp, 72)), "1", 0, "L", false, 0, "")
		pdf.SetFont("Helvetica", "", 7.5)
		pdf.CellFormat(30, 6, d.ImporteTotal.StringFixed(2), "1", 1, "R", false, 0, "")
	}

	totX := mx + infoW + 4
	totW := ancho - infoW - 4
	pdf.SetXY(totX, yPie)
	tot := func(et string, v decimal.Decimal, negrita bool) {
		pdf.SetX(totX)
		est := ""
		if negrita {
			est = "B"
		}
		pdf.SetFont("Helvetica", est, 7.5)
		pdf.CellFormat(totW-24, 5.5, tr(et), "1", 0, "L", false, 0, "")
		pdf.CellFormat(24, 5.5, v.StringFixed(2), "1", 1, "R", false, 0, "")
	}
	for _, g := range d.Grupos {
		tot("SUBTOTAL "+etiquetaGrupo(g), g.Base, false)
	}
	tot("SUBTOTAL SIN IMPUESTOS", d.TotalSinImpuestos, false)
	tot("TOTAL DESCUENTO", d.TotalDescuento, false)
	for _, g := range d.Grupos {
		if g.Tarifa.IsPositive() {
			tot("IVA "+g.Tarifa.String()+"%", g.Valor, false)
		}
	}
	if esNC {
		tot("VALOR TOTAL", d.ImporteTotal, true)
	} else {
		tot("PROPINA", decimal.Zero, false)
		tot("VALOR TOTAL", d.ImporteTotal, true)
	}

	var out bytes.Buffer
	if err := pdf.Output(&out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// partir corta un texto ya convertido a cp1252 en líneas que caben en ancho.
// (fpdf.SplitText asume UTF-8 y falla con acentos ya convertidos.)
func partir(pdf *fpdf.Fpdf, txt string, ancho float64) []string {
	var lineas []string
	actual := ""
	for _, palabra := range strings.Fields(txt) {
		prueba := palabra
		if actual != "" {
			prueba = actual + " " + palabra
		}
		if pdf.GetStringWidth(prueba) <= ancho || actual == "" {
			actual = prueba
			continue
		}
		lineas = append(lineas, actual)
		actual = palabra
	}
	if actual != "" {
		lineas = append(lineas, actual)
	}
	// Palabras más largas que el ancho: se cortan por caracteres.
	var out []string
	for _, l := range lineas {
		for pdf.GetStringWidth(l) > ancho && len(l) > 1 {
			n := len(l)
			for n > 1 && pdf.GetStringWidth(l[:n]) > ancho {
				n--
			}
			out = append(out, l[:n])
			l = l[n:]
		}
		out = append(out, l)
	}
	return out
}

func etiquetaGrupo(g sri.GrupoIVA) string {
	switch g.CodigoPorcentaje {
	case "6":
		return "NO OBJETO DE IVA"
	case "7":
		return "EXENTO DE IVA"
	}
	return g.Tarifa.String() + "%"
}

func codigoBarras(clave string) ([]byte, error) {
	raw, err := code128.Encode(clave)
	if err != nil {
		return nil, err
	}
	bc, err := barcode.Scale(raw, 1200, 120)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, bc); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func cantidad(d decimal.Decimal) string {
	if d.Equal(d.Truncate(0)) {
		return d.StringFixed(0)
	}
	return d.String()
}

func precio(d decimal.Decimal) string {
	if d.Equal(d.Round(2)) {
		return d.StringFixed(2)
	}
	return d.String()
}

func siNo(b bool) string {
	if b {
		return "SI"
	}
	return "NO"
}

func recortar(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func tieneCampo(cs []sri.CampoAdicional, nombre string) bool {
	for _, c := range cs {
		if strings.EqualFold(c.Nombre, nombre) {
			return true
		}
	}
	return false
}
