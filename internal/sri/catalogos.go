// Package sri implementa lo que exige el SRI de Ecuador a una factura
// electrónica en el esquema offline: clave de acceso, XML v1.1.0,
// firma XAdES-BES y los web services de recepción y autorización.
package sri

import "github.com/shopspring/decimal"

// Códigos de documento (ficha técnica, tabla 3).
const (
	CodDocFactura     = "01"
	CodDocNotaCredito = "04"
)

// NombresDoc es el nombre de cada comprobante, como sale en el RIDE.
var NombresDoc = map[string]string{
	CodDocFactura:     "FACTURA",
	CodDocNotaCredito: "NOTA DE CRÉDITO",
}

// Ambientes (tabla 4).
const (
	AmbientePruebas    = 1
	AmbienteProduccion = 2
)

// Tipos de identificación del comprador (tabla 6).
const (
	IDRUC             = "04"
	IDCedula          = "05"
	IDPasaporte       = "06"
	IDConsumidorFinal = "07"
	IDExterior        = "08"
)

// Identificación y nombre fijos del consumidor final.
const (
	ConsumidorFinalID     = "9999999999999"
	ConsumidorFinalNombre = "CONSUMIDOR FINAL"
)

var TiposIdentificacion = map[string]string{
	IDRUC:             "RUC",
	IDCedula:          "Cédula",
	IDPasaporte:       "Pasaporte",
	IDConsumidorFinal: "Consumidor final",
	IDExterior:        "Identificación del exterior",
}

// TarifaIVA describe un código de porcentaje de IVA (impuesto código 2).
type TarifaIVA struct {
	Codigo      string          `json:"codigo"`
	Nombre      string          `json:"nombre"`
	Porcentaje  decimal.Decimal `json:"porcentaje"`
	Descripcion string          `json:"descripcion"`
}

// CodigoImpuestoIVA es el código del impuesto IVA (tabla 16).
const CodigoImpuestoIVA = "2"

// IVAGeneral es el código de la tarifa general vigente (15 % desde abril de 2024).
const IVAGeneral = "4"

// TarifasIVA (tabla 17). Confirmar con el contador cuál aplica a cada producto.
var TarifasIVA = map[string]TarifaIVA{
	"0":  {"0", "IVA 0%", decimal.Zero, "Tarifa 0 %"},
	"2":  {"2", "IVA 12%", decimal.NewFromInt(12), "Tarifa anterior, ya no vigente para ventas nuevas"},
	"3":  {"3", "IVA 14%", decimal.NewFromInt(14), "Tarifa temporal 2016-2017"},
	"4":  {"4", "IVA 15%", decimal.NewFromInt(15), "Tarifa general vigente"},
	"5":  {"5", "IVA 5%", decimal.NewFromInt(5), "Tarifa reducida (p. ej. materiales de construcción)"},
	"6":  {"6", "No objeto de IVA", decimal.Zero, "No objeto de impuesto"},
	"7":  {"7", "Exento de IVA", decimal.Zero, "Exento de IVA"},
	"10": {"10", "IVA 13%", decimal.NewFromInt(13), "Tarifa temporal"},
}

// FormasPago (tabla 24).
var FormasPago = map[string]string{
	"01": "Sin utilización del sistema financiero",
	"15": "Compensación de deudas",
	"16": "Tarjeta de débito",
	"17": "Dinero electrónico",
	"18": "Tarjeta prepago",
	"19": "Tarjeta de crédito",
	"20": "Otros con utilización del sistema financiero",
	"21": "Endoso de títulos",
}

// FormaPagoPredeterminada: transferencia bancaria.
const FormaPagoPredeterminada = "20"

// Regímenes del emisor y la leyenda que exige cada uno en el XML y el RIDE.
const (
	RegimenGeneral           = "general"
	RegimenRimpeEmprendedor  = "rimpe_emprendedor"
	RegimenRimpeNegocioPopul = "rimpe_negocio_popular"
)

var Regimenes = map[string]string{
	RegimenGeneral:           "Régimen general",
	RegimenRimpeEmprendedor:  "RIMPE emprendedor",
	RegimenRimpeNegocioPopul: "RIMPE negocio popular",
}

// LeyendaRimpe devuelve el texto de contribuyenteRimpe, o "" si no aplica.
// El XSD publicado solo acepta la leyenda de emprendedor; la de negocio
// popular viene del anexo 22 de la ficha técnica 2.34.
func LeyendaRimpe(regimen string) string {
	switch regimen {
	case RegimenRimpeEmprendedor:
		return "CONTRIBUYENTE RÉGIMEN RIMPE"
	case RegimenRimpeNegocioPopul:
		return "CONTRIBUYENTE NEGOCIO POPULAR - RÉGIMEN RIMPE"
	}
	return ""
}

// Códigos de mensajes del SRI que cambian el flujo.
const (
	MsgClaveRegistrada      = "43" // la clave ya fue recibida: pasar a autorización
	MsgSecuencialRegistrado = "45" // el secuencial ya existe: hace falta uno nuevo
	MsgClaveEnProcesamiento = "70" // el SRI todavía la está procesando
)
