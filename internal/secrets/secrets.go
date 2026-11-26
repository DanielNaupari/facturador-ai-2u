// Package secrets entrega la firma electrónica (.p12) y su contraseña.
//
// La base de datos solo guarda un nombre (firma_ref). El archivo y la clave
// salen de aquí, para poder cambiar de origen (variables de entorno hoy, un
// gestor de secretos como AWS Secrets Manager mañana) sin tocar el resto.
package secrets

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"facturador/internal/sri"
)

// CarpetaPorDefecto es donde se busca la firma si FIRMA_<REF>_P12 no está definida.
const CarpetaPorDefecto = "secrets"

type Store interface {
	// Firma devuelve el contenido del .p12 y su contraseña.
	Firma(ctx context.Context, ref string) (p12 []byte, clave string, err error)
}

// Env lee FIRMA_<REF>_CLAVE y, opcionalmente, FIRMA_<REF>_P12, que puede ser:
//
//   - vacío o sin definir: se busca en la carpeta secrets/;
//   - una carpeta (relativa a BaseDir): se usa el .p12 que haya dentro;
//   - un archivo: se usa ese archivo;
//   - "base64:..." con el archivo codificado.
//
// En una carpeta con un solo .p12 o .pfx se usa ese, se llame como se llame.
// Si hay varios (por ejemplo, la firma renovada junto a la vieja), se usa la
// vigente que vence más tarde entre las que abren con la contraseña.
type Env struct {
	BaseDir string
	Ahora   func() time.Time
}

func (e Env) Firma(_ context.Context, ref string) ([]byte, string, error) {
	_, data, clave, err := e.Cargar(ref)
	return data, clave, err
}

// Cargar es como Firma pero también dice de dónde salió (ruta del archivo o "base64").
func (e Env) Cargar(ref string) (origen string, p12 []byte, clave string, err error) {
	if ref == "" {
		return "", nil, "", fmt.Errorf("el emisor no tiene firma configurada (firma_ref vacío)")
	}
	pref := "FIRMA_" + Normalizar(ref)
	clave, hayClave := os.LookupEnv(pref + "_CLAVE")
	if !hayClave {
		return "", nil, "", fmt.Errorf("falta %s_CLAVE en el entorno (.env)", pref)
	}
	src := strings.TrimSpace(os.Getenv(pref + "_P12"))
	if b64, ok := strings.CutPrefix(src, "base64:"); ok {
		data, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return "", nil, "", fmt.Errorf("%s_P12 no es base64 válido", pref)
		}
		return "base64", data, clave, nil
	}
	if src == "" {
		src = CarpetaPorDefecto
	}
	if !filepath.IsAbs(src) {
		src = filepath.Join(e.BaseDir, src)
	}
	st, err := os.Stat(src)
	if err != nil {
		return "", nil, "", fmt.Errorf("no se encontró la firma en %s", src)
	}
	if !st.IsDir() {
		data, err := os.ReadFile(src)
		if err != nil {
			return "", nil, "", fmt.Errorf("no se pudo leer la firma: %w", err)
		}
		return src, data, clave, nil
	}
	ruta, data, err := e.elegir(src, clave, pref)
	if err != nil {
		return "", nil, "", err
	}
	return ruta, data, clave, nil
}

func (e Env) elegir(dir, clave, pref string) (string, []byte, error) {
	entradas, err := os.ReadDir(dir)
	if err != nil {
		return "", nil, fmt.Errorf("no se pudo abrir la carpeta de firmas %s: %w", dir, err)
	}
	var candidatos []string
	for _, en := range entradas {
		if en.IsDir() || strings.HasPrefix(en.Name(), ".") {
			continue
		}
		switch strings.ToLower(filepath.Ext(en.Name())) {
		case ".p12", ".pfx":
			candidatos = append(candidatos, filepath.Join(dir, en.Name()))
		}
	}
	sort.Strings(candidatos)
	switch len(candidatos) {
	case 0:
		return "", nil, fmt.Errorf("no hay ningún archivo .p12 en %s: copia ahí tu firma electrónica", dir)
	case 1:
		data, err := os.ReadFile(candidatos[0])
		if err != nil {
			return "", nil, fmt.Errorf("no se pudo leer la firma: %w", err)
		}
		return candidatos[0], data, nil
	}

	ahora := time.Now()
	if e.Ahora != nil {
		ahora = e.Ahora()
	}
	var (
		mejor     string
		mejorData []byte
		hasta     time.Time
		descartes []string
	)
	for _, ruta := range candidatos {
		nombre := filepath.Base(ruta)
		data, err := os.ReadFile(ruta)
		if err != nil {
			descartes = append(descartes, nombre+" (no se pudo leer)")
			continue
		}
		cert, err := sri.CargarP12(data, clave)
		if err != nil {
			descartes = append(descartes, nombre+" (no abre con la contraseña)")
			continue
		}
		if err := cert.Vigente(ahora); err != nil {
			descartes = append(descartes, nombre+" (no vigente)")
			continue
		}
		if cert.Cert.NotAfter.After(hasta) {
			mejor, mejorData, hasta = ruta, data, cert.Cert.NotAfter
		}
	}
	if mejor == "" {
		return "", nil, fmt.Errorf("hay %d archivos de firma en %s y ninguno sirve: %s. Deja solo el correcto o indica el archivo en %s_P12",
			len(candidatos), dir, strings.Join(descartes, ", "), pref)
	}
	return mejor, mejorData, nil
}

// Normalizar convierte "ai-2u" en "AI_2U".
func Normalizar(ref string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToUpper(r)
		}
		return '_'
	}, ref)
}
