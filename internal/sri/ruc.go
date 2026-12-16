package sri

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// URLCatastro es el servicio que usa la página «Consulta de RUC» de SRI en
// línea. No es una API oficial ni documentada: el SRI puede cambiarla o
// bloquearla sin aviso. Úsala como ayuda para autocompletar y deja siempre la
// opción de escribir los datos a mano.
const URLCatastro = "https://srienlinea.sri.gob.ec/sri-catastro-sujeto-servicio-internet/rest"

// ErrRUCNoExiste: el SRI respondió, pero no tiene ese RUC.
var ErrRUCNoExiste = errors.New("el SRI no tiene registrado ese RUC")

type Establecimiento struct {
	Numero          string `json:"numero"`
	NombreComercial string `json:"nombre_comercial,omitempty"`
	Tipo            string `json:"tipo,omitempty"`
	Direccion       string `json:"direccion"`
	Estado          string `json:"estado"`
	Matriz          bool   `json:"matriz"`
}

// InfoRUC son los datos públicos de un contribuyente.
type InfoRUC struct {
	RUC                   string            `json:"ruc"`
	RazonSocial           string            `json:"razon_social"`
	Estado                string            `json:"estado"`
	TipoContribuyente     string            `json:"tipo_contribuyente,omitempty"`
	Regimen               string            `json:"regimen_sri,omitempty"`
	Categoria             string            `json:"categoria,omitempty"`
	ActividadPrincipal    string            `json:"actividad_principal,omitempty"`
	ObligadoContabilidad  bool              `json:"obligado_contabilidad"`
	AgenteRetencion       bool              `json:"agente_retencion"`
	ContribuyenteEspecial bool              `json:"contribuyente_especial"`
	Establecimientos      []Establecimiento `json:"establecimientos,omitempty"`
}

// Activo dice si el RUC está activo.
func (i *InfoRUC) Activo() bool { return strings.EqualFold(i.Estado, "ACTIVO") }

// Matriz devuelve el establecimiento matriz, o el primero abierto.
func (i *InfoRUC) Matriz() *Establecimiento {
	for k := range i.Establecimientos {
		if i.Establecimientos[k].Matriz {
			return &i.Establecimientos[k]
		}
	}
	for k := range i.Establecimientos {
		if strings.EqualFold(i.Establecimientos[k].Estado, "ABIERTO") {
			return &i.Establecimientos[k]
		}
	}
	return nil
}

// RegimenFacturador traduce el régimen del SRI a los valores del facturador
// (general, rimpe_emprendedor, rimpe_negocio_popular). "" si no se reconoce.
func (i *InfoRUC) RegimenFacturador() string {
	r := strings.ToUpper(i.Regimen + " " + i.Categoria)
	switch {
	case strings.Contains(r, "POPULAR"):
		return RegimenRimpeNegocioPopul
	case strings.Contains(r, "RIMPE"), strings.Contains(r, "EMPRENDEDOR"):
		return RegimenRimpeEmprendedor
	case strings.Contains(r, "GENERAL"):
		return RegimenGeneral
	}
	return ""
}

// ConsultaRUC habla con el servicio del catastro del SRI.
type ConsultaRUC struct {
	BaseURL string
	HTTP    *http.Client
}

func NuevaConsultaRUC(base string) *ConsultaRUC {
	if base == "" {
		base = URLCatastro
	}
	return &ConsultaRUC{BaseURL: strings.TrimRight(base, "/"), HTTP: &http.Client{Timeout: 20 * time.Second}}
}

// Consultar devuelve los datos del RUC y sus establecimientos. Un error que no
// sea ErrRUCNoExiste significa que el servicio no respondió bien.
func (c *ConsultaRUC) Consultar(ctx context.Context, ruc string) (*InfoRUC, error) {
	ruc = strings.TrimSpace(ruc)
	if _, err := ValidarIdentificacion(IDRUC, ruc); err != nil {
		return nil, err
	}
	var datos []struct {
		NumeroRuc                   string  `json:"numeroRuc"`
		RazonSocial                 string  `json:"razonSocial"`
		EstadoContribuyenteRuc      string  `json:"estadoContribuyenteRuc"`
		ActividadEconomicaPrincipal string  `json:"actividadEconomicaPrincipal"`
		TipoContribuyente           string  `json:"tipoContribuyente"`
		Regimen                     string  `json:"regimen"`
		Categoria                   *string `json:"categoria"`
		ObligadoLlevarContabilidad  string  `json:"obligadoLlevarContabilidad"`
		AgenteRetencion             string  `json:"agenteRetencion"`
		ContribuyenteEspecial       string  `json:"contribuyenteEspecial"`
	}
	if err := c.get(ctx, "/ConsolidadoContribuyente/obtenerPorNumerosRuc?ruc="+url.QueryEscape(ruc), &datos); err != nil {
		return nil, err
	}
	if len(datos) == 0 || datos[0].NumeroRuc == "" {
		return nil, ErrRUCNoExiste
	}
	d := datos[0]
	si := func(s string) bool { return strings.EqualFold(strings.TrimSpace(s), "SI") }
	info := &InfoRUC{
		RUC:                   d.NumeroRuc,
		RazonSocial:           strings.TrimSpace(d.RazonSocial),
		Estado:                strings.TrimSpace(d.EstadoContribuyenteRuc),
		TipoContribuyente:     d.TipoContribuyente,
		Regimen:               d.Regimen,
		ActividadPrincipal:    d.ActividadEconomicaPrincipal,
		ObligadoContabilidad:  si(d.ObligadoLlevarContabilidad),
		AgenteRetencion:       si(d.AgenteRetencion),
		ContribuyenteEspecial: si(d.ContribuyenteEspecial),
	}
	if d.Categoria != nil {
		info.Categoria = *d.Categoria
	}

	var ests []struct {
		NombreFantasiaComercial string `json:"nombreFantasiaComercial"`
		TipoEstablecimiento     string `json:"tipoEstablecimiento"`
		DireccionCompleta       string `json:"direccionCompleta"`
		Estado                  string `json:"estado"`
		NumeroEstablecimiento   string `json:"numeroEstablecimiento"`
		Matriz                  string `json:"matriz"`
	}
	// Sin establecimientos igual sirve: no es motivo para fallar.
	if err := c.get(ctx, "/Establecimiento/consultarPorNumeroRuc?numeroRuc="+url.QueryEscape(ruc), &ests); err == nil {
		for _, e := range ests {
			info.Establecimientos = append(info.Establecimientos, Establecimiento{
				Numero: e.NumeroEstablecimiento, NombreComercial: strings.TrimSpace(e.NombreFantasiaComercial), Tipo: e.TipoEstablecimiento,
				Direccion: strings.TrimSpace(e.DireccionCompleta), Estado: e.Estado, Matriz: si(e.Matriz),
			})
		}
	}
	return info, nil
}

func (c *ConsultaRUC) get(ctx context.Context, ruta string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+ruta, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "facturador-sri")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("la consulta de RUC del SRI no responde: %w", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil {
		return fmt.Errorf("respuesta incompleta de la consulta de RUC: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("la consulta de RUC del SRI respondió HTTP %d", res.StatusCode)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return ErrRUCNoExiste
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("la consulta de RUC del SRI cambió de formato o no está disponible: %w", err)
	}
	return nil
}
