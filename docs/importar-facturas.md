# Importar facturas hechas con otro sistema

Si emitías antes con otro sistema (por ejemplo el Facturador del SRI), puedes guardar esas facturas aquí para tener el historial, los totales por mes y por cliente completos, y poder emitir notas de crédito sobre ellas.

```bash
docker cp facturas.json facturador:/tmp/facturas.json
docker exec facturador facturador importar --archivo /tmp/facturas.json
```

## Qué hace

- Comprueba que la **clave de acceso** sea válida y que corresponda al emisor, al número y a la fecha de cada factura.
- Recalcula los totales con las líneas y los compara con `total_esperado`, el total de la factura original. Si no coinciden, esa factura no se importa.
- Crea el punto de emisión del otro sistema (por ejemplo `001-001`) sin volverlo el predeterminado, y deja su numeración después de la última importada.
- Si una factura ya estaba (misma clave), la deja como está. Se puede correr varias veces.
- Las importadas quedan marcadas: no van a la cola del SRI ni se reenvían por correo.

## El archivo

Una lista JSON. El cliente tiene que existir antes (créalo con el agente; con RUC basta el número).

```json
[
  {
    "numero": "001-001-000000001",
    "fecha_emision": "2026-07-15",
    "clave_acceso": "1507202601…",
    "fecha_autorizacion": "2026-07-15T10:23:39-05:00",
    "estado": "autorizada",
    "cliente": "1790…001",
    "razon_social_comprador": "Nombre tal como salió en la factura",
    "forma_pago": "20",
    "items": [{ "descripcion": "Desarrollo de software", "cantidad": 1, "precio_unitario": 850, "iva": "4" }],
    "total_esperado": "977.50",
    "xml": "<factura id=\"comprobante\" …>…</factura>"
  }
]
```

| Campo | Obligatorio | Nota |
|---|---|---|
| `numero`, `fecha_emision`, `clave_acceso` | Sí | La clave sale del RIDE (PDF) o de la retención que te hizo el cliente (`numAutDocSustento`). |
| `estado` | Sí | `autorizada` o `anulada` (con `motivo_anulacion` opcional). |
| `cliente` | Sí | Identificación de un cliente guardado. |
| `items`, `total_esperado` | Sí | Precios sin IVA, como en el RIDE. |
| `razon_social_comprador`, `direccion_comprador` | No | Si el cliente se llama distinto hoy. |
| `fecha_autorizacion` | No | RFC 3339. |
| `xml` | No | El comprobante firmado. |

## Dónde sacar los datos

- **RIDE (PDF):** número, fecha, clave de acceso, líneas y total. `pdftotext -layout factura.pdf -` ayuda a leerlo.
- **XML del SRI:** el web service de autorización (`AutorizacionComprobantesOffline`) devuelve el XML con solo la clave de acceso, pero **solo de comprobantes recientes**. Para los más antiguos responde «fecha de emisión fuera del rango permitido». En ese caso se importan sin XML, que sigue disponible en SRI en línea → Facturación electrónica → Producción → Consultas.
- **Retenciones recibidas:** cada XML de retención trae el número, la fecha y la clave de acceso de tu factura (`numDocSustento`, `fechaEmisionDocSustento`, `numAutDocSustento`). Sirven cuando no tienes el PDF.

Guarda el archivo y los documentos originales fuera del repo: la carpeta `archivo/` está en `.gitignore` para eso.
