// Comando facturador: un solo binario para el servidor MCP (chat), el
// dashboard web y las tareas en segundo plano.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"encoding/json"

	"facturador/internal/config"
	"facturador/internal/core"
	"facturador/internal/db"
	"facturador/internal/mcpserver"
	"facturador/internal/secrets"
	"facturador/internal/sri"
	"facturador/internal/web"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const uso = `Uso: facturador <comando> [opciones]

Comandos:
  mcp            Servidor MCP por stdio, para cualquier agente MCP (Claude, Codex, Gemini CLI, opencode…).
                 También corre el worker (recordatorios, reintentos, correos).
  serve          Dashboard web + worker.
  migrar         Aplica las migraciones de la base de datos.
  firma-prueba   Genera un .p12 autofirmado para probar la firma en local.
  firma-info     Muestra los datos de la firma configurada para un emisor.
  verificar      Revisa paso a paso qué falta para emitir (base, firma, emisor, SRI).
  importar       Guarda facturas hechas con otro sistema: --archivo facturas.json [--emisor RUC].

Opciones comunes:
  --env RUTA     Archivo .env a cargar (por omisión ./.env o $FACTURADOR_ENV).
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, uso)
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Los logs van a stderr: en modo MCP stdout es el canal del protocolo.
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	var err error
	switch cmd {
	case "mcp":
		err = cmdMCP(ctx, log, args)
	case "serve":
		err = cmdServe(ctx, log, args)
	case "migrar":
		err = cmdMigrar(ctx, log, args)
	case "firma-prueba":
		err = cmdFirmaPrueba(args)
	case "firma-info":
		err = cmdFirmaInfo(ctx, log, args)
	case "importar":
		err = cmdImportar(ctx, log, args)
	case "verificar":
		if err = cmdVerificar(ctx, log, args); errors.Is(err, errVerificar) {
			os.Exit(1)
		}
	case "-h", "--help", "help":
		fmt.Print(uso)
		return
	default:
		fmt.Fprintf(os.Stderr, "comando desconocido %q\n\n%s", cmd, uso)
		os.Exit(2)
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Error(cmd, "error", err)
		os.Exit(1)
	}
}

func iniciar(ctx context.Context, log *slog.Logger, envFile string) (*core.App, func(), error) {
	cfg, err := config.Cargar(envFile)
	if err != nil {
		return nil, nil, err
	}
	pool, err := db.Abrir(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, nil, err
	}
	aplicadas, err := db.Migrar(ctx, pool)
	if err != nil {
		pool.Close()
		return nil, nil, err
	}
	for _, m := range aplicadas {
		log.Info("migración aplicada", "version", m)
	}
	return core.Nueva(pool, cfg, log), pool.Close, nil
}

func cmdMCP(ctx context.Context, log *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	env := fs.String("env", "", "archivo .env")
	sinWorker := fs.Bool("sin-worker", false, "no correr recordatorios ni reintentos en este proceso")
	fs.Parse(args) //nolint:errcheck
	app, cerrar, err := iniciar(ctx, log, *env)
	if err != nil {
		return err
	}
	defer cerrar()
	if !*sinWorker {
		go app.Worker(ctx)
	}
	return mcpserver.Nuevo(app).Run(ctx, &mcp.StdioTransport{})
}

func cmdServe(ctx context.Context, log *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	env := fs.String("env", "", "archivo .env")
	sinWorker := fs.Bool("sin-worker", false, "no correr recordatorios ni reintentos en este proceso")
	fs.Parse(args) //nolint:errcheck
	app, cerrar, err := iniciar(ctx, log, *env)
	if err != nil {
		return err
	}
	defer cerrar()
	addr := app.Cfg.HTTPAddr
	if err := revisarExposicion(app.Cfg); err != nil {
		return err
	}
	h, err := web.Nuevo(app)
	if err != nil {
		return err
	}
	if !*sinWorker {
		go app.Worker(ctx)
	}
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(c) //nolint:errcheck
	}()
	log.Info("dashboard listo", "url", app.Cfg.PublicURL)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// revisarExposicion exige clave si el dashboard se ve fuera de esta máquina.
// En Docker escucha en 0.0.0.0 dentro del contenedor, y lo que cuenta es la
// dirección en la que se publica el puerto (HTTP_ADDR_PUBLICADA).
func revisarExposicion(cfg *config.Config) error {
	addr := cfg.HTTPAddr
	if cfg.HTTPAddrPublicada != "" {
		addr = cfg.HTTPAddrPublicada
	}
	if host, _, err := net.SplitHostPort(addr); (err != nil || !esLocal(host)) && cfg.DashboardClave == "" {
		return fmt.Errorf("HTTP_ADDR=%s expone el dashboard fuera de esta máquina: define DASHBOARD_CLAVE", addr)
	}
	return nil
}

func esLocal(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func cmdMigrar(ctx context.Context, log *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("migrar", flag.ExitOnError)
	env := fs.String("env", "", "archivo .env")
	fs.Parse(args) //nolint:errcheck
	_, cerrar, err := iniciar(ctx, log, *env)
	if err != nil {
		return err
	}
	cerrar()
	log.Info("base de datos al día")
	return nil
}

func cmdFirmaPrueba(args []string) error {
	fs := flag.NewFlagSet("firma-prueba", flag.ExitOnError)
	salida := fs.String("salida", "secrets/firma-prueba.p12", "ruta del .p12 a crear")
	clave := fs.String("clave", "", "contraseña del .p12 (obligatoria)")
	titular := fs.String("titular", "REPRESENTANTE DE PRUEBA", "nombre del titular")
	dias := fs.Int("dias", 365, "días de vigencia")
	fs.Parse(args) //nolint:errcheck
	if *clave == "" {
		return errors.New("indica --clave")
	}
	c, err := sri.GenerarCertificadoPrueba(*titular, *dias)
	if err != nil {
		return err
	}
	p12, err := c.P12(*clave)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(*salida), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(*salida, p12, 0o600); err != nil {
		return err
	}
	fmt.Printf("Firma de prueba creada en %s (vence el %s).\nEl SRI la rechaza: sirve solo para probar en local.\n",
		*salida, c.Cert.NotAfter.Format("2006-01-02"))
	return nil
}

func cmdFirmaInfo(ctx context.Context, log *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("firma-info", flag.ExitOnError)
	env := fs.String("env", "", "archivo .env")
	ref := fs.String("ref", "", "nombre de la firma (firma_ref del emisor)")
	fs.Parse(args) //nolint:errcheck
	cfg, err := config.Cargar(*env)
	if err != nil {
		return err
	}
	origen, p12, clave, err := secrets.Env{BaseDir: cfg.BaseDir}.Cargar(*ref)
	if err != nil {
		return err
	}
	c, err := sri.CargarP12(p12, clave)
	if err != nil {
		return err
	}
	if rel, err := filepath.Rel(cfg.BaseDir, origen); err == nil && !strings.HasPrefix(rel, "..") {
		origen = rel
	}
	i := c.Info(time.Now())
	fmt.Printf("Archivo:  %s\nTitular:  %s\nEmisor:   %s\nSerial:   %s\nVigencia: %s a %s (%d días restantes)\n",
		origen, i.Titular, i.Emisor, i.Serial, i.ValidoDesde.Format("2006-01-02"), i.ValidoHasta.Format("2006-01-02"), i.DiasRestantes)
	if err := c.Vigente(time.Now()); err != nil {
		fmt.Println("ATENCIÓN:", err)
	}
	return nil
}

func cmdImportar(ctx context.Context, log *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("importar", flag.ExitOnError)
	env := fs.String("env", "", "archivo .env")
	archivo := fs.String("archivo", "", "JSON con la lista de facturas a importar (ver docs/importar-facturas.md)")
	ruc := fs.String("emisor", "", "RUC del emisor; solo si hay más de uno")
	fs.Parse(args) //nolint:errcheck
	if *archivo == "" {
		return errors.New("indica --archivo")
	}
	raw, err := os.ReadFile(*archivo)
	if err != nil {
		return err
	}
	var lista []core.ImportarInput
	if err := json.Unmarshal(raw, &lista); err != nil {
		return fmt.Errorf("%s no es una lista JSON de facturas: %w", *archivo, err)
	}
	app, cerrar, err := iniciar(ctx, log, *env)
	if err != nil {
		return err
	}
	defer cerrar()
	ctx = core.ConActor(ctx, "importacion")
	em, err := app.ResolverEmisor(ctx, *ruc)
	if err != nil {
		return err
	}
	var fallas int
	for _, in := range lista {
		f, creada, err := app.ImportarFactura(ctx, em, in)
		switch {
		case err != nil:
			fallas++
			fmt.Printf("✗ %s: %v\n", in.Numero, err)
		case !creada:
			fmt.Printf("= %s ya estaba (id %d)\n", f.Numero, f.ID)
		default:
			xml := "sin XML"
			if f.XMLFirmado != nil {
				xml = "con XML"
			}
			fmt.Printf("✓ %s %s · %s · total %s · %s\n", f.Numero, f.Estado, f.Comprador.RazonSocial, f.ImporteTotal.StringFixed(2), xml)
		}
	}
	if fallas > 0 {
		return fmt.Errorf("%d de %d facturas no se importaron", fallas, len(lista))
	}
	return nil
}
