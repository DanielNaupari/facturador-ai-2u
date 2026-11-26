package secrets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"facturador/internal/sri"
)

var ahora = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

func escribirP12(t *testing.T, ruta, clave string, desde, hasta time.Time) {
	t.Helper()
	c, err := sri.CertificadoPruebaEntre("PRUEBA", desde, hasta)
	if err != nil {
		t.Fatal(err)
	}
	data, err := c.P12(clave)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ruta, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func preparar(t *testing.T, p12 string) (Env, string) {
	t.Helper()
	base := t.TempDir()
	dir := filepath.Join(base, CarpetaPorDefecto)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FIRMA_DEMO_CLAVE", "clave")
	t.Setenv("FIRMA_DEMO_P12", p12)
	return Env{BaseDir: base, Ahora: func() time.Time { return ahora }}, dir
}

func TestUnSoloArchivoConCualquierNombre(t *testing.T) {
	for _, p12 := range []string{"", "secrets", "secrets/"} {
		env, dir := preparar(t, p12)
		ruta := filepath.Join(dir, "JUAN PEREZ 1712345678-010726.p12")
		escribirP12(t, ruta, "clave", ahora.AddDate(-1, 0, 0), ahora.AddDate(1, 0, 0))
		os.WriteFile(filepath.Join(dir, "notas.txt"), []byte("x"), 0o600) //nolint:errcheck

		origen, data, clave, err := env.Cargar("demo")
		if err != nil {
			t.Fatalf("P12=%q: %v", p12, err)
		}
		if origen != ruta || len(data) == 0 || clave != "clave" {
			t.Fatalf("P12=%q: origen=%s clave=%q", p12, origen, clave)
		}
	}
}

func TestVariasFirmasUsaLaVigenteMasNueva(t *testing.T) {
	env, dir := preparar(t, "")
	escribirP12(t, filepath.Join(dir, "a-vencida.p12"), "clave", ahora.AddDate(-3, 0, 0), ahora.AddDate(0, 0, -1))
	escribirP12(t, filepath.Join(dir, "b-actual.p12"), "clave", ahora.AddDate(-1, 0, 0), ahora.AddDate(0, 1, 0))
	escribirP12(t, filepath.Join(dir, "c-renovada.pfx"), "clave", ahora.AddDate(0, 0, -2), ahora.AddDate(2, 0, 0))
	escribirP12(t, filepath.Join(dir, "d-otra-clave.p12"), "otra", ahora.AddDate(0, 0, -2), ahora.AddDate(5, 0, 0))

	origen, _, _, err := env.Cargar("demo")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(origen) != "c-renovada.pfx" {
		t.Fatalf("eligió %s", origen)
	}
}

func TestVariasFirmasNingunaSirve(t *testing.T) {
	env, dir := preparar(t, "")
	escribirP12(t, filepath.Join(dir, "a.p12"), "otra", ahora.AddDate(-1, 0, 0), ahora.AddDate(1, 0, 0))
	escribirP12(t, filepath.Join(dir, "b.p12"), "clave", ahora.AddDate(-3, 0, 0), ahora.AddDate(0, 0, -1))

	_, _, _, err := env.Cargar("demo")
	if err == nil || !strings.Contains(err.Error(), "a.p12 (no abre con la contraseña)") || !strings.Contains(err.Error(), "b.p12 (no vigente)") {
		t.Fatalf("error inesperado: %v", err)
	}
}

func TestCarpetaVaciaYArchivoExplicito(t *testing.T) {
	env, dir := preparar(t, "")
	if _, _, _, err := env.Cargar("demo"); err == nil || !strings.Contains(err.Error(), "no hay ningún archivo .p12") {
		t.Fatalf("error inesperado: %v", err)
	}

	env, dir = preparar(t, "secrets/fija.p12")
	escribirP12(t, filepath.Join(dir, "fija.p12"), "clave", ahora.AddDate(-1, 0, 0), ahora.AddDate(1, 0, 0))
	escribirP12(t, filepath.Join(dir, "otra.p12"), "clave", ahora.AddDate(-1, 0, 0), ahora.AddDate(3, 0, 0))
	origen, _, _, err := env.Cargar("demo")
	if err != nil || filepath.Base(origen) != "fija.p12" {
		t.Fatalf("origen=%s err=%v", origen, err)
	}
}

func TestFaltaClave(t *testing.T) {
	env, _ := preparar(t, "")
	os.Unsetenv("FIRMA_DEMO_CLAVE")
	if _, _, _, err := env.Cargar("demo"); err == nil || !strings.Contains(err.Error(), "FIRMA_DEMO_CLAVE") {
		t.Fatalf("error inesperado: %v", err)
	}
}
