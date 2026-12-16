package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"facturador/internal/core"
	"facturador/internal/pruebas"
)

func TestPaginas(t *testing.T) {
	e := pruebas.Preparar(t)
	nombre, correo := "Juan Pérez", "juan@cliente.test"
	if _, _, _, err := e.App.GuardarCliente(e.Ctx, e.Em.ID, core.ClienteInput{Identificacion: "1710034065001", RazonSocial: &nombre, Email: &correo}); err != nil {
		t.Fatal(err)
	}
	f, err := e.App.CrearFactura(e.Ctx, e.Em, core.FacturaInput{Cliente: "1710034065001", Items: []core.ItemInput{{Descripcion: "Soporte <b>", PrecioUnitario: pruebas.F64(100)}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.App.EmitirFactura(e.Ctx, e.Em.ID, f.ID); err != nil {
		t.Fatal(err)
	}
	e.App.GuardarRecordatorio(e.Ctx, e.Em, core.RecordatorioInput{Cliente: "1710034065001", DiaMes: 5, Accion: core.AccionAvisar}) //nolint:errcheck
	nc, err := e.App.CrearNotaCredito(e.Ctx, e.Em, core.NotaCreditoInput{Factura: "1", Motivo: "Descuento", Items: []core.ItemInput{{Descripcion: "Descuento", PrecioUnitario: pruebas.F64(10)}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.App.EmitirFactura(e.Ctx, e.Em.ID, nc.ID); err != nil {
		t.Fatal(err)
	}

	h, err := Nuevo(e.App)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	for ruta, espera := range map[string]string{
		"/":                           "Facturado este mes",
		"/facturas":                   "001-001-000000001",
		"/facturas?estado=borrador":   "No hay facturas",
		"/facturas/1":                 "Soporte &lt;b&gt;",
		"/clientes":                   "Juan Pérez",
		"/productos":                  "Todavía no hay productos",
		"/recordatorios":              "Solo avisar",
		"/facturas/1/factura.xml":     "<numeroAutorizacion>",
		"/facturas/1/ride.pdf":        "%PDF",
		"/facturas/2":                 "Modifica la factura",
		"/facturas?tipo=nota_credito": "NC",
		"/facturas/2/ride.pdf":        "%PDF",
		"/static/estilo.css":          "--acento",
	} {
		res, err := http.Get(srv.URL + ruta)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 || !strings.Contains(string(b), espera) {
			t.Errorf("%s: HTTP %d, no contiene %q", ruta, res.StatusCode, espera)
		}
	}
	res, _ := http.Get(srv.URL + "/facturas/999")
	if res.StatusCode == 200 {
		t.Error("una factura inexistente devolvió 200")
	}
}

func TestClaveDelDashboard(t *testing.T) {
	e := pruebas.Preparar(t)
	e.App.Cfg.DashboardClave = "secreta"
	e.App.Cfg.DashboardUsuario = "admin"
	h, _ := Nuevo(e.App)
	srv := httptest.NewServer(h)
	defer srv.Close()
	res, _ := http.Get(srv.URL + "/")
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("sin clave: HTTP %d", res.StatusCode)
	}
	req, _ := http.NewRequest("GET", srv.URL+"/", nil)
	req.SetBasicAuth("admin", "secreta")
	res, _ = http.DefaultClient.Do(req)
	if res.StatusCode != 200 {
		t.Fatalf("con clave: HTTP %d", res.StatusCode)
	}
}
