package ride

import (
	"os"
	"strings"
	"testing"
	"time"

	"facturador/internal/sri"

	"github.com/shopspring/decimal"
)

func TestGenerarConAcentosYTextoLargo(t *testing.T) {
	d := func(s string) decimal.Decimal { return decimal.RequireFromString(s) }
	aut := time.Date(2026, 11, 23, 10, 15, 0, 0, time.UTC)
	pdf, err := Generar(Datos{
		Emisor: sri.Emisor{Ambiente: 1, RUC: "1790011674001", RazonSocial: "AÑO NUEVO CÍA. LTDA.", DirMatriz: "Av. Amazonas — Quito",
			Estab: "001", PtoEmi: "001", Regimen: sri.RegimenRimpeEmprendedor},
		Comprador:          sri.Comprador{TipoIdentificacion: "04", Identificacion: "1710034065001", RazonSocial: "José Núñez…"},
		Email:              "jose@cliente.test",
		Numero:             "001-001-000000001",
		ClaveAcceso:        "2311202601179001167400110010010000000011234567813",
		NumeroAutorizacion: "2311202601179001167400110010010000000011234567813",
		FechaAutorizacion:  &aut,
		FechaEmision:       aut,
		Lineas: []Linea{{Codigo: "DEV", Descripcion: strings.Repeat("Desarrollo de módulo de facturación electrónica ", 8) + "Supercalifragilisticoespialidosoextremadamentelargo",
			Cantidad: d("1"), PrecioUnitario: d("1000"), Descuento: d("0"), Subtotal: d("1000")}},
		Grupos:            []sri.GrupoIVA{{CodigoPorcentaje: "4", Tarifa: d("15"), Base: d("1000"), Valor: d("150")}},
		TotalSinImpuestos: d("1000"), TotalIVA: d("150"), ImporteTotal: d("1150"), FormaPago: "20", PlazoDias: 30,
		InfoAdicional: []sri.CampoAdicional{{Nombre: "Teléfono", Valor: "0999999999"}},
		Marca:         "PRUEBAS SIN VALOR",
	})
	if err != nil {
		t.Fatal(err)
	}
	if p := os.Getenv("RIDE_SALIDA"); p != "" {
		os.WriteFile(p, pdf, 0o600) //nolint:errcheck
	}
	if !strings.HasPrefix(string(pdf), "%PDF") || len(pdf) < 2000 {
		t.Fatalf("PDF inválido (%d bytes)", len(pdf))
	}
}
