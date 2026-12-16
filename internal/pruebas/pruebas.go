// Package pruebas tiene ayudantes para las pruebas de integración: base de
// datos limpia, SRI falso, correo falso y firma de prueba.
package pruebas

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"facturador/internal/config"
	"facturador/internal/core"
	"facturador/internal/db"
	"facturador/internal/mail"
	"facturador/internal/sri"

	"github.com/shopspring/decimal"
)

// Las pruebas de integración usan una base Postgres real:
//
//	FACTURADOR_TEST_DATABASE_URL=postgres://facturador:facturador@localhost:5434/facturador_test?sslmode=disable
func BaseDePrueba(t testing.TB) string {
	url := os.Getenv("FACTURADOR_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("define FACTURADOR_TEST_DATABASE_URL para las pruebas de integración")
	}
	return url
}

// SRIFalso imita los web services. Modo decide la respuesta de recepción.
type SRIFalso struct {
	srv       *httptest.Server
	Modo      atomic.Value // "ok", "devuelta", "caido"
	recibidos sync.Map     // clave -> xml
	recepcion atomic.Int64
	autorizar atomic.Int64
}

var reClave = regexp.MustCompile(`<claveAcceso>([0-9]{49})</claveAcceso>`)

func NuevoSRI(t testing.TB) *SRIFalso {
	s := &SRIFalso{}
	s.Modo.Store("ok")
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Modo.Load() == "caido" {
			http.Error(w, "mantenimiento", http.StatusServiceUnavailable)
			return
		}
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		switch {
		case strings.HasSuffix(r.URL.Path, "RecepcionComprobantesOffline"):
			s.recepcion.Add(1)
			i, j := strings.Index(body, "<xml>")+5, strings.Index(body, "</xml>")
			raw, _ := base64.StdEncoding.DecodeString(body[i:j])
			m := reClave.FindStringSubmatch(string(raw))
			if m == nil || !strings.Contains(string(raw), "<ds:SignatureValue") {
				t.Errorf("el SRI falso recibió un XML sin clave o sin firma")
			}
			if s.Modo.Load() == "devuelta" {
				fmt.Fprint(w, `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><ns2:validarComprobanteResponse xmlns:ns2="http://ec.gob.sri.ws.recepcion"><RespuestaRecepcionComprobante><estado>DEVUELTA</estado><comprobantes><comprobante><claveAcceso>`+m[1]+`</claveAcceso><mensajes><mensaje><identificador>35</identificador><mensaje>ARCHIVO NO CUMPLE ESTRUCTURA XML</mensaje><informacionAdicional>prueba</informacionAdicional><tipo>ERROR</tipo></mensaje></mensajes></comprobante></comprobantes></RespuestaRecepcionComprobante></ns2:validarComprobanteResponse></soap:Body></soap:Envelope>`)
				return
			}
			s.recibidos.Store(m[1], string(raw))
			fmt.Fprint(w, `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><ns2:validarComprobanteResponse xmlns:ns2="http://ec.gob.sri.ws.recepcion"><RespuestaRecepcionComprobante><estado>RECIBIDA</estado><comprobantes/></RespuestaRecepcionComprobante></ns2:validarComprobanteResponse></soap:Body></soap:Envelope>`)
		case strings.HasSuffix(r.URL.Path, "AutorizacionComprobantesOffline"):
			s.autorizar.Add(1)
			m := regexp.MustCompile(`<claveAccesoComprobante>([0-9]+)</claveAccesoComprobante>`).FindStringSubmatch(body)
			if _, ok := s.recibidos.Load(m[1]); !ok {
				fmt.Fprint(w, `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><ns2:autorizacionComprobanteResponse xmlns:ns2="http://ec.gob.sri.ws.autorizacion"><RespuestaAutorizacionComprobante><claveAccesoConsultada>`+m[1]+`</claveAccesoConsultada><numeroComprobantes>0</numeroComprobantes><autorizaciones/></RespuestaAutorizacionComprobante></ns2:autorizacionComprobanteResponse></soap:Body></soap:Envelope>`)
				return
			}
			fmt.Fprint(w, `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><ns2:autorizacionComprobanteResponse xmlns:ns2="http://ec.gob.sri.ws.autorizacion"><RespuestaAutorizacionComprobante><claveAccesoConsultada>`+m[1]+`</claveAccesoConsultada><numeroComprobantes>1</numeroComprobantes><autorizaciones><autorizacion><estado>AUTORIZADO</estado><numeroAutorizacion>`+m[1]+`</numeroAutorizacion><fechaAutorizacion>2026-11-23T10:15:00-05:00</fechaAutorizacion><ambiente>PRUEBAS</ambiente><comprobante><![CDATA[x]]></comprobante><mensajes/></autorizacion></autorizaciones></RespuestaAutorizacionComprobante></ns2:autorizacionComprobanteResponse></soap:Body></soap:Envelope>`)
		}
	}))
	t.Cleanup(s.srv.Close)
	return s
}

type secretosFalsos struct{ p12 []byte }

func (s secretosFalsos) Firma(_ context.Context, ref string) ([]byte, string, error) {
	if ref != "prueba" {
		return nil, "", fmt.Errorf("firma %q no existe", ref)
	}
	return s.p12, "clave", nil
}

type CorreoFalso struct {
	mu   sync.Mutex
	msgs []mail.Mensaje
}

func (c *CorreoFalso) Enviar(_ context.Context, m mail.Mensaje) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.msgs = append(c.msgs, m)
	return nil
}

func (c *CorreoFalso) Para(dest string) []mail.Mensaje {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []mail.Mensaje
	for _, m := range c.msgs {
		if strings.Join(m.Para, ",") == dest {
			out = append(out, m)
		}
	}
	return out
}

type Entorno struct {
	App    *core.App
	SRI    *SRIFalso
	Correo *CorreoFalso
	Em     *core.Emisor
	Ctx    context.Context
	Hoy    time.Time
}

// Preparar deja una base limpia, un emisor con firma de prueba, un SRI falso y
// un correo falso. La fecha queda fija en el 23 de noviembre de 2026.
func Preparar(t testing.TB) *Entorno {
	url := BaseDePrueba(t)
	ctx := core.ConActor(context.Background(), "test")
	pool, err := db.Abrir(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrar(ctx, pool); err != nil {
		t.Fatal(err)
	}
	zona, _ := time.LoadLocation("America/Guayaquil")
	cfg := &config.Config{ConsumidorFinalTope: decimal.NewFromInt(50), Zona: zona, IntervaloWorker: time.Second, PublicURL: "http://localhost:8080"}
	app := core.Nueva(pool, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	hoy := time.Date(2026, 11, 23, 10, 0, 0, 0, zona)
	// El reloj de las pruebas está fijo: la firma tiene que ser vigente en esa fecha.
	cert, err := sri.CertificadoPruebaEntre("REPRESENTANTE PRUEBA", hoy.AddDate(-1, 0, 0), hoy.AddDate(1, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	p12, _ := cert.P12("clave")
	app.Secrets = secretosFalsos{p12}
	s := NuevoSRI(t)
	app.SRI = func(int) *sri.Cliente { return &sri.Cliente{BaseURL: s.srv.URL, HTTP: s.srv.Client()} }
	correo := &CorreoFalso{}
	app.Correo = correo
	app.PausaAutorizacion = 10 * time.Millisecond
	app.Ahora = func() time.Time { return hoy }
	// Catastro falso: nada sale a internet en las pruebas.
	app.ConsultaRUC = func(_ context.Context, ruc string) (*sri.InfoRUC, error) {
		if info, ok := CatastroFalso[ruc]; ok {
			c := info
			return &c, nil
		}
		return nil, sri.ErrRUCNoExiste
	}

	em, err := app.ConfigurarEmisor(ctx, core.EmisorInput{
		RUC: "1790011674001", RazonSocial: Ptr("AI-2U S.A.S."), NombreComercial: Ptr("AI-2U"),
		DirMatriz: Ptr("Av. Amazonas y Colón, Quito"), Regimen: Ptr(sri.RegimenRimpeEmprendedor),
		FirmaRef: Ptr("prueba"), EmailNotificaciones: Ptr("yo@ai2u.test"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return &Entorno{App: app, SRI: s, Correo: correo, Em: em, Ctx: ctx, Hoy: hoy}
}

func Ptr[T any](v T) *T      { return &v }
func F64(v float64) *float64 { return &v }

// CatastroFalso son los RUC que conoce la consulta de RUC en las pruebas.
var CatastroFalso = map[string]sri.InfoRUC{
	"1790890392001": {
		RUC: "1790890392001", RazonSocial: "GRYA CIA. LTDA.", Estado: "ACTIVO", TipoContribuyente: "SOCIEDAD", Regimen: "GENERAL",
		ObligadoContabilidad: true, AgenteRetencion: true,
		Establecimientos: []sri.Establecimiento{
			{Numero: "001", Direccion: "PICHINCHA / QUITO / IÑAQUITO / HERNANDO SARMIENTO N39-77 Y HUGO MONCAYO", Estado: "ABIERTO", Matriz: true},
		},
	},
	"1710034065001": {RUC: "1710034065001", RazonSocial: "JUAN PEREZ", Estado: "SUSPENDIDO", Regimen: "RIMPE", Categoria: "EMPRENDEDOR"},
}
