package sri

import (
	"context"
	"encoding/base64"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func TestModulo11(t *testing.T) {
	if got := Modulo11("41261533"); got != 6 {
		t.Fatalf("Modulo11 = %d, quiero 6", got)
	}
}

func TestClaveAcceso(t *testing.T) {
	f := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	c, err := ClaveAcceso(f, "01", "1790012345001", 1, "001", "002", 123, "12345678")
	if err != nil {
		t.Fatal(err)
	}
	if len(c) != 49 || !ValidarClaveAcceso(c) {
		t.Fatalf("clave inválida %q", c)
	}
	if !strings.HasPrefix(c, "2311202601179001234500110010020000001231234567") {
		t.Fatalf("estructura inesperada %q", c)
	}
	if ValidarClaveAcceso(c[:48] + string('0'+(c[48]-'0'+1)%10)) {
		t.Fatal("aceptó un dígito verificador alterado")
	}
}

func TestCedulaYRUC(t *testing.T) {
	casos := []struct {
		tipo, id string
		ok       bool
	}{
		{IDCedula, "1710034065", true},
		{IDCedula, "1710034066", false},
		{IDCedula, "9910034065", false},
		{IDRUC, "1710034065001", true},
		{IDRUC, "1710034065000", false},
		{IDRUC, "1790011674001", true},
		{IDConsumidorFinal, ConsumidorFinalID, true},
		{IDConsumidorFinal, "123", false},
		{IDPasaporte, "AB123456", true},
	}
	for _, c := range casos {
		_, err := ValidarIdentificacion(c.tipo, c.id)
		if (err == nil) != c.ok {
			t.Errorf("%s %s: err=%v, quiero ok=%v", c.tipo, c.id, err, c.ok)
		}
	}
	if TipoPorIdentificacion("1710034065") != IDCedula || TipoPorIdentificacion("1710034065001") != IDRUC {
		t.Fatal("TipoPorIdentificacion")
	}
}

func TestCalcular(t *testing.T) {
	tot, err := Calcular([]Detalle{
		{Descripcion: "Desarrollo", Cantidad: d("1"), PrecioUnitario: d("1000"), IVACodigoPorcentaje: "4"},
		{Descripcion: "Hosting", Cantidad: d("3"), PrecioUnitario: d("33.333333"), Descuento: d("0.5"), IVACodigoPorcentaje: "4"},
		{Descripcion: "Curso", Cantidad: d("1"), PrecioUnitario: d("80"), IVACodigoPorcentaje: "0"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 1000 + (100.00 - 0.50) + 80
	if !tot.TotalSinImpuestos.Equal(d("1179.50")) {
		t.Fatalf("subtotal %s", tot.TotalSinImpuestos)
	}
	// IVA 15 % de 1099.50 = 164.925 -> 164.93
	if !tot.TotalIVA.Equal(d("164.93")) || !tot.ImporteTotal.Equal(d("1344.43")) {
		t.Fatalf("iva %s total %s", tot.TotalIVA, tot.ImporteTotal)
	}
	if len(tot.Grupos) != 2 || tot.Grupos[0].CodigoPorcentaje != "0" {
		t.Fatalf("grupos %+v", tot.Grupos)
	}
}

func facturaDePrueba(t *testing.T) *Factura {
	t.Helper()
	fecha := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	clave, err := ClaveAcceso(fecha, CodDocFactura, "1790011674001", 1, "001", "001", 1, "12345678")
	if err != nil {
		t.Fatal(err)
	}
	return &Factura{
		Emisor: Emisor{
			Ambiente: 1, RUC: "1790011674001", RazonSocial: "AI-2U S.A.S.", NombreComercial: "AI-2U",
			DirMatriz: "Av. Amazonas N1-23 & Colón, Quito", DirEstablecimiento: "Av. Amazonas N1-23",
			Estab: "001", PtoEmi: "001", Regimen: RegimenRimpeEmprendedor,
		},
		Comprador:    Comprador{TipoIdentificacion: IDRUC, Identificacion: "1710034065001", RazonSocial: `Pérez & "Hijos" <Cía>`, Direccion: "Quito"},
		FechaEmision: fecha,
		Secuencial:   1,
		ClaveAcceso:  clave,
		FormaPago:    "20",
		PlazoDias:    30,
		Detalles: []Detalle{
			{CodigoPrincipal: "DEV-01", Descripcion: "Desarrollo de software, noviembre", Cantidad: d("1"), PrecioUnitario: d("1000"), IVACodigoPorcentaje: "4"},
			{CodigoPrincipal: "CUR-01", Descripcion: "Curso", Cantidad: d("2"), PrecioUnitario: d("40"), Descuento: d("5"), IVACodigoPorcentaje: "0"},
		},
		InfoAdicional: []CampoAdicional{{"Email", "cliente@example.com"}, {"Teléfono", "0999999999"}},
	}
}

func TestXMLValidaContraXSD(t *testing.T) {
	if _, err := exec.LookPath("xmllint"); err != nil {
		t.Skip("xmllint no está instalado")
	}
	f := facturaDePrueba(t)
	comp, err := f.XML()
	if err != nil {
		t.Fatal(err)
	}
	cert, err := GenerarCertificadoPrueba("REPRESENTANTE DE PRUEBA", 30)
	if err != nil {
		t.Fatal(err)
	}
	firmado, err := cert.Firmar(comp, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for nombre, doc := range map[string]string{"sin-firma.xml": `<?xml version="1.0" encoding="UTF-8"?>` + comp, "firmado.xml": firmado} {
		p := filepath.Join(t.TempDir(), nombre)
		if err := os.WriteFile(p, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("xmllint", "--noout", "--nonet", "--schema", "testdata/xsd/factura_V1.1.0.xsd", p).CombinedOutput()
		if err != nil {
			t.Fatalf("%s no valida contra el XSD:\n%s", nombre, out)
		}
	}
}

func TestFirmaVerificaConXmlsec(t *testing.T) {
	if _, err := exec.LookPath("xmlsec1"); err != nil {
		t.Skip("xmlsec1 no está instalado")
	}
	f := facturaDePrueba(t)
	comp, err := f.XML()
	if err != nil {
		t.Fatal(err)
	}
	cert, err := GenerarCertificadoPrueba("REPRESENTANTE DE PRUEBA", 30)
	if err != nil {
		t.Fatal(err)
	}
	// Ida y vuelta por .p12 para probar también la carga.
	p12, err := cert.P12("clave-prueba")
	if err != nil {
		t.Fatal(err)
	}
	cert, err = CargarP12(p12, "clave-prueba")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CargarP12(p12, "otra"); err == nil {
		t.Fatal("aceptó una contraseña incorrecta")
	}
	firmado, err := cert.Firmar(comp, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	xmlPath := filepath.Join(dir, "firmado.xml")
	pemPath := filepath.Join(dir, "cert.pem")
	os.WriteFile(xmlPath, []byte(firmado), 0o600)
	os.WriteFile(pemPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Cert.Raw}), 0o600)

	verificar := func(path string) ([]byte, error) {
		return exec.Command("xmlsec1", "--verify",
			"--id-attr:id", "factura",
			"--id-attr:Id", "http://uri.etsi.org/01903/v1.3.2#:SignedProperties",
			"--id-attr:Id", "http://www.w3.org/2000/09/xmldsig#:KeyInfo",
			"--lax-key-search", "--pubkey-cert-pem", pemPath,
			"--enabled-reference-uris", "same-doc",
			path).CombinedOutput()
	}
	if out, err := verificar(xmlPath); err != nil {
		t.Fatalf("xmlsec1 rechazó la firma:\n%s", out)
	}

	// Si se altera el comprobante, la firma tiene que fallar.
	alterado := strings.Replace(firmado, "1000.000000", "1.000000", 1)
	altPath := filepath.Join(dir, "alterado.xml")
	os.WriteFile(altPath, []byte(alterado), 0o600)
	if _, err := verificar(altPath); err == nil {
		t.Fatal("xmlsec1 aceptó un comprobante alterado")
	}
}

func TestWebServices(t *testing.T) {
	var recibido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		switch {
		case strings.HasSuffix(r.URL.Path, "RecepcionComprobantesOffline"):
			i := strings.Index(string(b), "<xml>") + 5
			j := strings.Index(string(b), "</xml>")
			raw, _ := base64.StdEncoding.DecodeString(string(b[i:j]))
			recibido = string(raw)
			io.WriteString(w, `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><ns2:validarComprobanteResponse xmlns:ns2="http://ec.gob.sri.ws.recepcion"><RespuestaRecepcionComprobante><estado>DEVUELTA</estado><comprobantes><comprobante><claveAcceso>1</claveAcceso><mensajes><mensaje><identificador>43</identificador><mensaje>CLAVE ACCESO REGISTRADA</mensaje><tipo>ERROR</tipo></mensaje></mensajes></comprobante></comprobantes></RespuestaRecepcionComprobante></ns2:validarComprobanteResponse></soap:Body></soap:Envelope>`)
		case strings.HasSuffix(r.URL.Path, "AutorizacionComprobantesOffline"):
			io.WriteString(w, `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><ns2:autorizacionComprobanteResponse xmlns:ns2="http://ec.gob.sri.ws.autorizacion"><RespuestaAutorizacionComprobante><claveAccesoConsultada>1</claveAccesoConsultada><numeroComprobantes>1</numeroComprobantes><autorizaciones><autorizacion><estado>AUTORIZADO</estado><numeroAutorizacion>2311202601</numeroAutorizacion><fechaAutorizacion>2026-11-23T10:15:00-05:00</fechaAutorizacion><ambiente>PRUEBAS</ambiente><comprobante><![CDATA[<factura/>]]></comprobante><mensajes/></autorizacion></autorizaciones></RespuestaAutorizacionComprobante></ns2:autorizacionComprobanteResponse></soap:Body></soap:Envelope>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Cliente{BaseURL: srv.URL, HTTP: srv.Client()}
	ctx := context.Background()
	rr, err := c.Recepcion(ctx, "<factura>á</factura>")
	if err != nil {
		t.Fatal(err)
	}
	if recibido != "<factura>á</factura>" {
		t.Fatalf("el XML no llegó intacto: %q", recibido)
	}
	if rr.Estado != EstadoDevuelta || !TieneMensaje(rr.Mensajes, MsgClaveRegistrada) {
		t.Fatalf("recepción %+v", rr)
	}
	ra, err := c.Autorizacion(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	if ra.Estado != EstadoAutorizado || ra.NumeroAutorizacion != "2311202601" || ra.FechaAutorizacion.IsZero() || ra.Comprobante != "<factura/>" {
		t.Fatalf("autorización %+v", ra)
	}
}

func notaCreditoDePrueba(t *testing.T) *NotaCredito {
	t.Helper()
	f := facturaDePrueba(t)
	fecha := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	clave, err := ClaveAcceso(fecha, CodDocNotaCredito, "1790011674001", 1, "001", "001", 1, "87654321")
	if err != nil {
		t.Fatal(err)
	}
	return &NotaCredito{
		Emisor: f.Emisor, Comprador: f.Comprador, FechaEmision: fecha, Secuencial: 1, ClaveAcceso: clave,
		NumDocModificado: "001-001-000000001", FechaDocSustento: f.FechaEmision, Motivo: "Devolución parcial del curso",
		Detalles:      []Detalle{{CodigoPrincipal: "CUR-01", Descripcion: "Curso", Cantidad: d("1"), PrecioUnitario: d("40"), IVACodigoPorcentaje: "0"}},
		InfoAdicional: []CampoAdicional{{"Email", "cliente@example.com"}},
	}
}

func TestNotaCreditoXML(t *testing.T) {
	n := notaCreditoDePrueba(t)
	x, err := n.XML()
	if err != nil {
		t.Fatal(err)
	}
	// Orden de infoNotaCredito según el esquema NotaCredito v1.1.0.
	orden := []string{`<notaCredito id="comprobante" version="1.1.0">`, "<codDoc>04</codDoc>", "<infoNotaCredito>", "<fechaEmision>30/11/2026</fechaEmision>",
		"<tipoIdentificacionComprador>04</tipoIdentificacionComprador>", "<razonSocialComprador>", "<identificacionComprador>",
		"<obligadoContabilidad>NO</obligadoContabilidad>", "<codDocModificado>01</codDocModificado>",
		"<numDocModificado>001-001-000000001</numDocModificado>", "<fechaEmisionDocSustento>23/11/2026</fechaEmisionDocSustento>",
		"<totalSinImpuestos>40.00</totalSinImpuestos>", "<valorModificacion>40.00</valorModificacion>", "<moneda>DOLAR</moneda>",
		"<totalConImpuestos><totalImpuesto><codigo>2</codigo><codigoPorcentaje>0</codigoPorcentaje><baseImponible>40.00</baseImponible><valor>0.00</valor></totalImpuesto></totalConImpuestos>",
		"<motivo>Devolución parcial del curso</motivo>", "</infoNotaCredito>", "<detalle><codigoInterno>CUR-01</codigoInterno>",
		`<campoAdicional nombre="Email">cliente@example.com</campoAdicional>`, "</notaCredito>"}
	pos := 0
	for _, o := range orden {
		i := strings.Index(x[pos:], o)
		if i < 0 {
			t.Fatalf("falta o está fuera de orden %q en:\n%s", o, x)
		}
		pos += i + len(o)
	}
	if strings.Contains(x, "<pagos>") || strings.Contains(x, "<propina>") {
		t.Fatal("la nota de crédito no lleva pagos ni propina")
	}

	malos := map[string]func(*NotaCredito){
		"consumidor final": func(n *NotaCredito) { n.Comprador.TipoIdentificacion = IDConsumidorFinal },
		"sin motivo":       func(n *NotaCredito) { n.Motivo = " " },
		"número inválido":  func(n *NotaCredito) { n.NumDocModificado = "1-1-1" },
		"sustento futuro":  func(n *NotaCredito) { n.FechaDocSustento = n.FechaEmision.AddDate(0, 0, 1) },
	}
	for nombre, dañar := range malos {
		m := notaCreditoDePrueba(t)
		dañar(m)
		if _, err := m.XML(); err == nil {
			t.Errorf("%s: debió fallar", nombre)
		}
	}
}

func TestNotaCreditoXSDYFirma(t *testing.T) {
	n := notaCreditoDePrueba(t)
	comp, err := n.XML()
	if err != nil {
		t.Fatal(err)
	}
	cert, err := GenerarCertificadoPrueba("REPRESENTANTE DE PRUEBA", 30)
	if err != nil {
		t.Fatal(err)
	}
	firmado, err := cert.Firmar(comp, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	xmlPath := filepath.Join(dir, "nc.xml")
	os.WriteFile(xmlPath, []byte(firmado), 0o600)

	// El XSD oficial de la nota de crédito no viene en el repo; si lo copias a
	// testdata/xsd/NotaCredito_V1.1.0.xsd (del sitio del SRI), se valida aquí.
	xsd := "testdata/xsd/NotaCredito_V1.1.0.xsd"
	if _, err := os.Stat(xsd); err == nil {
		if _, err := exec.LookPath("xmllint"); err == nil {
			if out, err := exec.Command("xmllint", "--noout", "--nonet", "--schema", xsd, xmlPath).CombinedOutput(); err != nil {
				t.Fatalf("la nota de crédito no valida contra el XSD:\n%s", out)
			}
		}
	}
	if _, err := exec.LookPath("xmlsec1"); err != nil {
		t.Skip("xmlsec1 no está instalado")
	}
	pemPath := filepath.Join(dir, "cert.pem")
	os.WriteFile(pemPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Cert.Raw}), 0o600)
	out, err := exec.Command("xmlsec1", "--verify",
		"--id-attr:id", "notaCredito",
		"--id-attr:Id", "http://uri.etsi.org/01903/v1.3.2#:SignedProperties",
		"--id-attr:Id", "http://www.w3.org/2000/09/xmldsig#:KeyInfo",
		"--lax-key-search", "--pubkey-cert-pem", pemPath,
		"--enabled-reference-uris", "same-doc", xmlPath).CombinedOutput()
	if err != nil {
		t.Fatalf("xmlsec1 rechazó la firma de la nota de crédito:\n%s", out)
	}
}

func TestConsultaRUC(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ruc := r.URL.Query().Get("ruc") + r.URL.Query().Get("numeroRuc")
		switch {
		case ruc != "1790890392001":
			io.WriteString(w, `[]`)
		case strings.HasSuffix(r.URL.Path, "obtenerPorNumerosRuc"):
			io.WriteString(w, `[{"numeroRuc":"1790890392001","razonSocial":"GRYA CIA. LTDA.","estadoContribuyenteRuc":"ACTIVO","actividadEconomicaPrincipal":"VENTA","tipoContribuyente":"SOCIEDAD","regimen":"GENERAL","categoria":null,"obligadoLlevarContabilidad":"SI","agenteRetencion":"SI","contribuyenteEspecial":"NO"}]`)
		case strings.HasSuffix(r.URL.Path, "consultarPorNumeroRuc"):
			io.WriteString(w, `[{"nombreFantasiaComercial":"GRYA","tipoEstablecimiento":"OFI","direccionCompleta":"QUITO / SUCURSAL","estado":"CERRADO","numeroEstablecimiento":"002","matriz":"NO"},{"nombreFantasiaComercial":"GRYA CIA. LTDA.","tipoEstablecimiento":"MAT","direccionCompleta":"PICHINCHA / QUITO / HERNANDO SARMIENTO N39-77","estado":"ABIERTO","numeroEstablecimiento":"001","matriz":"SI"}]`)
		}
	}))
	defer srv.Close()
	c := NuevaConsultaRUC(srv.URL)
	info, err := c.Consultar(context.Background(), "1790890392001")
	if err != nil {
		t.Fatal(err)
	}
	if info.RazonSocial != "GRYA CIA. LTDA." || !info.Activo() || !info.ObligadoContabilidad || !info.AgenteRetencion || info.ContribuyenteEspecial {
		t.Fatalf("datos: %+v", info)
	}
	if m := info.Matriz(); m == nil || m.Numero != "001" || len(info.Establecimientos) != 2 {
		t.Fatalf("matriz: %+v", info.Establecimientos)
	}
	if info.RegimenFacturador() != RegimenGeneral {
		t.Fatalf("régimen %q", info.RegimenFacturador())
	}
	if _, err := c.Consultar(context.Background(), "1790011674001"); err != ErrRUCNoExiste {
		t.Fatalf("RUC inexistente: %v", err)
	}
	if _, err := c.Consultar(context.Background(), "123"); err == nil {
		t.Fatal("aceptó un RUC mal formado")
	}
	caido := NuevaConsultaRUC("http://127.0.0.1:1")
	if _, err := caido.Consultar(context.Background(), "1790890392001"); err == nil || err == ErrRUCNoExiste {
		t.Fatalf("servicio caído: %v", err)
	}
}
