package core_test

import (
	"strings"
	"testing"

	"facturador/internal/core"
	"facturador/internal/sri"

	"github.com/shopspring/decimal"
)

func (e *entorno) facturaAutorizada(t *testing.T, items ...core.ItemInput) *core.Factura {
	t.Helper()
	f, err := e.App.CrearFactura(e.Ctx, e.Em, core.FacturaInput{Cliente: "1710034065001", Items: items})
	if err != nil {
		t.Fatal(err)
	}
	if f, err = e.App.EmitirFactura(e.Ctx, e.Em.ID, f.ID); err != nil || f.Estado != core.EstAutorizada {
		t.Fatalf("factura: %v %+v", err, f)
	}
	return f
}

func TestNotaCreditoTotalYParcial(t *testing.T) {
	e := preparar(t)
	e.cliente(t, "1710034065001", "Juan Pérez", "juan@cliente.test")
	fac := e.facturaAutorizada(t,
		core.ItemInput{Descripcion: "Kallary", PrecioUnitario: f64(90)},
		core.ItemInput{Descripcion: "Ranty", PrecioUnitario: f64(39)},
	) // 129 + 19.35 = 148.35

	// Parcial: devuelve Ranty.
	nc, err := e.App.CrearNotaCredito(e.Ctx, e.Em, core.NotaCreditoInput{Factura: fac.Numero, Motivo: "Devolución de Ranty",
		Items: []core.ItemInput{{Descripcion: "Ranty", PrecioUnitario: f64(39)}}})
	if err != nil {
		t.Fatal(err)
	}
	if !nc.EsNotaCredito() || nc.Estado != core.EstBorrador || nc.DocModificado != fac.Numero || !nc.ImporteTotal.Equal(decimal.RequireFromString("44.85")) {
		t.Fatalf("borrador: %+v", nc)
	}
	nc, err = e.App.EmitirFactura(e.Ctx, e.Em.ID, nc.ID)
	if err != nil {
		t.Fatal(err)
	}
	// La numeración de notas de crédito es independiente de la de facturas.
	if nc.Estado != core.EstAutorizada || nc.Numero != "001-001-000000001" || !strings.HasPrefix((*nc.ClaveAcceso)[8:10], sri.CodDocNotaCredito) {
		t.Fatalf("emitida: estado=%s numero=%s clave=%s mensajes=%v", nc.Estado, nc.Numero, *nc.ClaveAcceso, nc.MensajesSRI)
	}
	x := *nc.XMLFirmado
	for _, s := range []string{"<notaCredito ", "<numDocModificado>" + fac.Numero + "</numDocModificado>", "<motivo>Devolución de Ranty</motivo>",
		"<razonSocialComprador>Juan Pérez</razonSocialComprador>", "<ds:SignatureValue"} {
		if !strings.Contains(x, s) {
			t.Fatalf("al XML le falta %q", s)
		}
	}
	// Correo con nombres de archivo de nota de crédito.
	ms := e.Correo.Para("juan@cliente.test")
	if len(ms) != 2 || !strings.HasPrefix(ms[1].Asunto, "Nota de crédito 001-001-000000001") || ms[1].Adjuntos[0].Nombre != "nota-credito-001-001-000000001.pdf" {
		t.Fatalf("correo: %+v", ms[len(ms)-1].Asunto)
	}
	pdf, _, err := e.App.RIDE(e.Ctx, e.Em.ID, nc.ID)
	if err != nil || !strings.HasPrefix(string(pdf), "%PDF") {
		t.Fatalf("RIDE: %v", err)
	}

	// No se puede acreditar más de lo que queda (148.35 - 44.85 = 103.50).
	if _, err := e.App.CrearNotaCredito(e.Ctx, e.Em, core.NotaCreditoInput{Factura: fac.Numero, Motivo: "Total"}); err == nil ||
		!strings.Contains(err.Error(), "103.50") {
		t.Fatalf("debió rechazar por saldo: %v", err)
	}
	// Por el saldo exacto, sí.
	resto, err := e.App.CrearNotaCredito(e.Ctx, e.Em, core.NotaCreditoInput{Factura: fac.Numero, Motivo: "Anulación del resto",
		Items: []core.ItemInput{{Descripcion: "Kallary", PrecioUnitario: f64(90)}}})
	if err != nil {
		t.Fatal(err)
	}
	if resto, err = e.App.EmitirFactura(e.Ctx, e.Em.ID, resto.ID); err != nil || resto.Numero != "001-001-000000002" {
		t.Fatalf("segunda nota: %v %+v", err, resto)
	}

	// Resumen neto: 148.35 facturado - 148.35 en notas = 0.
	r, err := e.App.Resumen(e.Ctx, e.Em)
	if err != nil {
		t.Fatal(err)
	}
	if !r.FacturadoMes.IsZero() || r.FacturasMes != 1 || r.CantNotasCreditoMes != 2 || !r.NotasCreditoMes.Equal(decimal.RequireFromString("148.35")) {
		t.Fatalf("resumen: facturado=%s facturas=%d notas=%d/%s", r.FacturadoMes, r.FacturasMes, r.CantNotasCreditoMes, r.NotasCreditoMes)
	}
	notas, err := e.App.NotasDeFactura(e.Ctx, e.Em.ID, fac.ID)
	if err != nil || len(notas) != 2 {
		t.Fatalf("notas de la factura: %v %d", err, len(notas))
	}
	lista, _ := e.App.ListarFacturas(e.Ctx, e.Em.ID, core.FiltroFacturas{Tipo: "nota_credito"})
	if len(lista) != 2 || lista[0].Tipo != "nota de crédito" {
		t.Fatalf("filtro por tipo: %+v", lista)
	}

	// Búsqueda por número separada por tipo.
	if f, err := e.App.BuscarFacturaPorNumero(e.Ctx, e.Em.ID, "001-001-000000001"); err != nil || f.ID != fac.ID {
		t.Fatalf("factura por número: %v", err)
	}
	if f, err := e.App.BuscarComprobantePorNumero(e.Ctx, e.Em.ID, sri.CodDocNotaCredito, "001-001-000000001"); err != nil || f.ID != nc.ID {
		t.Fatalf("nota por número: %v", err)
	}

	// Inmutabilidad: la nota autorizada no cambia ni de factura.
	if _, err := e.App.DB.Exec(e.Ctx, `UPDATE facturas SET motivo = 'otro' WHERE id = $1`, nc.ID); err == nil {
		t.Fatal("se pudo cambiar el motivo de una nota autorizada")
	}
	if _, err := e.App.EditarFactura(e.Ctx, e.Em, nc.ID, core.FacturaInput{Cliente: "1710034065001", Items: []core.ItemInput{{Descripcion: "x", PrecioUnitario: f64(1)}}}); err == nil {
		t.Fatal("editar_factura aceptó una nota de crédito")
	}
}

func TestNotaCreditoReglas(t *testing.T) {
	e := preparar(t)
	e.cliente(t, "1710034065001", "Juan Pérez", "")

	// Sobre un borrador, no.
	bor, _ := e.App.CrearFactura(e.Ctx, e.Em, core.FacturaInput{Cliente: "1710034065001", Items: []core.ItemInput{{Descripcion: "x", PrecioUnitario: f64(10)}}})
	if _, err := e.App.CrearNotaCredito(e.Ctx, e.Em, core.NotaCreditoInput{Factura: "1", Motivo: "m"}); err == nil || !strings.Contains(err.Error(), "autorizadas") {
		t.Fatalf("sobre borrador: %v", err)
	}
	_ = bor

	// Sin motivo, no.
	fac := e.facturaAutorizada(t, core.ItemInput{Descripcion: "Contento", PrecioUnitario: f64(12)})
	if _, err := e.App.CrearNotaCredito(e.Ctx, e.Em, core.NotaCreditoInput{Factura: fac.Numero}); err == nil || !strings.Contains(err.Error(), "motivo") {
		t.Fatalf("sin motivo: %v", err)
	}

	// A consumidor final, no.
	cf, _ := e.App.CrearFactura(e.Ctx, e.Em, core.FacturaInput{Cliente: "cf", Items: []core.ItemInput{{Descripcion: "x", PrecioUnitario: f64(10)}}})
	cf, _ = e.App.EmitirFactura(e.Ctx, e.Em.ID, cf.ID)
	if _, err := e.App.CrearNotaCredito(e.Ctx, e.Em, core.NotaCreditoInput{Factura: cf.Numero, Motivo: "m"}); err == nil || !strings.Contains(err.Error(), "consumidor final") {
		t.Fatalf("consumidor final: %v", err)
	}

	// Por el total sin líneas: copia las de la factura. Se corrige tras una devolución.
	nc, err := e.App.CrearNotaCredito(e.Ctx, e.Em, core.NotaCreditoInput{Factura: fac.Numero, Motivo: "Error en el servicio"})
	if err != nil {
		t.Fatal(err)
	}
	if !nc.ImporteTotal.Equal(fac.ImporteTotal) || len(nc.Lineas) != 1 || nc.Lineas[0].Descripcion != "Contento" {
		t.Fatalf("copia de líneas: %+v", nc)
	}
	e.SRI.Modo.Store("devuelta")
	nc, _ = e.App.EmitirFactura(e.Ctx, e.Em.ID, nc.ID)
	if nc.Estado != core.EstDevuelta {
		t.Fatalf("devuelta: %s", nc.Estado)
	}
	avisos, _ := e.App.ListarAvisos(e.Ctx, e.Em.ID, true, 10)
	if len(avisos) == 0 || !strings.Contains(avisos[0].Mensaje, "nota de crédito") {
		t.Fatalf("aviso: %+v", avisos)
	}
	nc, err = e.App.EditarNotaCredito(e.Ctx, e.Em, nc.ID, core.NotaCreditoInput{Factura: fac.Numero, Motivo: "Descuento acordado",
		Items: []core.ItemInput{{Descripcion: "Descuento", PrecioUnitario: f64(5)}}})
	if err != nil {
		t.Fatal(err)
	}
	e.SRI.Modo.Store("ok")
	if nc, err = e.App.EmitirFactura(e.Ctx, e.Em.ID, nc.ID); err != nil || nc.Estado != core.EstAutorizada || nc.Motivo != "Descuento acordado" {
		t.Fatalf("reemisión: %v %+v", err, nc)
	}
	// Editar una nota con editar factura u otra factura: no.
	if _, err := e.App.EditarNotaCredito(e.Ctx, e.Em, fac.ID, core.NotaCreditoInput{Factura: fac.Numero, Motivo: "m"}); err == nil {
		t.Fatal("editar_nota_credito aceptó una factura")
	}
}

func TestClienteConRUCDelSRI(t *testing.T) {
	e := preparar(t)
	// Sin razón social: se toma del SRI, con la dirección de la matriz.
	c, creado, adv, err := e.App.GuardarCliente(e.Ctx, e.Em.ID, core.ClienteInput{Identificacion: "1790890392001"})
	if err != nil || !creado {
		t.Fatal(err)
	}
	if c.RazonSocial != "GRYA CIA. LTDA." || !strings.Contains(c.Direccion, "HERNANDO SARMIENTO") || !strings.Contains(adv, "SRI") {
		t.Fatalf("cliente: %+v adv=%q", c, adv)
	}
	// Cambiar el nombre a uno distinto del SRI: se guarda, con advertencia.
	_, _, adv, err = e.App.GuardarCliente(e.Ctx, e.Em.ID, core.ClienteInput{Identificacion: "1790890392001", RazonSocial: ptr("GRYA")})
	if err != nil || !strings.Contains(adv, "GRYA CIA. LTDA.") {
		t.Fatalf("advertencia por nombre: %v %q", err, adv)
	}
	// RUC suspendido: advertencia.
	_, _, adv, _ = e.App.GuardarCliente(e.Ctx, e.Em.ID, core.ClienteInput{Identificacion: "1710034065001", RazonSocial: ptr("Juan Pérez")})
	if !strings.Contains(adv, "SUSPENDIDO") {
		t.Fatalf("advertencia por estado: %q", adv)
	}
	// RUC que el SRI no tiene y sin nombre: error claro.
	if _, _, _, err := e.App.GuardarCliente(e.Ctx, e.Em.ID, core.ClienteInput{Identificacion: "1790011674001"}); err == nil || !strings.Contains(err.Error(), "no tiene registrado") {
		t.Fatalf("RUC inexistente: %v", err)
	}
	// Con cédula no se consulta y el nombre sigue siendo obligatorio.
	if _, _, _, err := e.App.GuardarCliente(e.Ctx, e.Em.ID, core.ClienteInput{Identificacion: "1710034065"}); err == nil || !strings.Contains(err.Error(), "razon_social") {
		t.Fatalf("cédula sin nombre: %v", err)
	}
}
