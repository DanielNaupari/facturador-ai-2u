---
name: inicializar-facturador
description: Pone en marcha el facturador desde cero o retoma la puesta en marcha donde quedó - requisitos, Postgres, .env, firma .p12, conexión con Claude, empresa emisora, primera factura en el ambiente de pruebas del SRI y paso a producción. Úsala cuando pidan inicializar, instalar, configurar o poner en marcha el facturador, conectar con el SRI, configurar la firma, "qué me falta para facturar" o "en qué paso voy".
---

# Inicializar el facturador

Guías a la persona por la puesta en marcha, un paso a la vez. La fuente de verdad del estado es el comando `./bin/facturador verificar`: lo corres al empezar, después de cada paso y al terminar. No supongas en qué paso va; míralo.

## Reglas

- **La contraseña de la firma nunca pasa por el chat.** La persona la escribe en `.env` (`FIRMA_<REF>_CLAVE=`). No le pidas que te la diga, no leas `.env` completo (si necesitas revisarlo, filtra las líneas con `CLAVE`) y no la muestres en comandos.
- **Nada de secretos al repo:** `.env`, `secrets/` y los `.p12` están en `.gitignore`. Si vas a hacer un commit, confirma con `git status` que no aparecen.
- **No inventes datos tributarios.** RUC, razón social, dirección, régimen y obligado a llevar contabilidad los da la persona (o salen de su RUC). Si falta uno, pregúntalo.
- **No emitas sin confirmación.** Muestra el borrador y espera un «sí» explícito antes de `emitir_factura`.
- **Los trámites del SRI los hace la persona** en srienlinea.sri.gob.ec. Tú le dices qué hacer y esperas a que confirme.
- Explica en español, en frases cortas, sin jerga.

## 0. Ver dónde va

```bash
make build && ./bin/facturador verificar
```

Si `make build` falla por falta de Go, salta al paso 1. Si `verificar` dice que Postgres no responde, ve al paso 2. Retoma en el primer `✗` de la salida. Los `!` son avisos: menciónalos, pero no bloquean.

## 1. Requisitos

Comprueba, sin instalar nada sin permiso:

```bash
go version          # 1.26 o superior
docker --version    # Docker Desktop corriendo
```

Si falta algo, di cómo instalarlo (en macOS: `brew install go`, Docker Desktop desde docker.com) y espera. `xmlsec1` (`brew install libxmlsec1`) solo hace falta para correr las pruebas.

## 2. Base de datos y `.env`

```bash
[ -f .env ] || cp .env.example .env
make db       # Postgres en localhost:5434 (docker compose)
make build
```

Los valores de `.env.example` sirven tal cual para local. No hace falta tocar `DATABASE_URL`.

## 3. Firma electrónica

1. La persona necesita su firma `.p12` en **archivo** (no token), emitida por una entidad acreditada (Security Data, Uanataca, ANF, Banco Central…). Para una sociedad, la del representante legal.
2. Que copie el `.p12` tal cual a la carpeta `secrets/` de la raíz del proyecto (créala con `mkdir -p secrets && chmod 700 secrets` si no existe). No hace falta renombrarlo.
3. Que escriba la contraseña en `.env`, en `FIRMA_AI2U_CLAVE=` (o `FIRMA_<NOMBRE>_CLAVE=` con el nombre que quiera darle a la firma). `FIRMA_<NOMBRE>_P12` puede quedar vacía: se usa el `.p12` que haya en `secrets/` y, si hay varios, el vigente que vence más tarde.
4. Comprueba:

   ```bash
   ./bin/facturador firma-info --ref ai2u
   ```

   Errores típicos: «no abre con la contraseña» (revisar la clave en `.env`, sin comillas ni espacios de más), «no hay ningún archivo .p12» (no está en `secrets/`), firma vencida.

Para probar sin firma real: `make firma-prueba` crea `secrets/firma-prueba.p12` (clave `prueba123`). El SRI no la acepta; sirve solo en local.

## 4. Conectar Claude con el facturador

- **Claude Code:** el repo trae `.mcp.json`. Si en esta sesión no tienes herramientas `mcp__facturador__*`, pide a la persona que salga (`/exit`), vuelva a abrir `claude` en esta carpeta y apruebe el servidor `facturador`. Después puede volver a pedir «inicializa el facturador» y retomas aquí.
- **Claude Desktop, Codex, Gemini CLI, opencode, Cursor u otro agente MCP:** la configuración está en el README (sección «Conectar tu agente»), con rutas absolutas a `bin/facturador` y `.env`. Esta skill es de Claude Code; en otros agentes la persona sigue el README a mano.

## 5. Ambiente de pruebas en el SRI

La solicitud la hace la persona, con el usuario y la clave del **RUC que va a emitir** (el de la empresa; si factura como persona natural, su propio RUC). Esto no se puede comprobar desde aquí: pregúntale si ya lo hizo y, si no, guíala así:

1. Entrar a srienlinea.sri.gob.ec e iniciar sesión. Arriba a la derecha aparece el RUC con el que entró: que confirme que es el de la empresa.
2. En el menú de la izquierda: **Facturación electrónica → Pruebas → Autorización**. Se abre una página con fondo «Ambiente de pruebas» y el título *Solicitud de autorizaciones*.
3. Clic en **Solicitud de emisión** → **Siguiente**. Si el SRI pide aceptar el acuerdo de uso de medios electrónicos, que lo lea y lo acepte.
4. El SRI responde en la misma pantalla:
   - Si dice «Ya tiene una solicitud de autorización aprobada en ambiente de pruebas», ya está habilitado: sigue al paso 6.
   - Si se genera la solicitud, que la descargue (*Descargar solicitud*) y espere a que la aprueben antes de emitir.
5. En la misma página hay una *Guía para contribuyentes* (PDF del SRI) por si necesita más detalle.

Producción tiene el mismo camino: **Facturación electrónica → Producción → Autorización → Solicitud de emisión** (ver paso 9).

## 6. Configurar la empresa

Los datos salen del RUC. Si la persona no los sabe (es común no saber el régimen), se ven en SRI en línea → **RUC → Consulta**: la persona escribe su RUC y pulsa *Consultar* (el número lo escribe ella, no tú). Aparecen razón social, tipo de contribuyente, **régimen**, **obligado a llevar contabilidad**, **agente de retención** y **contribuyente especial**. Con **Mostrar establecimientos** se ven la dirección y el nombre comercial de cada establecimiento: usa la dirección del `001` como `dir_matriz`, completa y tal como figura, en lugar de solo la ciudad.

Pide los datos que falten y llama a `configurar_emisor` (herramienta MCP del facturador) con:

- `ruc`, `razon_social` (tal como en el RUC), `nombre_comercial` (opcional), `dir_matriz`
- `regimen`: `general`, `rimpe_emprendedor` o `rimpe_negocio_popular`
- `obligado_contabilidad`; `contribuyente_especial` y `agente_retencion` solo si aplican
- `ambiente`: 1 (pruebas)
- `firma_ref`: el nombre de la firma (p. ej. `ai2u`)
- `email_notificaciones` (opcional, para avisos)

El punto de emisión por omisión es `001-001`. Pregunta si ya emite con otro sistema (lo más común es el Facturador del SRI, que suele usar `001-001`). Si es así, usa otro punto, por ejemplo `001-002`: los secuenciales no se comparten. Esto es frecuente que lo pregunten: usar este facturador **no** inhabilita el Facturador del SRI ni otro software. La autorización del SRI es del RUC, no del programa, y pueden convivir mientras cada uno tenga su propio punto de emisión.

Si hay dudas sobre régimen, IVA o contabilidad, recomienda confirmarlo con su contador antes de pasar a producción.

## 7. Primera factura de prueba

1. Crea un cliente real (por ejemplo, la propia persona con su cédula) o usa consumidor final (tope de USD 50).
2. Crea un producto o usa una línea libre: «Servicio de prueba», 1 dólar.
3. `crear_factura` → muestra el borrador → con el «sí» explícito, `emitir_factura` con `confirmado: true`.

   Si le das el enlace del dashboard para ver el borrador, antes comprueba que esté corriendo (`./bin/facturador serve`, en segundo plano) y que el puerto sea suyo: `lsof -nP -iTCP:8080 -sTCP:LISTEN`. Es común que otro proyecto (por ejemplo un contenedor de Docker) ya use el 8080, y entonces la persona ve otra aplicación en esa URL. En ese caso no detengas lo ajeno: cambia `HTTP_ADDR` y `PUBLIC_URL` en `.env` a un puerto libre (por ejemplo 8081) y arranca `serve` de nuevo. Los enlaces que devuelven las herramientas MCP siguen con el puerto viejo hasta reiniciar Claude Code.
4. Lee el resultado:
   - **autorizada:** listo. El RIDE se ve en el dashboard (`./bin/facturador serve` → la URL de `PUBLIC_URL`, por omisión http://localhost:8080) y se descarga con `descargar_ride`.
   - **devuelta / no autorizada:** muestra el mensaje del SRI tal cual. Causas comunes: ambiente de pruebas no habilitado para el RUC, firma que no corresponde al representante legal, datos del emisor distintos a los del RUC. Si el mensaje apunta a un error del software (estructura del XML, firma inválida con una firma correcta), revisa `internal/sri` antes de reintentar.
   - **en proceso:** el worker reintenta solo; consulta con `consultar_factura` y `actualizar_sri: true`.
5. Recomienda repetir con casos distintos: cliente con RUC, IVA 0 %, descuento, crédito con plazo.

## 8. Opcional

- **Correo:** `SMTP_HOST`, `SMTP_PORT`, `SMTP_USUARIO`, `SMTP_CLAVE`, `SMTP_REMITENTE` en `.env` para que cada factura autorizada llegue sola al cliente con el PDF y el XML.
- **Recordatorios:** «Recuérdame facturarle a … el día 1 de cada mes».

## 9. Pasar a producción

Solo cuando la persona lo pida y las pruebas salieron bien:

1. La persona solicita el **ambiente de producción** en SRI en línea: **Facturación electrónica → Producción → Autorización → Solicitud de emisión → Siguiente**, con el mismo RUC que usó en pruebas.
2. `configurar_emisor` con `ambiente: 2`. La numeración de producción empieza en 1, aparte de la de pruebas.
3. Primera factura real de monto pequeño; que la verifique en el portal del SRI con la clave de acceso.

## Al terminar

Corre `./bin/facturador verificar` y resume en dos o tres líneas qué quedó listo y qué falta. Si todo está en `✓`, dile qué puede pedirle al agente a partir de ahora (ver «Lo que puedes pedirle» en el README).
