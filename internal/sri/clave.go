package sri

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"time"
)

// ClaveAcceso arma la clave de acceso de 49 dígitos:
//
//	fecha(8) codDoc(2) ruc(13) ambiente(1) serie(6) secuencial(9)
//	códigoNumérico(8) tipoEmisión(1) dígitoVerificador(1)
func ClaveAcceso(fecha time.Time, codDoc, ruc string, ambiente int, estab, ptoEmi string, secuencial int64, codigoNumerico string) (string, error) {
	if len(ruc) != 13 {
		return "", fmt.Errorf("RUC inválido: %q", ruc)
	}
	if len(estab) != 3 || len(ptoEmi) != 3 {
		return "", fmt.Errorf("serie inválida: %s-%s", estab, ptoEmi)
	}
	if secuencial < 1 || secuencial > 999999999 {
		return "", fmt.Errorf("secuencial fuera de rango: %d", secuencial)
	}
	if len(codigoNumerico) != 8 {
		return "", fmt.Errorf("código numérico debe tener 8 dígitos")
	}
	base := fmt.Sprintf("%s%s%s%d%s%s%09d%s1",
		fecha.Format("02012006"), codDoc, ruc, ambiente, estab, ptoEmi, secuencial, codigoNumerico)
	if len(base) != 48 || !soloDigitos(base) {
		return "", fmt.Errorf("clave de acceso mal formada: %q", base)
	}
	return base + string('0'+byte(Modulo11(base))), nil
}

// Modulo11 calcula el dígito verificador con pesos 2..7 de derecha a izquierda.
func Modulo11(digitos string) int {
	suma, peso := 0, 2
	for i := len(digitos) - 1; i >= 0; i-- {
		suma += int(digitos[i]-'0') * peso
		peso++
		if peso > 7 {
			peso = 2
		}
	}
	dv := 11 - suma%11
	switch dv {
	case 11:
		return 0
	case 10:
		return 1
	}
	return dv
}

// ValidarClaveAcceso comprueba longitud y dígito verificador.
func ValidarClaveAcceso(clave string) bool {
	return len(clave) == 49 && soloDigitos(clave) && int(clave[48]-'0') == Modulo11(clave[:48])
}

// CodigoNumerico genera los 8 dígitos aleatorios de la clave.
func CodigoNumerico() string {
	n, err := rand.Int(rand.Reader, big.NewInt(100000000))
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%08d", n.Int64())
}

func soloDigitos(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
