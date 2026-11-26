package sri

import (
	"fmt"
	"strings"
)

// ValidarIdentificacion revisa la identificación del comprador según su tipo.
// Devuelve un error si es inválida y una advertencia si pasa la forma pero
// no el dígito verificador (el SRI emite algunos RUC de sociedades que no
// cumplen el algoritmo clásico).
func ValidarIdentificacion(tipo, id string) (advertencia string, err error) {
	id = strings.TrimSpace(id)
	switch tipo {
	case IDCedula:
		if !CedulaValida(id) {
			return "", fmt.Errorf("cédula inválida: %q", id)
		}
	case IDRUC:
		return validarRUC(id)
	case IDConsumidorFinal:
		if id != ConsumidorFinalID {
			return "", fmt.Errorf("el consumidor final se identifica con %s", ConsumidorFinalID)
		}
	case IDPasaporte, IDExterior:
		if id == "" || len(id) > 20 {
			return "", fmt.Errorf("identificación inválida: debe tener entre 1 y 20 caracteres")
		}
	default:
		return "", fmt.Errorf("tipo de identificación desconocido: %q (usa 04 RUC, 05 cédula, 06 pasaporte, 07 consumidor final, 08 exterior)", tipo)
	}
	return "", nil
}

// TipoPorIdentificacion deduce el tipo cuando no se indica.
func TipoPorIdentificacion(id string) string {
	id = strings.TrimSpace(id)
	switch {
	case id == ConsumidorFinalID:
		return IDConsumidorFinal
	case len(id) == 13 && soloDigitos(id):
		return IDRUC
	case len(id) == 10 && soloDigitos(id):
		return IDCedula
	default:
		return IDPasaporte
	}
}

// CedulaValida aplica el módulo 10 de la cédula ecuatoriana.
func CedulaValida(c string) bool {
	if len(c) != 10 || !soloDigitos(c) {
		return false
	}
	prov := int(c[0]-'0')*10 + int(c[1]-'0')
	if (prov < 1 || prov > 24) && prov != 30 {
		return false
	}
	if c[2] > '5' {
		return false
	}
	suma := 0
	for i := 0; i < 9; i++ {
		d := int(c[i] - '0')
		if i%2 == 0 {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		suma += d
	}
	return (10-suma%10)%10 == int(c[9]-'0')
}

func validarRUC(r string) (string, error) {
	if len(r) != 13 || !soloDigitos(r) {
		return "", fmt.Errorf("RUC inválido: debe tener 13 dígitos")
	}
	if r[10:] == "000" {
		return "", fmt.Errorf("RUC inválido: el establecimiento no puede ser 000")
	}
	prov := int(r[0]-'0')*10 + int(r[1]-'0')
	if (prov < 1 || prov > 24) && prov != 30 {
		return "", fmt.Errorf("RUC inválido: código de provincia %02d", prov)
	}
	switch {
	case r[2] < '6':
		if !CedulaValida(r[:10]) {
			return "", fmt.Errorf("RUC inválido: los 10 primeros dígitos no son una cédula válida")
		}
	case r[2] == '6':
		if !mod11(r[:8], []int{3, 2, 7, 6, 5, 4, 3, 2}, r[8]) {
			return "RUC de entidad pública con dígito verificador atípico; confirma que esté bien escrito", nil
		}
	case r[2] == '9':
		if !mod11(r[:9], []int{4, 3, 2, 7, 6, 5, 4, 3, 2}, r[9]) {
			return "RUC de sociedad con dígito verificador atípico; confirma que esté bien escrito", nil
		}
	default:
		return "", fmt.Errorf("RUC inválido: tercer dígito %c", r[2])
	}
	return "", nil
}

func mod11(digitos string, pesos []int, dv byte) bool {
	suma := 0
	for i := range pesos {
		suma += int(digitos[i]-'0') * pesos[i]
	}
	v := 11 - suma%11
	if v == 11 {
		v = 0
	}
	return v < 10 && byte('0'+v) == dv
}
