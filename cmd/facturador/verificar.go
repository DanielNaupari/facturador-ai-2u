package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"facturador/internal/config"
	"facturador/internal/core"
	"facturador/internal/db"
	"facturador/internal/secrets"
	"facturador/internal/sri"

	"github.com/jackc/pgx/v5/pgxpool"
)

// errVerificar indica que hay pasos sin resolver; el detalle ya se imprimió.
var errVerificar = fmt.Errorf("hay pasos pendientes")

// reporte imprime cada comprobación con lo que hay que hacer si falla.
type reporte struct {
	w     io.Writer
	fallo bool
}

func (r *reporte) ok(paso, detalle string) { fmt.Fprintf(r.w, "  ✓ %s: %s\n", paso, detalle) }

func (r *reporte) aviso(paso, detalle, hacer string) {
	fmt.Fprintf(r.w, "  ! %s: %s\n", paso, detalle)
	if hacer != "" {
		fmt.Fprintf(r.w, "      → %s\n", hacer)
	}
}

func (r *reporte) mal(paso, detalle, hacer string) {
	r.fallo = true
	fmt.Fprintf(r.w, "  ✗ %s: %s\n", paso, detalle)
	if hacer != "" {
		fmt.Fprintf(r.w, "      → %s\n", hacer)
	}
}

func (r *reporte) seccion(t string) { fmt.Fprintf(r.w, "\n%s\n", t) }

// cmdVerificar revisa, en orden, todo lo necesario para emitir: configuración,
// base de datos, firma, emisor, conexión con el SRI y primera factura. No
// modifica nada salvo aplicar migraciones pendientes, y no envía comprobantes.
func cmdVerificar(ctx context.Context, log *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("verificar", flag.ExitOnError)
	env := fs.String("env", "", "archivo .env")
	fs.Parse(args) //nolint:errcheck
	r := &reporte{w: os.Stdout}
	ahora := time.Now()

	r.seccion("1. Configuración")
	cfg, err := config.Cargar(*env)
	if err != nil {
		r.mal("Archivo .env", err.Error(), "cp .env.example .env y completa los valores")
		return errVerificar
	}
	if _, err := os.Stat(filepath.Join(cfg.BaseDir, ".env")); err != nil && *env == "" && os.Getenv("FACTURADOR_ENV") == "" {
		r.mal("Archivo .env", "no existe en "+cfg.BaseDir, "cp .env.example .env y completa los valores")
	} else {
		r.ok("Archivo .env", "cargado")
	}

	r.seccion("2. Base de datos")
	pool, err := db.Abrir(ctx, cfg.DatabaseURL)
	if err != nil {
		r.mal("Postgres", err.Error(), "levanta la base con: make db")
		return errVerificar
	}
	defer pool.Close()
	if _, err := db.Migrar(ctx, pool); err != nil {
		r.mal("Migraciones", err.Error(), "")
		return errVerificar
	}
	r.ok("Postgres", "conectada y con el esquema al día")
	app := core.Nueva(pool, cfg, log)

	emisores, err := app.ListarEmisores(ctx)
	if err != nil {
		r.mal("Emisores", err.Error(), "")
		return errVerificar
	}

	r.seccion("3. Firma electrónica")
	refs := refsDeFirma(emisores)
	if len(refs) == 0 {
		r.mal("Firma", "no hay ninguna firma en .env",
			"copia tu .p12 a la carpeta secrets/ y escribe su contraseña en .env en FIRMA_AI2U_CLAVE=")
	}
	for _, ref := range refs {
		verificarFirma(r, cfg, ref, ahora)
	}

	r.seccion("4. Empresa emisora")
	if len(emisores) == 0 {
		r.mal("Emisor", "todavía no hay ninguna empresa configurada",
			"en el chat con Claude: «Configura mi empresa: RUC …, razón social …, dirección matriz …, régimen …, obligado a llevar contabilidad sí/no, ambiente de pruebas, firma ai2u»")
	}
	for _, e := range emisores {
		det := fmt.Sprintf("%s %s · ambiente de %s · punto %s-%s", e.RUC, e.RazonSocial, e.NombreAmbiente(),
			e.Punto.Establecimiento, e.Punto.PuntoEmision)
		if e.FirmaRef == "" {
			r.mal("Emisor", det+" · sin firma",
				"en el chat: «Configura la firma del emisor como ai2u» (el nombre de FIRMA_<NOMBRE>_CLAVE en .env)")
			continue
		}
		r.ok("Emisor", det+" · firma "+e.FirmaRef)
	}

	r.seccion("5. Conexión con el SRI")
	ambientes := map[int]bool{}
	for _, e := range emisores {
		ambientes[e.Ambiente] = true
	}
	if len(ambientes) == 0 {
		ambientes[sri.AmbientePruebas] = true
	}
	for _, amb := range []int{sri.AmbientePruebas, sri.AmbienteProduccion} {
		if !ambientes[amb] {
			continue
		}
		c := sri.NuevoCliente(amb, cfg.SRIURLPruebas, cfg.SRIURLProduccion)
		host := c.BaseURL
		if u, err := url.Parse(c.BaseURL); err == nil {
			host = u.Host
		}
		nombre := "Pruebas"
		if amb == sri.AmbienteProduccion {
			nombre = "Producción"
		}
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := c.Disponible(cctx)
		cancel()
		if err != nil {
			r.mal(nombre, host+": "+err.Error(), "revisa tu conexión a internet; si el SRI está caído, el worker reintenta solo")
			continue
		}
		r.ok(nombre, host+" responde")
	}
	if ambientes[sri.AmbientePruebas] {
		r.aviso("Ambiente de pruebas en SRI en línea", "esto no se puede comprobar desde aquí",
			"en srienlinea.sri.gob.ec → Facturación electrónica → Pruebas → Autorización → Solicitud de emisión → Siguiente (si no está habilitado, el SRI rechaza los envíos)")
	}

	r.seccion("6. Facturas")
	for _, e := range emisores {
		verificarFacturas(ctx, r, pool, e)
	}
	if len(emisores) == 0 {
		r.aviso("Primera factura", "pendiente hasta configurar la empresa", "")
	}

	r.seccion("7. Opcional")
	if cfg.CorreoConfigurado() {
		r.ok("Correo", "SMTP configurado ("+cfg.SMTPHost+")")
	} else {
		r.aviso("Correo", "sin SMTP: las facturas autorizadas no se envían solas al cliente",
			"completa SMTP_HOST, SMTP_USUARIO, SMTP_CLAVE y SMTP_REMITENTE en .env")
	}
	if _, err := os.Stat(filepath.Join(cfg.BaseDir, ".mcp.json")); err == nil {
		r.ok("Claude Code", ".mcp.json presente: abre `claude` en esta carpeta y aprueba el servidor facturador")
	}

	fmt.Println()
	if r.fallo {
		fmt.Println("Hay pasos pendientes (✗). Resuélvelos en orden y vuelve a correr: make verificar (en Windows: .\\make verificar)")
		return errVerificar
	}
	fmt.Println("Todo listo.")
	return nil
}

// refsDeFirma junta las firmas de los emisores y, si no hay emisores, las que
// estén definidas en el entorno (FIRMA_<REF>_CLAVE).
func refsDeFirma(emisores []core.Emisor) []string {
	vistos := map[string]bool{}
	var out []string
	for _, e := range emisores {
		if e.FirmaRef != "" && !vistos[secrets.Normalizar(e.FirmaRef)] {
			vistos[secrets.Normalizar(e.FirmaRef)] = true
			out = append(out, e.FirmaRef)
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if ref, ok := strings.CutPrefix(k, "FIRMA_"); ok {
			if ref, ok := strings.CutSuffix(ref, "_CLAVE"); ok && ref != "" {
				out = append(out, strings.ToLower(ref))
			}
		}
	}
	sort.Strings(out)
	return out
}

func verificarFirma(r *reporte, cfg *config.Config, ref string, ahora time.Time) {
	paso := "Firma " + ref
	pref := "FIRMA_" + secrets.Normalizar(ref)
	if v, ok := os.LookupEnv(pref + "_CLAVE"); ok && v == "" {
		r.mal(paso, pref+"_CLAVE está vacía", "escribe la contraseña del .p12 en .env (no la pegues en el chat)")
		return
	}
	origen, p12, clave, err := secrets.Env{BaseDir: cfg.BaseDir}.Cargar(ref)
	if err != nil {
		r.mal(paso, err.Error(), "copia tu .p12 a la carpeta secrets/ y escribe su contraseña en .env en "+pref+"_CLAVE=")
		return
	}
	c, err := sri.CargarP12(p12, clave)
	if err != nil {
		r.mal(paso, err.Error(), "revisa la contraseña en "+pref+"_CLAVE")
		return
	}
	if rel, err := filepath.Rel(cfg.BaseDir, origen); err == nil && !strings.HasPrefix(rel, "..") {
		origen = rel
	}
	i := c.Info(ahora)
	det := fmt.Sprintf("%s · vence %s (%d días) · %s", i.Titular, i.ValidoHasta.Format("2006-01-02"), i.DiasRestantes, origen)
	switch {
	case c.Vigente(ahora) != nil:
		r.mal(paso, det+" · "+c.Vigente(ahora).Error(), "renueva la firma con tu entidad certificadora y copia el nuevo .p12 a secrets/")
	case i.DiasRestantes <= 30:
		r.aviso(paso, det, "la firma vence pronto: renuévala y deja el nuevo .p12 en secrets/")
	default:
		r.ok(paso, det)
	}
}

func verificarFacturas(ctx context.Context, r *reporte, pool *pgxpool.Pool, e core.Emisor) {
	paso := "Facturas " + e.RUC
	rows, err := pool.Query(ctx, `SELECT estado, count(*) FROM facturas
		WHERE emisor_id = $1 AND ambiente = $2 GROUP BY estado`, e.ID, e.Ambiente)
	if err != nil {
		r.mal(paso, err.Error(), "")
		return
	}
	n := map[string]int{}
	for rows.Next() {
		var estado string
		var c int
		if err := rows.Scan(&estado, &c); err != nil {
			rows.Close()
			r.mal(paso, err.Error(), "")
			return
		}
		n[estado] = c
	}
	rows.Close()

	if n["autorizada"] > 0 {
		r.ok(paso, fmt.Sprintf("%d autorizada(s) por el SRI en %s", n["autorizada"], e.NombreAmbiente()))
	} else {
		hacer := "en el chat: «Factúrame a mí (cédula …) 1 servicio de prueba de 1 dólar» y confirma la emisión"
		if e.Ambiente == sri.AmbienteProduccion {
			hacer = "emite una primera factura real de monto pequeño y verifícala en el portal del SRI"
		}
		r.aviso(paso, "todavía no hay facturas autorizadas en "+e.NombreAmbiente(), hacer)
	}
	if c := n["firmada"] + n["enviada"]; c > 0 {
		r.aviso(paso, fmt.Sprintf("%d en proceso con el SRI", c), "el worker las reintenta solo; en el chat: «¿Qué pasó con mis facturas pendientes?»")
	}
	if c := n["devuelta"] + n["no_autorizada"]; c > 0 {
		r.mal(paso, fmt.Sprintf("%d devuelta(s) o no autorizada(s) por el SRI", c),
			"en el chat: «¿Por qué el SRI devolvió la factura?» y corrígela con el agente")
	}
}
