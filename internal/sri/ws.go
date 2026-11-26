package sri

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	URLPruebas    = "https://celcer.sri.gob.ec"
	URLProduccion = "https://cel.sri.gob.ec"

	rutaRecepcion    = "/comprobantes-electronicos-ws/RecepcionComprobantesOffline"
	rutaAutorizacion = "/comprobantes-electronicos-ws/AutorizacionComprobantesOffline"
)

// Estados que devuelve el SRI.
const (
	EstadoRecibida     = "RECIBIDA"
	EstadoDevuelta     = "DEVUELTA"
	EstadoAutorizado   = "AUTORIZADO"
	EstadoNoAutorizado = "NO AUTORIZADO"
	EstadoEnProceso    = "EN PROCESO"
)

type Mensaje struct {
	Identificador        string `xml:"identificador" json:"identificador"`
	Mensaje              string `xml:"mensaje" json:"mensaje"`
	InformacionAdicional string `xml:"informacionAdicional" json:"informacion_adicional,omitempty"`
	Tipo                 string `xml:"tipo" json:"tipo"`
}

func (m Mensaje) String() string {
	s := m.Identificador + " " + m.Mensaje
	if m.InformacionAdicional != "" {
		s += ": " + m.InformacionAdicional
	}
	return strings.TrimSpace(s)
}

// TieneMensaje dice si algún mensaje tiene ese identificador.
func TieneMensaje(ms []Mensaje, id string) bool {
	for _, m := range ms {
		if m.Identificador == id {
			return true
		}
	}
	return false
}

type RespuestaRecepcion struct {
	Estado   string
	Mensajes []Mensaje
}

type RespuestaAutorizacion struct {
	// Estado vacío significa que el SRI todavía no tiene el comprobante.
	Estado             string
	NumeroAutorizacion string
	FechaAutorizacion  time.Time
	Ambiente           string
	Comprobante        string
	Mensajes           []Mensaje
}

// Cliente habla con los web services offline del SRI.
type Cliente struct {
	BaseURL string
	HTTP    *http.Client
}

func NuevoCliente(ambiente int, urlPruebas, urlProduccion string) *Cliente {
	base := URLPruebas
	if urlPruebas != "" {
		base = urlPruebas
	}
	if ambiente == AmbienteProduccion {
		base = URLProduccion
		if urlProduccion != "" {
			base = urlProduccion
		}
	}
	return &Cliente{BaseURL: strings.TrimRight(base, "/"), HTTP: &http.Client{Timeout: 45 * time.Second}}
}

// Recepcion envía el XML firmado. Un error significa que no hubo respuesta
// válida (red, SRI caído): el comprobante debe quedar en cola y reintentarse.
func (c *Cliente) Recepcion(ctx context.Context, xmlFirmado string) (*RespuestaRecepcion, error) {
	body := `<soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/" xmlns:ec="http://ec.gob.sri.ws.recepcion">` +
		`<soapenv:Header/><soapenv:Body><ec:validarComprobante><xml>` +
		base64.StdEncoding.EncodeToString([]byte(xmlFirmado)) +
		`</xml></ec:validarComprobante></soapenv:Body></soapenv:Envelope>`
	raw, err := c.post(ctx, rutaRecepcion, body)
	if err != nil {
		return nil, err
	}
	var env struct {
		Body struct {
			Resp struct {
				R struct {
					Estado       string `xml:"estado"`
					Comprobantes struct {
						Comprobante []struct {
							Mensajes struct {
								Mensaje []Mensaje `xml:"mensaje"`
							} `xml:"mensajes"`
						} `xml:"comprobante"`
					} `xml:"comprobantes"`
				} `xml:"RespuestaRecepcionComprobante"`
			} `xml:"validarComprobanteResponse"`
		} `xml:"Body"`
	}
	if err := xml.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("respuesta de recepción ilegible: %w", err)
	}
	r := env.Body.Resp.R
	if r.Estado == "" {
		return nil, fmt.Errorf("respuesta de recepción sin estado: %s", recortar(raw))
	}
	out := &RespuestaRecepcion{Estado: r.Estado}
	for _, cp := range r.Comprobantes.Comprobante {
		out.Mensajes = append(out.Mensajes, cp.Mensajes.Mensaje...)
	}
	return out, nil
}

// Autorizacion consulta el estado de una clave de acceso.
func (c *Cliente) Autorizacion(ctx context.Context, clave string) (*RespuestaAutorizacion, error) {
	body := `<soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/" xmlns:ec="http://ec.gob.sri.ws.autorizacion">` +
		`<soapenv:Header/><soapenv:Body><ec:autorizacionComprobante><claveAccesoComprobante>` + clave +
		`</claveAccesoComprobante></ec:autorizacionComprobante></soapenv:Body></soapenv:Envelope>`
	raw, err := c.post(ctx, rutaAutorizacion, body)
	if err != nil {
		return nil, err
	}
	var env struct {
		Body struct {
			Resp struct {
				R struct {
					Clave          string `xml:"claveAccesoConsultada"`
					Autorizaciones struct {
						A []struct {
							Estado             string `xml:"estado"`
							NumeroAutorizacion string `xml:"numeroAutorizacion"`
							FechaAutorizacion  string `xml:"fechaAutorizacion"`
							Ambiente           string `xml:"ambiente"`
							Comprobante        string `xml:"comprobante"`
							Mensajes           struct {
								Mensaje []Mensaje `xml:"mensaje"`
							} `xml:"mensajes"`
						} `xml:"autorizacion"`
					} `xml:"autorizaciones"`
				} `xml:"RespuestaAutorizacionComprobante"`
			} `xml:"autorizacionComprobanteResponse"`
		} `xml:"Body"`
	}
	if err := xml.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("respuesta de autorización ilegible: %w", err)
	}
	out := &RespuestaAutorizacion{}
	as := env.Body.Resp.R.Autorizaciones.A
	if len(as) == 0 {
		return out, nil
	}
	// Si hay varias (reintentos), manda la autorizada; si no, la primera.
	a := as[0]
	for _, x := range as {
		if x.Estado == EstadoAutorizado {
			a = x
			break
		}
	}
	out.Estado = strings.TrimSpace(a.Estado)
	out.NumeroAutorizacion = strings.TrimSpace(a.NumeroAutorizacion)
	out.Ambiente = strings.TrimSpace(a.Ambiente)
	out.Comprobante = a.Comprobante
	out.Mensajes = a.Mensajes.Mensaje
	if t, err := time.Parse(time.RFC3339, strings.TrimSpace(a.FechaAutorizacion)); err == nil {
		out.FechaAutorizacion = t
	}
	return out, nil
}

// Disponible comprueba que el servicio de recepción responde pidiendo su WSDL.
// No envía ningún comprobante.
func (c *Cliente) Disponible(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+rutaRecepcion+"?wsdl", nil)
	if err != nil {
		return err
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("sin conexión con el SRI: %w", err)
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20)) //nolint:errcheck
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("el SRI respondió HTTP %d", res.StatusCode)
	}
	return nil
}

func (c *Cliente) post(ctx context.Context, ruta, body string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+ruta, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	req.Header.Set("SOAPAction", `""`)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sin conexión con el SRI: %w", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 20<<20))
	if err != nil {
		return nil, fmt.Errorf("respuesta incompleta del SRI: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("el SRI respondió HTTP %d: %s", res.StatusCode, recortar(raw))
	}
	return raw, nil
}

func recortar(b []byte) string {
	s := string(bytes.TrimSpace(b))
	if len(s) > 400 {
		s = s[:400] + "…"
	}
	return s
}

// XMLAutorizado arma el XML que se entrega al cliente: el comprobante firmado
// dentro del bloque <autorizacion> con número y fecha.
func XMLAutorizado(xmlFirmado, numero string, fecha time.Time, ambiente int) string {
	amb := "PRUEBAS"
	if ambiente == AmbienteProduccion {
		amb = "PRODUCCIÓN"
	}
	comp := strings.ReplaceAll(xmlFirmado, "]]>", "]]]]><![CDATA[>")
	return `<?xml version="1.0" encoding="UTF-8"?>` + "\n" +
		"<autorizacion>" +
		"<estado>AUTORIZADO</estado>" +
		"<numeroAutorizacion>" + escText(numero) + "</numeroAutorizacion>" +
		"<fechaAutorizacion>" + fecha.Format("2006-01-02T15:04:05-07:00") + "</fechaAutorizacion>" +
		"<ambiente>" + amb + "</ambiente>" +
		"<comprobante><![CDATA[" + comp + "]]></comprobante>" +
		"<mensajes/>" +
		"</autorizacion>"
}
