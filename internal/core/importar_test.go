package core_test

import (
	"strings"
	"testing"
	"time"

	"facturador/internal/core"
	"facturador/internal/sri"
)

func TestImportarFacturas(t *testing.T) {
	e := preparar(t)
	if _, _, _, err := e.App.GuardarCliente(e.Ctx, e.Em.ID, core.ClienteInput{Identificacion: "1790890392001", Email: ptr("pagos@grya.test")}); err != nil {
		t.Fatal(err)
	}
	// El emisor de pruebas emite por 001-001; lo importado viene de 001-005.
	clave := func(fecha string, sec int64) string {
		f, _ := timeParse(fecha)
		c, err := sri.ClaveAcceso(f, "01", "1790011674001", 2, "001", "005", sec, "12345678")
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	in := core.ImportarInput{
		Numero: "001-005-000000003", FechaEmision: "2026-08-26", ClaveAcceso: clave("2026-08-26", 3),
		FechaAutorizacion: "2026-08-26T12:44:00-05:00", Estado: "autorizada", Cliente: "1790890392001",
		Items:         []core.ItemInput{{Descripcion: "DESARROLLO DE SOFTWARE", PrecioUnitario: f64(850)}},
		TotalEsperado: "977.50",
	}
	f, creada, err := e.App.ImportarFactura(e.Ctx, e.Em, in)
	if err != nil || !creada {
		t.Fatal(err)
	}
	if f.Origen != core.OrigenImportada || f.Estado != core.EstAutorizada || f.Numero != "001-005-000000003" || f.Ambiente != 2 ||
		f.XMLFirmado != nil || f.FechaAutorizacion == nil {
		t.Fatalf("importada: %+v", f)
	}
	// Dos veces no la duplica.
	if _, creada, err := e.App.ImportarFactura(e.Ctx, e.Em, in); err != nil || creada {
		t.Fatalf("reimportar: creada=%v err=%v", creada, err)
	}
	// Anulada.
	an := in
	an.Numero, an.FechaEmision, an.ClaveAcceso, an.Estado, an.TotalEsperado = "001-005-000000006", "2026-10-12", clave("2026-10-12", 6), "anulada", "977.50"
	if f, _, err := e.App.ImportarFactura(e.Ctx, e.Em, an); err != nil || f.Estado != core.EstAnulada || f.AnuladaMotivo == "" {
		t.Fatalf("anulada: %v %+v", err, f)
	}

	// Verificaciones: total distinto, clave de otro número, clave alterada.
	malo := in
	malo.Numero, malo.ClaveAcceso, malo.TotalEsperado = "001-005-000000004", clave("2026-08-26", 4), "900.00"
	if _, _, err := e.App.ImportarFactura(e.Ctx, e.Em, malo); err == nil || !strings.Contains(err.Error(), "no coincide") {
		t.Fatalf("total distinto: %v", err)
	}
	malo = in
	malo.Numero = "001-005-000000099"
	if _, _, err := e.App.ImportarFactura(e.Ctx, e.Em, malo); err == nil || !strings.Contains(err.Error(), "no corresponde") {
		t.Fatalf("clave de otro número: %v", err)
	}

	// No entra a la cola de correos, y la numeración del punto importado sigue después.
	if err := e.App.ProcesarCorreos(e.Ctx); err != nil {
		t.Fatal(err)
	}
	if len(e.Correo.Para("pagos@grya.test")) != 0 {
		t.Fatal("se envió por correo una factura importada")
	}
	var ultimo int64
	e.App.DB.QueryRow(e.Ctx, `SELECT s.ultimo FROM secuenciales s JOIN puntos_emision p ON p.id = s.punto_emision_id
		WHERE p.punto_emision = '005' AND s.ambiente = 2`).Scan(&ultimo)
	if ultimo != 6 {
		t.Fatalf("secuencial del punto importado: %d", ultimo)
	}
	// El punto predeterminado no cambia.
	em, _ := e.App.ResolverEmisor(e.Ctx, "")
	if em.Punto.PuntoEmision != "001" {
		t.Fatalf("cambió el punto predeterminado a %s", em.Punto.PuntoEmision)
	}
	// Sin XML: el XML autorizado da un error claro; el RIDE sí se genera.
	if _, _, err := e.App.XMLAutorizado(e.Ctx, e.Em.ID, f.ID); err == nil || !strings.Contains(err.Error(), "sin su XML") {
		t.Fatalf("xml: %v", err)
	}
	if pdf, _, err := e.App.RIDE(e.Ctx, e.Em.ID, f.ID); err != nil || !strings.HasPrefix(string(pdf), "%PDF") {
		t.Fatalf("ride: %v", err)
	}
}

func timeParse(s string) (t time.Time, err error) { return time.Parse("2006-01-02", s) }
