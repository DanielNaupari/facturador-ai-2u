# Integraciones con el SRI

Qué servicios del SRI usa el facturador, cuáles se pueden sumar y cómo hacerlo. Si vas a contribuir una integración, empieza por aquí.

## Lo que ya está integrado

| Servicio | Para qué | Dónde está |
|---|---|---|
| **Recepción de comprobantes** (web service SOAP, esquema offline) | Enviar el XML firmado. | `internal/sri/ws.go` → `Recepcion` |
| **Autorización de comprobantes** (web service SOAP) | Consultar si el comprobante quedó autorizado. | `internal/sri/ws.go` → `Autorizacion` |
| **Factura** (código `01`) | Comprobante principal. | `internal/sri/factura.go` |
| **Nota de crédito** (código `04`) | Devolver, descontar o corregir una factura autorizada sin anularla. | `internal/sri/nota_credito.go`, `internal/core/notas_credito.go` |
| **Consulta de RUC** (catastro) | Autocompletar la razón social y la dirección de un cliente; avisar si el RUC no está activo o el nombre no coincide. | `internal/sri/ruc.go` |

Ambientes: pruebas en `celcer.sri.gob.ec` y producción en `cel.sri.gob.ec`.

### Sobre la consulta de RUC

Usa el mismo servicio que la página *Consulta de RUC* de SRI en línea:

- `GET …/sri-catastro-sujeto-servicio-internet/rest/ConsolidadoContribuyente/obtenerPorNumerosRuc?ruc=<RUC>`: razón social, estado, régimen, contabilidad, retención.
- `GET …/sri-catastro-sujeto-servicio-internet/rest/Establecimiento/consultarPorNumeroRuc?numeroRuc=<RUC>`: establecimientos con su dirección.

**No es una API oficial ni documentada.** El SRI la puede cambiar o bloquear sin aviso. Por eso:

- Es solo una ayuda. Si falla, el cliente se crea igual con los datos que dé el usuario.
- Solo consulta RUC; las cédulas no están en ese servicio.
- No devuelve ni guarda datos de representantes legales.
- Si un día pide captcha, no hay que saltarlo: se desactiva (`App.ConsultaRUC = nil`) y se vuelve a los datos manuales.

### Cómo funciona la nota de crédito

> **Pendiente:** todavía no se ha enviado una nota de crédito al SRI real. El XML sigue el esquema v1.1.0 y pasa las pruebas locales; la primera validación real debe hacerse en el ambiente de pruebas (paso 9 de la guía de abajo).

- Vive en la misma tabla `facturas`, con `cod_doc = '04'` y `doc_modificado_id` apuntando a la factura. Así comparte la firma, la cola de reintentos, el correo, el RIDE y la inmutabilidad.
- La numeración es independiente por tipo: la factura `001-001-000000001` y la nota de crédito `001-001-000000001` pueden existir a la vez. La tabla `secuenciales` ya llevaba `cod_doc`.
- Reglas: solo sobre facturas autorizadas del mismo ambiente; nunca a consumidor final; el total de las notas vigentes no puede pasar el de la factura; el motivo es obligatorio. El saldo se vuelve a comprobar al firmar, con la factura bloqueada.
- El comprador es siempre el de la factura, aunque el cliente haya cambiado después.
- Los totales del mes y por cliente son netos: facturas menos notas de crédito.

## Lo que se puede integrar

Todas usan los mismos web services de recepción y autorización. Lo que cambia es el XML de cada comprobante.

| Prioridad | Integración | Código | Cuándo hace falta | Esfuerzo |
|---|---|---|---|---|
| Alta | **Comprobante de retención** | `07` | Si el emisor es agente de retención: al pagar a un proveedor, retiene IVA o renta y emite la retención. Usa la versión 2.0.0 del esquema; confírmalo en la ficha técnica vigente. | Medio-alto: tablas de porcentajes de retención (renta e IVA) y documento sustento. |
| Media | **Validar facturas de proveedores** | — | Verificar que la factura que te emitieron está autorizada antes de pagarla o declararla. Con `Autorizacion(clave)` ya se puede: falta la herramienta MCP y guardar el resultado. | Bajo. |
| Media | **Nota de débito** | `05` | Cobrar intereses, recargos o gastos sobre una factura ya emitida. | Bajo: parecida a la nota de crédito, con `motivos` en lugar de `detalles`. |
| Media | **Resumen para el ATS** | — | El anexo transaccional se sube a mano en el portal. Se puede generar el XML del ATS (ventas y notas de crédito por cliente y mes) para que el usuario solo lo cargue. | Medio. |
| Baja | **Liquidación de compra** | `03` | Comprarle a alguien que no puede emitir factura (persona sin RUC, proveedor del exterior). | Medio. |
| Baja | **Guía de remisión** | `06` | Traslado de mercadería. Para servicios de software casi no aplica. | Medio. |

No tienen API y siguen siendo manuales en SRI en línea: declaraciones de IVA y renta, carga del ATS, anulación de comprobantes, comprobantes recibidos y la solicitud de autorización de emisión.

## Cómo agregar un comprobante nuevo

Sigue el camino de la nota de crédito; cada paso tiene su equivalente en el código.

1. **Ficha técnica y XSD.** Descarga del sitio del SRI la ficha técnica de comprobantes electrónicos (esquema offline) y el XSD del comprobante (por ejemplo `ComprobanteRetencion_V2.0.0.xsd`). Cópialo a `internal/sri/testdata/xsd/`.
2. **XML en `internal/sri`.** Un archivo por comprobante (`retencion.go`) con su struct, `XML()` y `validar()`. Reutiliza `infoTributaria`, `infoAdicional` y `validarComun` de `factura.go`. El XML se escribe con `xw`, ya canonicalizado; respeta el orden exacto del XSD. Agrega el código a `CodDoc…` y a `NombresDoc` en `catalogos.go`.
3. **Pruebas del XML.** En `sri_test.go`: orden de elementos, validación contra el XSD con `xmllint` y verificación de la firma con `xmlsec1` (`--id-attr:id <raíz>`).
4. **Base de datos.** Una migración nueva en `internal/db/migrations/` (nunca edites las anteriores). Si el comprobante cabe en la tabla `facturas`, amplía el `CHECK` de `cod_doc`. Si necesita datos propios (como las retenciones), crea sus columnas o su tabla, y extiende el trigger de inmutabilidad.
5. **Casos de uso en `internal/core`.** Crear y editar el borrador, sus reglas y la rama en `firmar()` (`emision.go`) que arma el XML según `cod_doc`. La cola, el correo y la autorización ya son genéricos.
6. **RIDE.** `internal/ride` decide el título y los bloques según `Datos.CodDoc`.
7. **Herramientas MCP.** En `internal/mcpserver/server.go`: `crear_…`, `editar_…` y `emitir_…` con `confirmado`, más las instrucciones del servidor (qué pedir y qué mostrar antes de emitir).
8. **Dashboard.** Etiqueta del tipo en `templates/base.html` y bloques propios en `templates/factura.html`.
9. **Prueba real en el ambiente de pruebas.** Antes de producción, emite uno en `celcer.sri.gob.ec` con un emisor en `ambiente = 1`. Es la validación definitiva: el SRI revisa estructura, firma y reglas de negocio.
10. **Documenta** en este archivo y en el README.

`make test` debe pasar completo antes de subir los cambios.
