package core_test

import (
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"facturador/internal/core"
	"facturador/internal/pruebas"
	"facturador/internal/sri"

	"github.com/shopspring/decimal"
)

type entorno struct{ *pruebas.Entorno }

func preparar(t *testing.T) entorno { return entorno{pruebas.Preparar(t)} }

var (
	ptr = pruebas.Ptr[string]
	f64 = pruebas.F64
)

func (e *entorno) cliente(t *testing.T, id, nombre, email string) {
	t.Helper()
	if _, _, _, err := e.App.GuardarCliente(e.Ctx, e.Em.ID, core.ClienteInput{Identificacion: id, RazonSocial: &nombre, Email: &email}); err != nil {
		t.Fatal(err)
	}
}

func TestFlujoCompleto(t *testing.T) {
	e := preparar(t)
	e.cliente(t, "1710034065001", "Juan Pérez", "juan@cliente.test")
	if _, _, err := e.App.GuardarProducto(e.Ctx, e.Em.ID, core.ProductoInput{Codigo: "SOP", Descripcion: ptr("Soporte mensual"), PrecioUnitario: f64(250)}); err != nil {
		t.Fatal(err)
	}

	f, err := e.App.CrearFactura(e.Ctx, e.Em, core.FacturaInput{
		Cliente: "juan", // por nombre
		Items: []core.ItemInput{
			{Producto: "SOP"},
			{Descripcion: "Capacitación", Cantidad: 2, PrecioUnitario: f64(40), IVA: "0"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if f.Estado != core.EstBorrador || f.Secuencial != nil {
		t.Fatalf("borrador inesperado: %+v", f)
	}
	// 250 + 80 = 330; IVA 15 % de 250 = 37.50
	if !f.ImporteTotal.Equal(decimal.RequireFromString("367.50")) || !f.TotalIVA.Equal(decimal.RequireFromString("37.50")) {
		t.Fatalf("totales: total=%s iva=%s", f.ImporteTotal, f.TotalIVA)
	}

	f, err = e.App.EmitirFactura(e.Ctx, e.Em.ID, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if f.Estado != core.EstAutorizada || f.Numero != "001-001-000000001" || f.NumeroAutorizacion == nil {
		t.Fatalf("emisión: estado=%s numero=%s mensajes=%v", f.Estado, f.Numero, f.MensajesSRI)
	}
	if !sri.ValidarClaveAcceso(*f.ClaveAcceso) || !strings.HasPrefix(*f.ClaveAcceso, "23112026011790011674001100100100000000") {
		t.Fatalf("clave de acceso %s", *f.ClaveAcceso)
	}
	if !strings.Contains(*f.XMLFirmado, "<contribuyenteRimpe>CONTRIBUYENTE RÉGIMEN RIMPE</contribuyenteRimpe>") ||
		!strings.Contains(*f.XMLFirmado, `<campoAdicional nombre="Email">juan@cliente.test</campoAdicional>`) {
		t.Fatal("al XML le falta la leyenda RIMPE o el correo")
	}

	// Correo al cliente con RIDE y XML autorizado.
	ms := e.Correo.Para("juan@cliente.test")
	if len(ms) != 1 || len(ms[0].Adjuntos) != 2 || !strings.HasPrefix(string(ms[0].Adjuntos[0].Datos), "%PDF") ||
		!strings.Contains(string(ms[0].Adjuntos[1].Datos), "<numeroAutorizacion>") {
		t.Fatalf("correo al cliente: %+v", ms)
	}
	if f2, _ := e.App.ObtenerFactura(e.Ctx, e.Em.ID, f.ID); f2.CorreoEnviadoEn == nil {
		t.Fatal("no se registró el envío del correo")
	}

	// Inmutabilidad en la base.
	if _, err := e.App.DB.Exec(e.Ctx, `UPDATE facturas SET importe_total = 1 WHERE id = $1`, f.ID); err == nil {
		t.Fatal("se pudo modificar una factura autorizada")
	}
	if _, err := e.App.DB.Exec(e.Ctx, `DELETE FROM factura_lineas WHERE factura_id = $1`, f.ID); err == nil {
		t.Fatal("se pudieron borrar líneas de una factura autorizada")
	}
	if _, err := e.App.EditarFactura(e.Ctx, e.Em, f.ID, core.FacturaInput{Cliente: "juan", Items: []core.ItemInput{{Producto: "SOP"}}}); err == nil {
		t.Fatal("se pudo editar una factura autorizada")
	}
	if _, err := e.App.EmitirFactura(e.Ctx, e.Em.ID, f.ID); err == nil {
		t.Fatal("se pudo volver a emitir una factura autorizada")
	}

	// RIDE.
	pdf, _, err := e.App.RIDE(e.Ctx, e.Em.ID, f.ID)
	if err != nil || !strings.HasPrefix(string(pdf), "%PDF") {
		t.Fatalf("RIDE: %v", err)
	}

	// Anulación.
	if f, err = e.App.MarcarAnulada(e.Ctx, e.Em.ID, f.ID, "error en el monto"); err != nil || f.Estado != core.EstAnulada {
		t.Fatalf("anular: %v", err)
	}

	// Auditoría con el serial del certificado.
	var n int
	e.App.DB.QueryRow(e.Ctx, `SELECT count(*) FROM auditoria WHERE entidad = 'factura' AND accion = 'firmar' AND detalle ? 'certificado_serial' AND actor = 'test'`).Scan(&n)
	if n != 1 {
		t.Fatalf("auditoría de firma: %d", n)
	}
}

func TestSecuencialConcurrenteSinHuecos(t *testing.T) {
	e := preparar(t)
	e.cliente(t, "1710034065", "Ana", "")
	const n = 12
	ids := make([]int64, n)
	for i := range ids {
		f, err := e.App.CrearFactura(e.Ctx, e.Em, core.FacturaInput{Cliente: "1710034065", Items: []core.ItemInput{{Descripcion: "x", PrecioUnitario: f64(10)}}})
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = f.ID
	}
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for _, id := range ids {
		wg.Add(1)
		go func(id int64) {
			defer wg.Done()
			if _, err := e.App.EmitirFactura(e.Ctx, e.Em.ID, id); err != nil {
				errs <- err
			}
		}(id)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	rows, _ := e.App.DB.Query(e.Ctx, `SELECT secuencial FROM facturas WHERE estado = 'autorizada' ORDER BY secuencial`)
	var secs []int64
	for rows.Next() {
		var s int64
		rows.Scan(&s)
		secs = append(secs, s)
	}
	rows.Close()
	sort.Slice(secs, func(i, j int) bool { return secs[i] < secs[j] })
	if len(secs) != n {
		t.Fatalf("autorizadas %d de %d", len(secs), n)
	}
	for i, s := range secs {
		if s != int64(i+1) {
			t.Fatalf("secuenciales con huecos o duplicados: %v", secs)
		}
	}
}

func TestDevueltaSeCorrigeYConservaSecuencial(t *testing.T) {
	e := preparar(t)
	e.cliente(t, "1710034065", "Ana", "ana@cliente.test")
	f, _ := e.App.CrearFactura(e.Ctx, e.Em, core.FacturaInput{Cliente: "1710034065", Items: []core.ItemInput{{Descripcion: "Diseño", PrecioUnitario: f64(100)}}})

	e.SRI.Modo.Store("devuelta")
	f, err := e.App.EmitirFactura(e.Ctx, e.Em.ID, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if f.Estado != core.EstDevuelta || len(f.MensajesSRI) == 0 || f.MensajesSRI[0].Identificador != "35" {
		t.Fatalf("devuelta: %+v", f)
	}
	avisos, _ := e.App.ListarAvisos(e.Ctx, e.Em.ID, true, 10)
	if len(avisos) != 1 || avisos[0].Tipo != core.EstDevuelta {
		t.Fatalf("avisos: %+v", avisos)
	}
	if len(e.Correo.Para("yo@ai2u.test")) != 1 {
		t.Fatal("no se avisó al emisor por correo")
	}
	claveAnterior := *f.ClaveAcceso

	f, err = e.App.EditarFactura(e.Ctx, e.Em, f.ID, core.FacturaInput{Cliente: "1710034065", Items: []core.ItemInput{{Descripcion: "Diseño de logo", PrecioUnitario: f64(120)}}})
	if err != nil {
		t.Fatal(err)
	}
	e.SRI.Modo.Store("ok")
	f, err = e.App.EmitirFactura(e.Ctx, e.Em.ID, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if f.Estado != core.EstAutorizada || *f.Secuencial != 1 || *f.ClaveAcceso == claveAnterior {
		t.Fatalf("reemisión: estado=%s sec=%d", f.Estado, *f.Secuencial)
	}
	if n, _ := e.App.MarcarAvisosLeidos(e.Ctx, e.Em.ID, nil); n != 1 {
		t.Fatalf("marcar avisos: %d", n)
	}
}

func TestSRICaidoQuedaEnColaYSeReintenta(t *testing.T) {
	e := preparar(t)
	e.cliente(t, "1710034065", "Ana", "")
	f, _ := e.App.CrearFactura(e.Ctx, e.Em, core.FacturaInput{Cliente: "1710034065", Items: []core.ItemInput{{Descripcion: "Hosting", PrecioUnitario: f64(30)}}})

	e.SRI.Modo.Store("caido")
	f, err := e.App.EmitirFactura(e.Ctx, e.Em.ID, f.ID)
	if err != nil {
		t.Fatalf("con el SRI caído la emisión no debe fallar, debe quedar en cola: %v", err)
	}
	if f.Estado != core.EstFirmada || f.XMLFirmado == nil || f.ProximoIntento == nil {
		t.Fatalf("en cola: %+v", f)
	}

	e.SRI.Modo.Store("ok")
	e.App.DB.Exec(e.Ctx, `UPDATE facturas SET proximo_intento = now() - interval '1 second' WHERE id = $1`, f.ID)
	if n, err := e.App.ProcesarCola(e.Ctx); err != nil || n != 1 {
		t.Fatalf("cola: n=%d err=%v", n, err)
	}
	// Primero queda enviada (sin esperar); la siguiente vuelta la autoriza.
	e.App.DB.Exec(e.Ctx, `UPDATE facturas SET proximo_intento = now() - interval '1 second' WHERE id = $1`, f.ID)
	e.App.ProcesarCola(e.Ctx)
	f, _ = e.App.ObtenerFactura(e.Ctx, e.Em.ID, f.ID)
	if f.Estado != core.EstAutorizada {
		t.Fatalf("tras reintentar: %s %v", f.Estado, f.MensajesSRI)
	}
}

func TestTopeConsumidorFinal(t *testing.T) {
	e := preparar(t)
	_, err := e.App.CrearFactura(e.Ctx, e.Em, core.FacturaInput{Cliente: "consumidor final", Items: []core.ItemInput{{Descripcion: "Venta", PrecioUnitario: f64(60)}}})
	if err == nil || !strings.Contains(err.Error(), "consumidor final") {
		t.Fatalf("debió rechazar el monto: %v", err)
	}
	f, err := e.App.CrearFactura(e.Ctx, e.Em, core.FacturaInput{Cliente: "cf", Items: []core.ItemInput{{Descripcion: "Venta", PrecioUnitario: f64(20)}}})
	if err != nil {
		t.Fatal(err)
	}
	if f.Comprador.Identificacion != sri.ConsumidorFinalID || f.Comprador.TipoIdentificacion != "07" {
		t.Fatalf("comprador %+v", f.Comprador)
	}
}

func TestRecordatorioMensual(t *testing.T) {
	e := preparar(t)
	e.cliente(t, "1710034065001", "Cliente Recurrente", "rec@cliente.test")
	e.App.GuardarProducto(e.Ctx, e.Em.ID, core.ProductoInput{Codigo: "MANT", Descripcion: ptr("Mantenimiento"), PrecioUnitario: f64(500)})

	r, err := e.App.GuardarRecordatorio(e.Ctx, e.Em, core.RecordatorioInput{Cliente: "1710034065001", Nombre: "Mantenimiento mensual", DiaMes: 23, Items: []core.ItemInput{{Producto: "MANT"}}})
	if err != nil {
		t.Fatal(err)
	}
	if r.ProximaFecha.Format("2006-01-02") != "2026-11-23" {
		t.Fatalf("próxima fecha %s", r.ProximaFecha)
	}
	// Día 31 en un mes de 30 días: usa el último día.
	r31, err := e.App.GuardarRecordatorio(e.Ctx, e.Em, core.RecordatorioInput{Cliente: "1710034065001", DiaMes: 31, Accion: core.AccionAvisar})
	if err != nil {
		t.Fatal(err)
	}
	if r31.ProximaFecha.Format("2006-01-02") != "2026-11-30" {
		t.Fatalf("día 31 → %s", r31.ProximaFecha)
	}

	n, err := e.App.ProcesarRecordatorios(e.Ctx)
	if err != nil || n != 1 {
		t.Fatalf("procesar: n=%d err=%v", n, err)
	}
	if n, _ := e.App.ProcesarRecordatorios(e.Ctx); n != 0 {
		t.Fatal("el recordatorio se ejecutó dos veces el mismo día")
	}
	rs, _ := e.App.ListarRecordatorios(e.Ctx, e.Em.ID, true)
	var ejecutado core.Recordatorio
	for _, x := range rs {
		if x.ID == r.ID {
			ejecutado = x
		}
	}
	if ejecutado.ProximaFecha.Format("2006-01-02") != "2026-12-23" || ejecutado.UltimaFacturaID == nil {
		t.Fatalf("tras ejecutar: %+v", ejecutado)
	}
	f, _ := e.App.ObtenerFactura(e.Ctx, e.Em.ID, *ejecutado.UltimaFacturaID)
	if f.Estado != core.EstBorrador || !f.ImporteTotal.Equal(decimal.RequireFromString("575.00")) || f.RecordatorioID == nil {
		t.Fatalf("borrador del recordatorio: %+v", f)
	}
	res, err := e.App.Resumen(e.Ctx, e.Em)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Borradores) != 1 || len(res.Avisos) != 1 || len(res.UltimosMeses) != 6 {
		t.Fatalf("resumen: borradores=%d avisos=%d meses=%d", len(res.Borradores), len(res.Avisos), len(res.UltimosMeses))
	}

	// Un mes después se ejecuta solo el de fin de mes y luego el del 23.
	e.App.Ahora = func() time.Time { return e.Hoy.AddDate(0, 0, 30) } // 23 dic
	if n, _ := e.App.ProcesarRecordatorios(e.Ctx); n != 2 {
		t.Fatalf("en diciembre debían correr 2 (fin de noviembre atrasado y el del 23), corrieron %d", n)
	}
}

func TestSiguienteFecha(t *testing.T) {
	d := func(s string) time.Time { t, _ := time.Parse("2006-01-02", s); return t }
	casos := []struct {
		dia       int
		desde     string
		inclusivo bool
		quiero    string
	}{
		{5, "2026-11-23", true, "2026-12-05"},
		{23, "2026-11-23", true, "2026-11-23"},
		{23, "2026-11-23", false, "2026-12-23"},
		{31, "2027-01-31", false, "2027-02-28"},
		{30, "2027-02-28", false, "2027-03-30"},
		{15, "2026-12-20", true, "2027-01-15"},
	}
	for _, c := range casos {
		if got := core.SiguienteFecha(c.dia, d(c.desde), c.inclusivo).Format("2006-01-02"); got != c.quiero {
			t.Errorf("SiguienteFecha(%d, %s, %v) = %s, quiero %s", c.dia, c.desde, c.inclusivo, got, c.quiero)
		}
	}
}
