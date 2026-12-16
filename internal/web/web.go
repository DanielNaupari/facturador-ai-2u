// Package web sirve el dashboard: una vista de solo lectura de lo que se
// maneja desde el chat, más la descarga de RIDE y XML.
package web

import (
	"crypto/subtle"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"facturador/internal/core"
	"facturador/internal/sri"

	"github.com/shopspring/decimal"
)

//go:embed templates/*.html
var plantillas embed.FS

//go:embed static
var estaticos embed.FS

type Web struct {
	app  *core.App
	tpls map[string]*template.Template
}

func Nuevo(app *core.App) (http.Handler, error) {
	w := &Web{app: app, tpls: map[string]*template.Template{}}
	funcs := template.FuncMap{
		"dinero":    dinero,
		"corto":     corto,
		"fecha":     w.fecha,
		"fechaHora": w.fechaHora,
		"estado":    etiquetaEstado,
		"formaPago": func(c string) string { return sri.FormasPago[c] },
		"iva":       func(c string) string { return sri.TarifasIVA[c].Nombre },
		"accion": func(a string) string {
			return map[string]string{"avisar": "Solo avisar", "borrador": "Dejar borrador", "emitir": "Emitir sola"}[a]
		},
		"tipoID": func(t string) string { return sri.TiposIdentificacion[t] },
		"enlace": enlace,
		"dict": func(kv ...any) map[string]any {
			m := map[string]any{}
			for i := 0; i+1 < len(kv); i += 2 {
				m[kv[i].(string)] = kv[i+1]
			}
			return m
		},
	}
	paginas, err := fs.Glob(plantillas, "templates/*.html")
	if err != nil {
		return nil, err
	}
	for _, p := range paginas {
		nombre := strings.TrimSuffix(strings.TrimPrefix(p, "templates/"), ".html")
		if nombre == "base" {
			continue
		}
		t, err := template.New(nombre).Funcs(funcs).ParseFS(plantillas, "templates/base.html", p)
		if err != nil {
			return nil, fmt.Errorf("plantilla %s: %w", nombre, err)
		}
		w.tpls[nombre] = t
	}

	mux := http.NewServeMux()
	st, _ := fs.Sub(estaticos, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(st))))
	mux.HandleFunc("GET /{$}", w.inicio)
	mux.HandleFunc("GET /facturas", w.facturas)
	mux.HandleFunc("GET /facturas/{id}", w.factura)
	mux.HandleFunc("GET /facturas/{id}/ride.pdf", w.ride)
	mux.HandleFunc("GET /facturas/{id}/factura.xml", w.xml)
	mux.HandleFunc("GET /clientes", w.clientes)
	mux.HandleFunc("GET /productos", w.productos)
	mux.HandleFunc("GET /recordatorios", w.recordatorios)
	mux.HandleFunc("GET /salud", func(rw http.ResponseWriter, r *http.Request) { rw.Write([]byte("ok")) }) //nolint:errcheck

	var h http.Handler = mux
	if app.Cfg.DashboardClave != "" {
		h = basicAuth(h, app.Cfg.DashboardUsuario, app.Cfg.DashboardClave)
	}
	return seguridad(h), nil
}

func seguridad(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; img-src 'self' data:; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

func basicAuth(next http.Handler, usuario, clave string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/salud" {
			next.ServeHTTP(w, r)
			return
		}
		u, p, ok := r.BasicAuth()
		if !ok || subtle.ConstantTimeCompare([]byte(u), []byte(usuario)) != 1 || subtle.ConstantTimeCompare([]byte(p), []byte(clave)) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="Facturador", charset="UTF-8"`)
			http.Error(w, "Se necesita usuario y contraseña", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type pagina struct {
	Titulo   string
	Seccion  string
	Emisor   *core.Emisor
	Emisores []core.Emisor
	Datos    any
}

func (w *Web) emisor(r *http.Request) (*core.Emisor, []core.Emisor, error) {
	es, err := w.app.ListarEmisores(r.Context())
	if err != nil {
		return nil, nil, err
	}
	if len(es) == 0 {
		return nil, nil, errSinEmisor
	}
	ruc := r.URL.Query().Get("e")
	if ruc == "" {
		ruc = w.app.Cfg.EmisorPredeterminado
	}
	for i := range es {
		if es[i].RUC == ruc {
			return &es[i], es, nil
		}
	}
	return &es[0], es, nil
}

var errSinEmisor = errors.New("sin emisor")

func (w *Web) render(rw http.ResponseWriter, r *http.Request, nombre, titulo, seccion string, datos func(em *core.Emisor) (any, error)) {
	em, es, err := w.emisor(r)
	if errors.Is(err, errSinEmisor) {
		w.ejecutar(rw, "vacio", pagina{Titulo: "Sin emisor"})
		return
	}
	if err != nil {
		w.error(rw, err)
		return
	}
	d, err := datos(em)
	if err != nil {
		w.error(rw, err)
		return
	}
	w.ejecutar(rw, nombre, pagina{Titulo: titulo, Seccion: seccion, Emisor: em, Emisores: es, Datos: d})
}

func (w *Web) ejecutar(rw http.ResponseWriter, nombre string, p pagina) {
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := w.tpls[nombre].ExecuteTemplate(rw, "base", p); err != nil {
		w.app.Log.Error("plantilla", "nombre", nombre, "error", err)
	}
}

func (w *Web) error(rw http.ResponseWriter, err error) {
	w.app.Log.Error("dashboard", "error", err)
	http.Error(rw, "Algo salió mal: "+err.Error(), http.StatusInternalServerError)
}

// ---- páginas ----

type barra struct {
	Etiqueta string
	Total    decimal.Decimal
	Alto     float64
	Y        float64
	YValor   float64
	X        float64
	Actual   bool
}

func (w *Web) inicio(rw http.ResponseWriter, r *http.Request) {
	w.render(rw, r, "inicio", "Resumen", "inicio", func(em *core.Emisor) (any, error) {
		res, err := w.app.Resumen(r.Context(), em)
		if err != nil {
			return nil, err
		}
		ultimas, err := w.app.ListarFacturas(r.Context(), em.ID, core.FiltroFacturas{Limite: 8})
		if err != nil {
			return nil, err
		}
		maximo := decimal.Zero
		for _, m := range res.UltimosMeses {
			if m.Total.GreaterThan(maximo) {
				maximo = m.Total
			}
		}
		var barras []barra
		const altoMax = 120.0
		for i, m := range res.UltimosMeses {
			h := 0.0
			if maximo.IsPositive() {
				h, _ = m.Total.Div(maximo).Mul(decimal.NewFromFloat(altoMax)).Float64()
			}
			if m.Total.IsPositive() && h < 3 {
				h = 3
			}
			barras = append(barras, barra{Etiqueta: m.Etiqueta, Total: m.Total, Alto: h, Y: 20 + altoMax - h, YValor: 20 + altoMax - h - 5, X: float64(i)*56 + 8,
				Actual: i == len(res.UltimosMeses)-1})
		}
		total6 := decimal.Zero
		for _, m := range res.UltimosMeses {
			total6 = total6.Add(m.Total)
		}
		// Las facturas rechazadas ya salen en su propia línea: no repetir su aviso.
		rechazadas := map[int64]bool{}
		for _, f := range res.ConProblemas {
			rechazadas[f.ID] = true
		}
		var avisos []core.Aviso
		for _, a := range res.Avisos {
			if a.FacturaID == nil || !rechazadas[*a.FacturaID] {
				avisos = append(avisos, a)
			}
		}
		porResolver := len(res.PendientesSRI) + len(res.ConProblemas) + len(res.Borradores)
		return map[string]any{"R": res, "Ultimas": ultimas, "Barras": barras, "PorResolver": porResolver, "Total6": total6, "Avisos": avisos}, nil
	})
}

var filtrosTipo = []struct{ Clave, Nombre string }{
	{"", "Todos los comprobantes"}, {"factura", "Facturas"}, {"nota_credito", "Notas de crédito"},
}

var filtrosEstado = []struct{ Clave, Nombre string }{
	{"", "Todas"}, {"autorizada", "Autorizadas"}, {"borrador", "Borradores"}, {"enviada", "En el SRI"},
	{"devuelta", "Devueltas"}, {"no_autorizada", "No autorizadas"}, {"anulada", "Anuladas"},
}

func (w *Web) facturas(rw http.ResponseWriter, r *http.Request) {
	w.render(rw, r, "facturas", "Facturas", "facturas", func(em *core.Emisor) (any, error) {
		q := r.URL.Query()
		fl := core.FiltroFacturas{Tipo: q.Get("tipo"), Estado: q.Get("estado"), Cliente: q.Get("cliente"), Limite: 200}
		if mes := q.Get("mes"); mes != "" {
			if t, err := time.Parse("2006-01", mes); err == nil {
				fl.Desde = t.Format("2006-01-02")
				fl.Hasta = t.AddDate(0, 1, -1).Format("2006-01-02")
			}
		}
		fs, err := w.app.ListarFacturas(r.Context(), em.ID, fl)
		if err != nil {
			return nil, err
		}
		total := decimal.Zero
		for _, f := range fs {
			if f.Estado != core.EstAutorizada {
				continue
			}
			if f.Tipo == core.NombreDoc(sri.CodDocNotaCredito) {
				total = total.Sub(f.ImporteTotal)
			} else {
				total = total.Add(f.ImporteTotal)
			}
		}
		return map[string]any{"Facturas": fs, "Filtro": fl, "Mes": q.Get("mes"), "Estados": filtrosEstado, "Tipos": filtrosTipo, "Total": total}, nil
	})
}

func (w *Web) idFactura(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("id"), 10, 64)
}

func (w *Web) factura(rw http.ResponseWriter, r *http.Request) {
	id, err := w.idFactura(r)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	w.render(rw, r, "factura", "Factura", "facturas", func(em *core.Emisor) (any, error) {
		f, err := w.app.ObtenerFactura(r.Context(), em.ID, id)
		if err != nil {
			return nil, err
		}
		var grupos []sri.GrupoIVA
		var dets []sri.Detalle
		for _, l := range f.Lineas {
			dets = append(dets, sri.Detalle{Descripcion: l.Descripcion, Cantidad: l.Cantidad, PrecioUnitario: l.PrecioUnitario,
				Descuento: l.Descuento, IVACodigoPorcentaje: l.IVACodigoPorcentaje})
		}
		if t, err := sri.Calcular(dets); err == nil {
			grupos = t.Grupos
		}
		var notas []core.FacturaResumen
		if !f.EsNotaCredito() {
			if notas, err = w.app.NotasDeFactura(r.Context(), em.ID, f.ID); err != nil {
				return nil, err
			}
		}
		return map[string]any{"F": f, "Grupos": grupos, "Notas": notas}, nil
	})
}

func (w *Web) ride(rw http.ResponseWriter, r *http.Request) {
	id, err := w.idFactura(r)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	em, _, err := w.emisor(r)
	if err != nil {
		w.error(rw, err)
		return
	}
	pdf, f, err := w.app.RIDE(r.Context(), em.ID, id)
	if err != nil {
		w.error(rw, err)
		return
	}
	rw.Header().Set("Content-Type", "application/pdf")
	rw.Header().Set("Content-Disposition", `inline; filename="`+core.NombreArchivo(f)+`.pdf"`)
	rw.Write(pdf) //nolint:errcheck
}

func (w *Web) xml(rw http.ResponseWriter, r *http.Request) {
	id, err := w.idFactura(r)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	em, _, err := w.emisor(r)
	if err != nil {
		w.error(rw, err)
		return
	}
	x, f, err := w.app.XMLAutorizado(r.Context(), em.ID, id)
	if err != nil {
		http.Error(rw, err.Error(), http.StatusNotFound)
		return
	}
	rw.Header().Set("Content-Type", "application/xml; charset=utf-8")
	rw.Header().Set("Content-Disposition", `attachment; filename="`+core.NombreArchivo(f)+`.xml"`)
	rw.Write([]byte(x)) //nolint:errcheck
}

func (w *Web) clientes(rw http.ResponseWriter, r *http.Request) {
	w.render(rw, r, "clientes", "Clientes", "clientes", func(em *core.Emisor) (any, error) {
		cs, err := w.app.ClientesConTotales(r.Context(), em.ID, r.URL.Query().Get("q"))
		return map[string]any{"Clientes": cs, "Q": r.URL.Query().Get("q")}, err
	})
}

func (w *Web) productos(rw http.ResponseWriter, r *http.Request) {
	w.render(rw, r, "productos", "Productos", "productos", func(em *core.Emisor) (any, error) {
		ps, err := w.app.BuscarProductos(r.Context(), em.ID, r.URL.Query().Get("q"), true, 200)
		return map[string]any{"Productos": ps, "Q": r.URL.Query().Get("q")}, err
	})
}

func (w *Web) recordatorios(rw http.ResponseWriter, r *http.Request) {
	w.render(rw, r, "recordatorios", "Recordatorios", "recordatorios", func(em *core.Emisor) (any, error) {
		rs, err := w.app.ListarRecordatorios(r.Context(), em.ID, false)
		return map[string]any{"Recordatorios": rs}, err
	})
}

// ---- formato ----

// enlace arma una ruta del dashboard conservando el emisor elegido.
func enlace(em *core.Emisor, ruta string, kv ...string) string {
	v := url.Values{}
	if em != nil {
		v.Set("e", em.RUC)
	}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] != "" {
			v.Set(kv[i], kv[i+1])
		}
	}
	return ruta + "?" + v.Encode()
}

func dinero(d decimal.Decimal) string {
	s := d.StringFixed(2)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	ent, dec, _ := strings.Cut(s, ".")
	var b strings.Builder
	for i, c := range ent {
		if i > 0 && (len(ent)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	out := "$" + b.String() + "." + dec
	if neg {
		out = "-" + out
	}
	return out
}

// corto abrevia montos para el gráfico: 950, 3.7k, 12k.
func corto(d decimal.Decimal) string {
	f, _ := d.Float64()
	switch {
	case f >= 10000:
		return fmt.Sprintf("%.0fk", f/1000)
	case f >= 1000:
		return fmt.Sprintf("%.1fk", f/1000)
	}
	return fmt.Sprintf("%.0f", f)
}

func (w *Web) fecha(v any) string {
	switch t := v.(type) {
	case *time.Time:
		if t == nil {
			return "—"
		}
		return t.Format("02/01/2006")
	case time.Time:
		return t.Format("02/01/2006")
	}
	return ""
}

func (w *Web) fechaHora(v any) string {
	switch t := v.(type) {
	case *time.Time:
		if t == nil {
			return "—"
		}
		return t.In(w.app.Cfg.Zona).Format("02/01/2006 15:04")
	case time.Time:
		return t.In(w.app.Cfg.Zona).Format("02/01/2006 15:04")
	}
	return ""
}

type etiqueta struct{ Texto, Clase string }

func etiquetaEstado(e string) etiqueta {
	switch e {
	case core.EstAutorizada:
		return etiqueta{"Autorizada", "ok"}
	case core.EstBorrador:
		return etiqueta{"Borrador", "neutro"}
	case core.EstFirmada, core.EstEnviada:
		return etiqueta{"En el SRI", "espera"}
	case core.EstDevuelta:
		return etiqueta{"Devuelta", "mal"}
	case core.EstNoAutorizada:
		return etiqueta{"No autorizada", "mal"}
	case core.EstAnulada:
		return etiqueta{"Anulada", "anulada"}
	}
	return etiqueta{e, "neutro"}
}
