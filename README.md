# Facturador

Facturación electrónica propia ante el SRI de Ecuador, multi-emisor y **agent first**: todo se maneja desde el chat con Claude (crear clientes y productos, facturar, emitir, programar recordatorios mensuales). La web es un dashboard sencillo para mirar. Primer emisor: AI-2U.

Desarrollado por **[AI-2U](https://ai-2u.com)**.

- Requisitos tributarios y orden de trabajo: [docs/emisor-electronico-sri.md](docs/emisor-electronico-sri.md)

> Nunca subir al repo certificados `.p12`, contraseñas ni archivos `.env`.

## Cómo está hecho

Un solo binario en Go con Postgres:

| Comando | Para qué |
|---|---|
| `facturador mcp` | Servidor MCP por stdio. Es lo que usa Claude (Desktop o Code) como "chat". También corre el worker. |
| `facturador serve` | Dashboard web en `http://localhost:8080` y worker. |
| `facturador migrar` | Aplica las migraciones (los otros comandos también lo hacen al arrancar). |
| `facturador firma-prueba` | Crea un `.p12` autofirmado para probar en local. |
| `facturador firma-info --ref X` | Muestra titular, serial y vigencia de una firma. |
| `facturador verificar` | Revisa paso a paso qué falta para emitir: `.env`, base, firma, empresa, conexión con el SRI y primera factura. |

El **worker** corre cada 30 s: ejecuta los recordatorios del día, reintenta las facturas que el SRI no recibió o no ha autorizado y reenvía correos pendientes. Puede correr en los dos procesos a la vez sin duplicar nada.

```
cmd/facturador        punto de entrada
internal/sri          clave de acceso, XML v1.1.0, firma XAdES-BES, web services, catálogos
internal/core         casos de uso: emisores, clientes, productos, facturas, emisión, recordatorios
internal/mcpserver    herramientas MCP (el chat)
internal/web          dashboard (plantillas Go, sin JavaScript de framework)
internal/ride         RIDE en PDF
internal/db           Postgres y migraciones (secuencial con bloqueo, inmutabilidad por trigger)
```

## Puesta en marcha

**La forma fácil:** abre `claude` en esta carpeta y escribe `/inicializar-facturador` (o «inicializa el facturador»). La skill del proyecto (`.claude/skills/inicializar-facturador`) te guía paso a paso y retoma donde quedaste. En cualquier momento puedes ver en qué paso vas con `make verificar`.

**A mano:** requisitos Go 1.26 o superior y Docker.

```bash
cp .env.example .env          # completa los valores
make db                       # Postgres en localhost:5434
make build                    # bin/facturador
./bin/facturador serve        # dashboard en http://localhost:8080
```

### Conectar Claude

**Claude Code**: el repo trae `.mcp.json`. Abre `claude` en esta carpeta y aprueba el servidor `facturador`.

**Claude Desktop**: en *Settings → Developer → Edit Config* agrega (con rutas absolutas):

```json
{
  "mcpServers": {
    "facturador": {
      "command": "/ruta/a/Facturador/bin/facturador",
      "args": ["mcp", "--env", "/ruta/a/Facturador/.env"]
    }
  }
}
```

Reinicia Claude Desktop. Lo primero que hace el agente es llamar a `resumen` y contarte lo pendiente.

### Lo que puedes pedirle

- «Configura mi empresa: RUC …, razón social …, dirección matriz …, RIMPE emprendedor, ambiente de pruebas, firma ai2u.»
- «Agrega al cliente Comercial Andina, RUC 1790…001, correo pagos@andina.com.»
- «Crea el servicio Soporte mensual a 450 dólares más IVA.»
- «Factúrale a Andina el soporte de noviembre y 12 horas de desarrollo a 35.» → te muestra el borrador → «Sí, emítela».
- «Recuérdame facturarle a Andina el soporte el día 1 de cada mes.»
- «¿Qué tengo pendiente?», «¿Cuánto facturé en octubre?», «Reenvía la factura 001-001-000000012 a contabilidad@andina.com».

El agente nunca emite sin tu confirmación explícita: la herramienta `emitir_factura` exige `confirmado=true` y sus instrucciones le piden mostrarte el borrador antes.

## Conectarse al SRI paso a paso

El SRI no certifica software: valida cada comprobante al recibirlo. Estos son los pasos para pasar de cero a la primera factura real.

### 1. Trámites (una sola vez)

1. **Firma electrónica `.p12`** del representante legal, como miembro de empresa, en **archivo** (no token). Entidades acreditadas: Security Data, Uanataca, ANF, Banco Central, entre otras. Guarda la contraseña y la fecha de vencimiento.
2. **SRI en línea** (srienlinea.sri.gob.ec) con el usuario del RUC de la empresa → *Facturación electrónica → Pruebas → Autorización → Solicitud de emisión → Siguiente* (acepta el acuerdo de uso de medios electrónicos si lo pide) para **solicitar el ambiente de pruebas**. Si ya lo tienes, el SRI responde «Ya tiene una solicitud de autorización aprobada en ambiente de pruebas». Para producción el camino es el mismo, bajo *Producción*.
3. Define **establecimiento y punto de emisión** (por omisión `001-001`). Si ya emites con otro sistema, usa otro punto de emisión: los secuenciales no se comparten.
4. Confirma con el contador: régimen (general o RIMPE), obligado a llevar contabilidad, contribuyente especial o agente de retención, y la tarifa de IVA de cada servicio.

### 2. Configurar la firma

Copia el `.p12` tal como te lo entregó la entidad a la carpeta `secrets/` (ya existe y git la ignora). No hace falta renombrarlo.

En `.env` solo va la contraseña:

```
FIRMA_AI2U_P12=
FIRMA_AI2U_CLAVE=la-contraseña-del-p12
```

Con `FIRMA_AI2U_P12` vacía se usa el `.p12` que haya en `secrets/`. Si hay varios (por ejemplo, al renovar la firma dejas la nueva junto a la vieja), se usa la vigente que vence más tarde. Para fijar un archivo concreto, pon su ruta en `FIRMA_AI2U_P12`.

Comprueba que abre bien y cuál archivo tomó:

```bash
./bin/facturador firma-info --ref ai2u
```

En el chat: «Configura la firma del emisor como ai2u». El nombre (`ai2u`) es lo único que se guarda en la base; el archivo y la clave solo viven en `.env` (o, más adelante, en un gestor de secretos).

### 3. Probar en el ambiente de pruebas (`celcer.sri.gob.ec`)

1. Emisor con `ambiente = 1` (es el valor por omisión).
2. Pide una factura pequeña a un cliente real o a consumidor final y emítela.
3. El agente te dirá si quedó **autorizada**, **devuelta** (error de estructura o datos: explica el mensaje y la corrige) o **en proceso** (se reintenta sola).
4. Revisa el RIDE desde el dashboard. Las facturas de pruebas llevan la marca «PRUEBAS SIN VALOR».
5. Repite con casos distintos: cliente con RUC, con cédula, consumidor final, IVA 0 %, descuento y crédito con plazo.

### 4. Pasar a producción (`cel.sri.gob.ec`)

1. En SRI en línea, solicita el **ambiente de producción**.
2. En el chat: «Pasa el emisor a producción» (`ambiente = 2`). La numeración de producción empieza en 1, aparte de la de pruebas.
3. Emite una primera factura real de monto pequeño y verifícala en el portal del SRI con la clave de acceso.
4. Configura el correo saliente (`SMTP_*` en `.env`) para que cada factura autorizada llegue sola al cliente con el PDF y el XML.

Una factura autorizada ya no se puede editar (lo impide la base de datos). Si hay que corregirla, se anula en SRI en línea y se registra con «marca la factura … como anulada».

## Dashboard

`./bin/facturador serve` y abre `http://localhost:8080`: resumen del mes (facturado, IVA, autorizadas, por resolver), lo pendiente, los últimos 6 meses, facturas con su RIDE y XML, clientes, productos y recordatorios. Es de solo lectura.

Si lo expones fuera de tu máquina (`HTTP_ADDR` distinto de localhost), define `DASHBOARD_CLAVE`; sin ella el servidor no arranca.

## Pruebas

```bash
make test
```

- El XML se valida contra el XSD oficial de factura v1.1.0 (`internal/sri/testdata/xsd`).
- La firma XAdES-BES se verifica con `xmlsec1` (independiente del código) y se comprueba que una alteración la invalida. Requiere `brew install libxmlsec1`.
- Las pruebas de integración corren contra Postgres y un SRI simulado: emisión, devolución y corrección, SRI caído con reintento, numeración concurrente sin huecos ni duplicados, inmutabilidad, tope de consumidor final, recordatorios y el MCP de punta a punta.

## Pendiente de confirmar

- **Primera prueba real contra `celcer`**: todo lo anterior se probó contra un SRI simulado; falta la firma `.p12` real para el primer envío.
- **Tope de consumidor final**: configurado en USD 50 (`CONSUMIDOR_FINAL_TOPE`). Confírmalo con el contador.
- **Tarifas de IVA**: la tabla está en `internal/sri/catalogos.go` (15 % general, código 4).
- **RIMPE negocio popular**: la leyenda viene de la ficha técnica 2.34; el XSD publicado solo acepta la de emprendedor.
- **Chat desde claude.ai (web o móvil)**: necesita el MCP por HTTP con autenticación. Hoy funciona con Claude Desktop y Claude Code.
- Fases siguientes: notas de crédito, retenciones e integración con Kallary.

## Licencia

[Apache 2.0](LICENSE). Puedes usarlo, modificarlo y distribuirlo, también con fines comerciales, siempre que conserves el aviso de autoría del archivo [NOTICE](NOTICE).

Facturador es un proyecto desarrollado por [AI-2U](https://ai-2u.com).
