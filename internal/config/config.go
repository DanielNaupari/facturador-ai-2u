// Package config lee la configuración del entorno (y de un archivo .env).
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"github.com/shopspring/decimal"
)

type Config struct {
	// Directorio base para resolver rutas relativas (el del .env).
	BaseDir string

	DatabaseURL string

	// RUC del emisor por omisión cuando hay varios.
	EmisorPredeterminado string
	// Nombre con el que queda registrado en la auditoría quien usa el MCP.
	Usuario string

	HTTPAddr string
	// Dirección en la que Docker publica el dashboard; vacía fuera de Docker.
	HTTPAddrPublicada string
	PublicURL         string
	DashboardUsuario  string
	DashboardClave    string

	SMTPHost      string
	SMTPPort      int
	SMTPUsuario   string
	SMTPClave     string
	SMTPRemitente string

	SRIURLPruebas    string
	SRIURLProduccion string

	ConsumidorFinalTope decimal.Decimal
	Zona                *time.Location
	IntervaloWorker     time.Duration
	DirSalida           string
	// La misma carpeta vista desde la computadora de la persona; vacía fuera de Docker.
	DirSalidaAnfitrion string
}

// Cargar lee el .env indicado (o FACTURADOR_ENV, o ./.env si existe) y luego
// las variables de entorno, que tienen prioridad.
func Cargar(envFile string) (*Config, error) {
	if envFile == "" {
		envFile = os.Getenv("FACTURADOR_ENV")
	}
	base, _ := os.Getwd()
	if envFile == "" {
		if _, err := os.Stat(".env"); err == nil {
			envFile = ".env"
		}
	}
	if envFile != "" {
		abs, err := filepath.Abs(envFile)
		if err != nil {
			return nil, err
		}
		if err := godotenv.Load(abs); err != nil {
			return nil, fmt.Errorf("no se pudo leer %s: %w", abs, err)
		}
		base = filepath.Dir(abs)
	}

	zona, err := time.LoadLocation(get("ZONA_HORARIA", "America/Guayaquil"))
	if err != nil {
		return nil, fmt.Errorf("ZONA_HORARIA: %w", err)
	}
	tope, err := decimal.NewFromString(get("CONSUMIDOR_FINAL_TOPE", "50"))
	if err != nil {
		return nil, fmt.Errorf("CONSUMIDOR_FINAL_TOPE: %w", err)
	}
	intervalo, err := time.ParseDuration(get("WORKER_INTERVALO", "30s"))
	if err != nil {
		return nil, fmt.Errorf("WORKER_INTERVALO: %w", err)
	}
	port, err := strconv.Atoi(get("SMTP_PORT", "587"))
	if err != nil {
		return nil, fmt.Errorf("SMTP_PORT: %w", err)
	}
	addr := get("HTTP_ADDR", "127.0.0.1:8080")
	c := &Config{
		BaseDir:              base,
		DatabaseURL:          os.Getenv("DATABASE_URL"),
		EmisorPredeterminado: os.Getenv("FACTURADOR_EMISOR"),
		Usuario:              get("FACTURADOR_USUARIO", "agente"),
		HTTPAddr:             addr,
		HTTPAddrPublicada:    os.Getenv("HTTP_ADDR_PUBLICADA"),
		PublicURL:            get("PUBLIC_URL", "http://"+addr),
		DashboardUsuario:     get("DASHBOARD_USUARIO", "admin"),
		DashboardClave:       os.Getenv("DASHBOARD_CLAVE"),
		SMTPHost:             os.Getenv("SMTP_HOST"),
		SMTPPort:             port,
		SMTPUsuario:          os.Getenv("SMTP_USUARIO"),
		SMTPClave:            os.Getenv("SMTP_CLAVE"),
		SMTPRemitente:        os.Getenv("SMTP_REMITENTE"),
		SRIURLPruebas:        os.Getenv("SRI_URL_PRUEBAS"),
		SRIURLProduccion:     os.Getenv("SRI_URL_PRODUCCION"),
		ConsumidorFinalTope:  tope,
		Zona:                 zona,
		IntervaloWorker:      intervalo,
		DirSalida:            get("DIR_SALIDA", "out"),
	}
	if c.DatabaseURL == "" {
		return nil, fmt.Errorf("falta DATABASE_URL (copia .env.example a .env)")
	}
	c.DirSalida = c.Ruta(c.DirSalida)
	c.DirSalidaAnfitrion = os.Getenv("DIR_SALIDA_ANFITRION")
	return c, nil
}

// RutaVisible traduce un archivo de DirSalida a la ruta con la que la persona
// lo encuentra en su computadora. Dentro de Docker las dos no coinciden.
func (c *Config) RutaVisible(p string) string {
	if c.DirSalidaAnfitrion == "" {
		return p
	}
	rel, err := filepath.Rel(c.DirSalida, p)
	if err != nil {
		return p
	}
	return strings.TrimRight(c.DirSalidaAnfitrion, `/\`) + "/" + filepath.ToSlash(rel)
}

// Ruta resuelve una ruta relativa respecto al directorio del .env.
func (c *Config) Ruta(p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(c.BaseDir, p)
}

func (c *Config) CorreoConfigurado() bool { return c.SMTPHost != "" && c.SMTPRemitente != "" }

func get(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
