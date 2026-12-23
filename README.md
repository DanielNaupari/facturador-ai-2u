# Facturador

Facturación electrónica propia ante el SRI de Ecuador, multi-emisor y **agent first**: todo se maneja conversando con un agente de IA. Le pides en lenguaje normal que cree clientes y productos, prepare la factura, la emita al SRI o te recuerde facturar cada mes. La web es un dashboard sencillo para mirar. Primer emisor: AI-2U.

```text
Tú:      Factúrale a Comercial Andina el soporte de noviembre y 12 horas de desarrollo a 35.
Agente:  Borrador listo para Comercial Andina (RUC 1790…001):
           Soporte mensual        1 × $450,00   $450,00
           Horas de desarrollo   12 × $35,00    $420,00
           Subtotal IVA 15 %                    $870,00
           IVA 15 %                             $130,50
           Total                              $1.000,50
         ¿La emito?
Tú:      Sí, emítela.
Agente:  Autorizada por el SRI: 001-002-000000015. Le envié el PDF y el XML a pagos@andina.example.com.
```

## Pantallas

Todo se hace por chat. Además tienes un dashboard de solo lectura para revisar lo facturado. Las capturas usan datos ficticios.

**Resumen del mes:** lo facturado, el IVA a declarar, lo pendiente (facturas devueltas por el SRI, borradores, recordatorios que tocan) y los últimos 6 meses.

![Resumen del mes](docs/img/resumen.png)

**Facturas:** todas, con su estado en el SRI y filtros por estado, mes y cliente. Si el SRI devuelve una, se ve el motivo.

![Lista de facturas](docs/img/facturas.png)

**Detalle de una factura:** cliente, líneas, totales, clave de acceso y autorización, con descarga del RIDE (PDF) y del XML firmado.

![Detalle de una factura](docs/img/factura.png)

**RIDE:** el PDF que recibe el cliente. En el ambiente de pruebas lleva la marca «PRUEBAS SIN VALOR».

![RIDE en PDF](docs/img/ride.png)

**Recordatorios:** facturación recurrente. El día indicado el sistema avisa, deja la factura en borrador o la emite sola.

![Recordatorios](docs/img/recordatorios.png)

## Con qué agentes funciona

**Funciona con cualquier agente compatible con [MCP](https://modelcontextprotocol.io)** (el estándar abierto para conectar herramientas a la IA): Claude Code, Claude Desktop, Codex de OpenAI, Gemini CLI, opencode, Cursor, VS Code con Copilot y otros. Ver [Conectar tu agente](#conectar-tu-agente).

Desarrollado por **[AI-2U](https://ai-2u.com)**.

- Requisitos tributarios y orden de trabajo: [docs/emisor-electronico-sri.md](docs/emisor-electronico-sri.md)
- Servicios del SRI integrados, los que se pueden sumar y cómo hacerlo: [docs/integraciones-sri.md](docs/integraciones-sri.md)

> Nunca subir al repo certificados `.p12`, contraseñas ni archivos `.env`. Los documentos tributarios (facturas, declaraciones, retenciones) van en `archivo/`, que git ignora.

## Cómo está hecho

Un solo binario en Go con Postgres:

| Comando | Para qué |
|---|---|
| `facturador mcp` | Servidor MCP por stdio. Es lo que usa el agente (Claude, Codex, Gemini CLI, opencode…) como "chat". También corre el worker. |
| `facturador serve` | Dashboard web en `http://localhost:8080` y worker. |
| `facturador migrar` | Aplica las migraciones (los otros comandos también lo hacen al arrancar). |
| `facturador firma-prueba` | Crea un `.p12` autofirmado para probar en local. |
| `facturador firma-info --ref X` | Muestra titular, serial y vigencia de una firma. |
| `facturador verificar` | Revisa paso a paso qué falta para emitir: `.env`, base, firma, empresa, conexión con el SRI y primera factura. |
| `facturador importar --archivo X.json` | Guarda facturas hechas antes con otro sistema (historial y totales completos). Ver [docs/importar-facturas.md](docs/importar-facturas.md). |

El **worker** corre cada 30 s: ejecuta los recordatorios del día, reintenta las facturas que el SRI no recibió o no ha autorizado y reenvía correos pendientes. Puede correr en los dos procesos a la vez sin duplicar nada.

```
cmd/facturador        punto de entrada
internal/sri          clave de acceso, XML de factura y nota de crédito, firma XAdES-BES, web services, consulta de RUC, catálogos
internal/core         casos de uso: emisores, clientes, productos, facturas, notas de crédito, emisión, recordatorios
internal/mcpserver    herramientas MCP (el chat)
internal/web          dashboard (plantillas Go, sin JavaScript de framework)
internal/ride         RIDE en PDF
internal/db           Postgres y migraciones (secuencial con bloqueo, inmutabilidad por trigger)
```

## Puesta en marcha

**La forma fácil:** abre `claude` en esta carpeta y escribe `/inicializar-facturador` (o «inicializa el facturador»). La skill del proyecto (`.claude/skills/inicializar-facturador`) te guía paso a paso y retoma donde quedaste. En cualquier momento puedes ver en qué paso vas con `make verificar`.

**A mano (Mac y Linux):** solo necesitas Docker. En Windows, ve a [Windows](#windows).

```bash
cp .env.example .env          # completa los valores
make arriba                   # levanta la base, el dashboard, el MCP y los respaldos
```

El dashboard queda en http://localhost:8080 y la base en `localhost:5434`. Los contenedores vuelven solos cuando arranca Docker; para que Docker arranque con la computadora, activa *Settings → General → Start Docker Desktop when you sign in*. El MCP corre en el mismo contenedor del dashboard, que se llama `facturador`.

Corre `make arriba` otra vez después de cambiar el código o el `.env`, y reconecta el MCP en tu agente (en Claude Code, `/mcp`).

Los comandos del facturador se corren dentro del contenedor: `docker exec facturador facturador <comando>`. Para desarrollar sin la imagen (requiere Go 1.26 o superior): `docker compose stop dashboard && make dev`.

### Windows

No hace falta instalar `make`: el repo trae `make.cmd`, con los mismos comandos.

1. Instala los requisitos en PowerShell y reinicia si Docker lo pide (usa WSL 2):

   ```powershell
   winget install Docker.DockerDesktop
   winget install Git.Git
   ```

2. Abre Docker Desktop y espera a que diga que está corriendo.
3. En la carpeta del proyecto:

   ```powershell
   Copy-Item .env.example .env   # completa los valores
   .\make arriba                 # levanta la base, el dashboard, el MCP y los respaldos
   .\make verificar              # revisa qué falta para facturar
   ```

| Mac y Linux | Windows |
|---|---|
| `make arriba`, `make respaldo`, `make verificar`, `make test`… | `.\make arriba`, `.\make respaldo`, `.\make verificar`, `.\make test`… |
| `cp .env.example .env` | `Copy-Item .env.example .env` |

Los comandos `docker …` y la conexión con el agente son iguales en los tres sistemas. `make build`, `make dev` y `make test` son para desarrollar y necesitan Go (`winget install GoLang.Go`).

### Respaldos

El contenedor `respaldos` guarda una copia diaria de la base en `respaldos/` (git la ignora). Si la computadora estaba apagada, la hace al volver. Conserva 30 días y, sin límite, la primera de cada mes. Cambia la carpeta y los días con `RESPALDOS_DIR` y `RESPALDOS_DIAS` en `.env`.

```bash
make respaldo                 # una copia ahora mismo
docker compose ps respaldos   # «unhealthy» si la última tiene más de 26 horas
```

Para restaurar (reemplaza los datos actuales; haz antes `make respaldo` y cierra tu agente, que también usa la base):

```bash
docker compose stop dashboard
docker compose cp respaldos/ARCHIVO.dump postgres:/tmp/restaurar.dump
docker compose exec postgres pg_restore -U facturador -d facturador --clean --if-exists --single-transaction /tmp/restaurar.dump
docker compose start dashboard
```

Las copias incluyen datos de clientes y los XML firmados, pero **no** el `.env` ni el `.p12`: guárdalos aparte.

### Conectar tu agente

El facturador es un servidor MCP local. El agente lo usa con este comando, igual en Mac, Linux y Windows y desde cualquier carpeta:

```
docker exec -i facturador facturador mcp
```

El contenedor tiene que estar arriba (`make arriba`). Si el agente no encuentra `docker`, pon la ruta completa (`which docker`; en Windows, `where.exe docker`).

**Claude Code**: el repo trae `.mcp.json`. Abre `claude` en esta carpeta y aprueba el servidor `facturador`. Aquí también tienes la skill `/inicializar-facturador`.

**Claude Desktop**: en *Settings → Developer → Edit Config*:

```json
{
  "mcpServers": {
    "facturador": {
      "command": "docker",
      "args": ["exec", "-i", "facturador", "facturador", "mcp"]
    }
  }
}
```

**Codex (OpenAI, CLI o extensión del IDE)**:

```bash
codex mcp add facturador -- docker exec -i facturador facturador mcp
```

**Gemini CLI**: en `~/.gemini/settings.json`, o en `.gemini/settings.json` de esta carpeta, agrega el mismo bloque `mcpServers` de Claude Desktop.

**opencode**:

```bash
opencode mcp add facturador -- docker exec -i facturador facturador mcp
```

**Cursor, VS Code (Copilot), Windsurf y otros**: agrega un servidor MCP de tipo *stdio* con ese mismo comando y argumentos.

Reinicia el agente después de configurarlo. El servidor le entrega sus instrucciones (en español): al empezar llama a `resumen` y te cuenta lo pendiente, y nunca emite sin tu confirmación.

> **¿Y las apps de ChatGPT, Gemini o claude.ai en la web o el celular?** Esas solo se conectan a servidores MCP remotos (por HTTPS con autenticación). Hoy el facturador corre en tu computadora, así que funciona con los agentes de escritorio y de terminal. Exponerlo por HTTP está en los pendientes.

### Lo que puedes pedirle

- «Configura mi empresa: RUC …, razón social …, dirección matriz …, RIMPE emprendedor, ambiente de pruebas, firma ai2u.»
- «Agrega al cliente con RUC 1790…001, correo pagos@andina.com.» La razón social y la dirección se toman del SRI; si el RUC no está activo o el nombre no coincide, te avisa.
- «¿Qué dice el SRI del RUC 1790…001?» (estado, régimen, contabilidad, retención y establecimientos).
- «Crea el servicio Soporte mensual a 450 dólares más IVA.»
- «Factúrale a Andina el soporte de noviembre y 12 horas de desarrollo a 35.» → te muestra el borrador → «Sí, emítela».
- «Hazle una nota de crédito a la factura 001-002-000000015 por devolución de las 12 horas de desarrollo.» → te muestra el borrador → «Sí, emítela». Sin indicar líneas, la nota es por el total de la factura.
- «Recuérdame facturarle a Andina el soporte el día 1 de cada mes.»
- «¿Qué tengo pendiente?», «¿Cuánto facturé en octubre?», «Reenvía la factura 001-001-000000012 a contabilidad@andina.com».

El agente nunca emite sin tu confirmación explícita: `emitir_factura` y `emitir_nota_credito` exigen `confirmado=true` y sus instrucciones le piden mostrarte el borrador antes.

## Conectarse al SRI paso a paso

El SRI no certifica software: valida cada comprobante al recibirlo. Estos son los pasos para pasar de cero a la primera factura real.

### 1. Trámites (una sola vez)

1. **Firma electrónica `.p12`** del representante legal, como miembro de empresa, en **archivo** (no token). Entidades acreditadas: Security Data, Uanataca, ANF, Banco Central, entre otras. Guarda la contraseña y la fecha de vencimiento.
2. **SRI en línea** (srienlinea.sri.gob.ec) con el usuario del RUC de la empresa → *Facturación electrónica → Producción → Autorización → Solicitud de emisión → Siguiente* (acepta el acuerdo de uso de medios electrónicos si lo pide) para **solicitar el ambiente de producción**. Si ya lo tienes (por ejemplo, porque ya facturas con otro sistema), el SRI responde «Ya tiene una solicitud de autorización aprobada en ambiente de producción». La autorización es del RUC, no del programa: cada empresa la solicita con su propio usuario.

   Paso a paso, tal como se ve en el portal:

   1. Inicia sesión en srienlinea.sri.gob.ec con el RUC que va a facturar. Arriba a la derecha aparecen el RUC y el nombre: confirma que es el correcto.
   2. Menú de la izquierda → **FACTURACIÓN ELECTRÓNICA** → **Producción** → **Autorización**.
   3. Si en lugar de eso aparece la pantalla **«Cambiar clave»**, el SRI te obliga a actualizar una clave antigua antes de seguir: escribe la clave actual y una nueva (mínimo 10 caracteres, con mayúscula, minúscula, número y carácter especial), pulsa **Guardar** y vuelve al punto 2.
   4. En *Solicitud de autorizaciones*, clic en **Solicitud de emisión** → **Siguiente**. Si pide aceptar el acuerdo de uso de medios electrónicos, léelo y acéptalo.
   5. Lee la respuesta en la misma pantalla:
      - «Ya tiene una solicitud de autorización aprobada en ambiente de producción»: ya estás habilitado. Aunque aparezca bajo «no pudo ser procesada», no es un error.
      - Se genera una solicitud nueva: descárgala (*Descargar solicitud*) y espera a que la aprueben antes de emitir.

   **El ambiente de pruebas no es indispensable:** puedes ir directo a producción y emitir tu primera factura real. Si prefieres ensayar antes sin valor tributario, solicita *Pruebas* por el mismo camino y sigue el paso 4.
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
docker exec facturador facturador firma-info --ref ai2u
```

En el chat: «Configura la firma del emisor como ai2u». El nombre (`ai2u`) es lo único que se guarda en la base; el archivo y la clave solo viven en `.env` (o, más adelante, en un gestor de secretos).

### 3. Primera factura en producción (`cel.sri.gob.ec`)

1. En el chat: «Pasa el emisor a producción» (`ambiente = 2`). El emisor se crea en pruebas por omisión, así que este paso es necesario antes de la primera factura real.
2. Emite una primera factura real de monto pequeño (por ejemplo a ti mismo, con tu cédula) y verifícala en el portal del SRI con la clave de acceso.
3. El agente te dirá si quedó **autorizada**, **devuelta** (error de estructura o datos: explica el mensaje y la corrige) o **en proceso** (se reintenta sola).
4. Configura el correo saliente (`SMTP_*` en `.env`) para que cada factura autorizada llegue sola al cliente con el PDF y el XML.

### 4. Opcional: ensayar antes en el ambiente de pruebas (`celcer.sri.gob.ec`)

Solo si quieres probar sin valor tributario antes del paso 3. Requiere haber solicitado *Pruebas* en SRI en línea.

1. Emisor con `ambiente = 1` (es el valor por omisión).
2. Pide una factura pequeña a un cliente real o a consumidor final y emítela.
3. El agente te dirá si quedó **autorizada**, **devuelta** (error de estructura o datos: explica el mensaje y la corrige) o **en proceso** (se reintenta sola).
4. Revisa el RIDE desde el dashboard. Las facturas de pruebas llevan la marca «PRUEBAS SIN VALOR».
5. Repite con casos distintos: cliente con RUC, con cédula, consumidor final, IVA 0 %, descuento y crédito con plazo.
6. Cuando termines, solicita *Producción* en SRI en línea y vuelve al paso 3. La numeración de producción empieza en 1, aparte de la de pruebas.

Una factura autorizada ya no se puede editar (lo impide la base de datos). Si hay que corregirla, se anula en SRI en línea y se registra con «marca la factura … como anulada».

## Dashboard

`make arriba` y abre `http://localhost:8080`: resumen del mes (facturado, IVA, autorizadas, por resolver), lo pendiente, los últimos 6 meses, facturas con su RIDE y XML, clientes, productos y recordatorios. Es de solo lectura.

Si lo expones fuera de tu máquina (`HTTP_ADDR` distinto de localhost), define `DASHBOARD_CLAVE`; sin ella el servidor no arranca.

## Pruebas

```bash
make test
```

- El XML de la factura se valida contra el XSD oficial v1.1.0 (`internal/sri/testdata/xsd`). El de la nota de crédito se revisa por orden de elementos y, si copias su XSD oficial a esa carpeta, también contra el esquema.
- La firma XAdES-BES se verifica con `xmlsec1` (independiente del código) y se comprueba que una alteración la invalida. Requiere `brew install libxmlsec1`.
- Las pruebas de integración corren contra Postgres y un SRI simulado: emisión, devolución y corrección, SRI caído con reintento, numeración concurrente sin huecos ni duplicados, inmutabilidad, tope de consumidor final, notas de crédito (total, parcial, saldo y devolución), consulta de RUC, recordatorios y el MCP de punta a punta. La consulta de RUC usa un catastro falso: las pruebas no salen a internet.

## Pendiente de confirmar

- **Tope de consumidor final**: configurado en USD 50 (`CONSUMIDOR_FINAL_TOPE`). Confírmalo con el contador.
- **Tarifas de IVA**: la tabla está en `internal/sri/catalogos.go` (15 % general, código 4).
- **RIMPE negocio popular**: la leyenda viene de la ficha técnica 2.34; el XSD publicado solo acepta la de emprendedor.
- **Chat desde apps web o móvil (claude.ai, ChatGPT, Gemini)**: necesita el MCP por HTTP con autenticación. Hoy funciona con agentes de escritorio y terminal (Claude Code y Desktop, Codex, Gemini CLI, opencode, Cursor…).
- **Nota de crédito sin probar contra el SRI real**: el XML sigue el esquema NotaCredito v1.1.0 y pasa las pruebas con el SRI simulado y la verificación de firma, pero todavía no se envió una al SRI. Antes de la primera en producción, emite una en el ambiente de pruebas (o valida contra el XSD oficial copiándolo a `internal/sri/testdata/xsd/NotaCredito_V1.1.0.xsd`).
- **Consulta de RUC**: usa el servicio público de la página del SRI, que no es una API oficial. Si deja de responder, los clientes se crean con los datos que dé el usuario.
- Fases siguientes: retenciones, validar facturas de proveedores, nota de débito, resumen para el ATS e integración con Kallary. Detalle y cómo sumarlas en [docs/integraciones-sri.md](docs/integraciones-sri.md).

## Licencia

[Apache 2.0](LICENSE). Puedes usarlo, modificarlo y distribuirlo, también con fines comerciales, siempre que conserves el aviso de autoría del archivo [NOTICE](NOTICE).

Facturador es un proyecto desarrollado por [AI-2U](https://ai-2u.com).
