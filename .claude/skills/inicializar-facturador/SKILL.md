---
name: inicializar-facturador
description: Pone en marcha el facturador desde cero o retoma la puesta en marcha donde quedó - requisitos, Postgres, .env, firma .p12, conexión con Claude, empresa emisora, autorización del SRI (directo a producción o primero en pruebas) y primera factura. Úsala cuando pidan inicializar, instalar, configurar o poner en marcha el facturador, conectar con el SRI, configurar la firma, "qué me falta para facturar" o "en qué paso voy".
---

# Inicializar el facturador

Guías a la persona por la puesta en marcha, un paso a la vez. La fuente de verdad del estado es el comando `make verificar`: lo corres al empezar, después de cada paso y al terminar. No supongas en qué paso va; míralo.

## Reglas

- **La contraseña de la firma nunca pasa por el chat.** La persona la escribe en `.env` (`FIRMA_<REF>_CLAVE=`). No le pidas que te la diga, no leas `.env` completo (si necesitas revisarlo, filtra las líneas con `CLAVE`) y no la muestres en comandos.
- **Nada de secretos al repo:** `.env`, `secrets/` y los `.p12` están en `.gitignore`. Si vas a hacer un commit, confirma con `git status` que no aparecen.
- **No inventes datos tributarios.** RUC, razón social, dirección, régimen y obligado a llevar contabilidad los da la persona (o salen de su RUC). Si falta uno, pregúntalo.
- **No emitas sin confirmación.** Muestra el borrador y espera un «sí» explícito antes de `emitir_factura`.
- **Cada borrador va con su enlace.** Cuando `crear_factura` o `editar_factura` dejen una factura en borrador, además del resumen (cliente, líneas, subtotal, IVA y total) da el enlace `dashboard` que devuelve la herramienta (`<PUBLIC_URL>/facturas/<id>`) y el del PDF (`ride_pdf`) para que la persona la vea antes de confirmar. Antes de darlo, comprueba que el dashboard esté corriendo (`curl -s -o /dev/null -w '%{http_code}' <enlace>`); si no responde, levántalo con `make arriba` (ver el paso 7 si el puerto está ocupado).
- **Los trámites del SRI los hace la persona** en srienlinea.sri.gob.ec. Tú le dices qué hacer y esperas a que confirme.
- Explica en español, en frases cortas, sin jerga.
- **En Windows** cambia los comandos de esta guía: `make X` → `.\make X` (viene en el repo, no hay que instalar `make`). Los comandos `docker` son iguales. Para ver quién usa un puerto: `Get-NetTCPConnection -LocalPort 8080 -State Listen`. No hacen falta los `chmod`. Dale a la persona los comandos de su sistema, no los dos.

## 0. Ver dónde va

```bash
make verificar
```

Si falla porque Docker no está o no está corriendo, salta al paso 1. Si `verificar` dice que Postgres no responde, ve al paso 2. Retoma en el primer `✗` de la salida. Los `!` son avisos: menciónalos, pero no bloquean.

## 1. Requisitos

Comprueba, sin instalar nada sin permiso:

```bash
docker --version    # Docker Desktop corriendo
```

Si falta algo, di cómo instalarlo (Docker Desktop desde docker.com; en Windows también `winget install Docker.DockerDesktop`) y espera. Todo corre en Docker: Go 1.26 y `xmlsec1` solo hacen falta para cambiar el código y correr las pruebas.

## 2. Base de datos y `.env`

```bash
make arriba   # crea .env si falta y levanta Postgres (localhost:5434), dashboard, MCP y respaldos diarios
```

Los valores de `.env.example` sirven tal cual para local. No hace falta tocar `DATABASE_URL`.

## 3. Firma electrónica

1. La persona necesita su firma `.p12` en **archivo** (no token), emitida por una entidad acreditada (Security Data, Uanataca, ANF, Banco Central…). Para una sociedad, la del representante legal.
2. Que copie el `.p12` tal cual a la carpeta `secrets/` de la raíz del proyecto (créala con `mkdir -p secrets && chmod 700 secrets` si no existe). No hace falta renombrarlo.
3. Que escriba la contraseña en `.env`, en `FIRMA_AI2U_CLAVE=` (o `FIRMA_<NOMBRE>_CLAVE=` con el nombre que quiera darle a la firma). `FIRMA_<NOMBRE>_P12` puede quedar vacía: se usa el `.p12` que haya en `secrets/` y, si hay varios, el vigente que vence más tarde.
4. Comprueba:

   ```bash
   make arriba   # para que lea la clave nueva
   docker exec facturador facturador firma-info --ref ai2u
   ```

   Errores típicos: «no abre con la contraseña» (revisar la clave en `.env`, sin comillas ni espacios de más), «no hay ningún archivo .p12» (no está en `secrets/`), firma vencida.

Para probar sin firma real: `make firma-prueba` crea `secrets/firma-prueba.p12` (clave `prueba123`). El SRI no la acepta; sirve solo en local.

## 4. Conectar Claude con el facturador

- **Claude Code:** el repo trae `.mcp.json`, que usa el MCP dentro del contenedor `facturador`: tiene que estar arriba (`make arriba`) antes de abrir `claude`. Cada `make arriba` corta la conexión; se recupera con `/mcp` → reconectar. Si en esta sesión no tienes herramientas `mcp__facturador__*`, pide a la persona que salga (`/exit`), vuelva a abrir `claude` en esta carpeta y apruebe el servidor `facturador`. Después puede volver a pedir «inicializa el facturador» y retomas aquí.
- **Claude Desktop, Codex, Gemini CLI, opencode, Cursor u otro agente MCP:** la configuración está en el README (sección «Conectar tu agente»), con el mismo comando para todos. Esta skill es de Claude Code; en otros agentes la persona sigue el README a mano.

## 5. Autorización del SRI

El SRI autoriza al **RUC**, no al programa: cada persona o empresa hace su propia solicitud con su usuario de SRI en línea. Esto no se puede comprobar desde aquí: pregúntale si ya lo hizo y espera a que confirme.

**El ambiente de pruebas no es indispensable.** El facturador ya está probado; la persona puede ir directo a producción y emitir su primera factura real. Pregúntale qué prefiere:

- **Directo a producción** (lo normal): solicita solo producción y en el paso 6 configuras `ambiente: 2`.
- **Primero pruebas:** si quiere ensayar sin valor tributario (facturas con la marca «PRUEBAS SIN VALOR»). Después pasa a producción con el paso 9.

Si ya emite facturas electrónicas con otro sistema (por ejemplo el Facturador del SRI), ya tiene producción autorizada: no solicita nada, solo usa otro punto de emisión (paso 6).

Si la persona tiene Claude in Chrome y ya inició sesión en SRI en línea, puedes hacer la navegación y la solicitud tú, siguiendo estos mismos pasos. Las contraseñas y el cambio de clave siempre los hace ella.

Cómo solicitarlo, con el usuario y la clave del **RUC que va a emitir** (el de la empresa; si factura como persona natural, su propio RUC):

1. Entrar a srienlinea.sri.gob.ec e iniciar sesión. Arriba a la derecha aparece el RUC con el que entró: que confirme que es el de la empresa.
2. En el menú de la izquierda: **FACTURACIÓN ELECTRÓNICA → Producción → Autorización** (o **→ Pruebas → Autorización** si eligió ensayar primero). Se abre la página *Solicitud de autorizaciones*.
   - Si en su lugar aparece **«Cambiar clave»** (la dirección lleva `legado=true`), el SRI exige actualizar una clave antigua antes de dejar entrar al servicio. Eso lo hace la persona: clave actual, clave nueva (mínimo 10 caracteres, mayúscula, minúscula, número y carácter especial) y **Guardar**. Nunca escribas tú la contraseña. Después vuelve a entrar por el menú.
3. Clic en **Solicitud de emisión** → **Siguiente**. Si el SRI pide aceptar el acuerdo de uso de medios electrónicos, que lo lea y lo acepte.
4. El SRI responde en la misma pantalla:
   - Si dice «Ya tiene una solicitud de autorización aprobada en ambiente de …», ya está habilitado: sigue al paso 6. El SRI lo muestra bajo «La solicitud de autorización no pudo ser procesada…», pero no es un error.
   - Si se genera la solicitud, que la descargue (*Descargar solicitud*) y espere a que la aprueben antes de emitir.
   - Si el portal no le deja solicitar producción sin haber pasado por pruebas, que solicite pruebas, emita una factura de prueba (paso 7) y vuelva a pedir producción.
5. En la misma página hay una *Guía para contribuyentes* (PDF del SRI) por si necesita más detalle.

## 6. Configurar la empresa

Los datos salen del RUC. Lo más fácil: pide solo el RUC y usa la herramienta `consultar_ruc` del facturador; devuelve razón social, régimen, obligado a llevar contabilidad, agente de retención, contribuyente especial y los establecimientos con su dirección. Muéstraselos y que confirme. Si la consulta falla (es un servicio no oficial del SRI), se ven a mano en SRI en línea → **RUC → Consulta**: la persona escribe su RUC y pulsa *Consultar* (el número lo escribe ella, no tú). Aparecen razón social, tipo de contribuyente, **régimen**, **obligado a llevar contabilidad**, **agente de retención** y **contribuyente especial**. Con **Mostrar establecimientos** se ven la dirección y el nombre comercial de cada establecimiento: usa la dirección del `001` como `dir_matriz`, completa y tal como figura, en lugar de solo la ciudad.

Pide los datos que falten y llama a `configurar_emisor` (herramienta MCP del facturador) con:

- `ruc`, `razon_social` (tal como en el RUC), `nombre_comercial` (opcional), `dir_matriz`
- `regimen`: `general`, `rimpe_emprendedor` o `rimpe_negocio_popular`
- `obligado_contabilidad`; `contribuyente_especial` y `agente_retencion` solo si aplican
- `ambiente`: 2 (producción) si en el paso 5 solicitó producción; 1 (pruebas) si eligió ensayar primero
- `firma_ref`: el nombre de la firma (p. ej. `ai2u`)
- `email_notificaciones` (opcional, para avisos)

El punto de emisión por omisión es `001-001`. Pregunta si ya emite con otro sistema (lo más común es el Facturador del SRI, que suele usar `001-001`). Si es así, usa otro punto, por ejemplo `001-002`: los secuenciales no se comparten. Esto es frecuente que lo pregunten: usar este facturador **no** inhabilita el Facturador del SRI ni otro software. La autorización del SRI es del RUC, no del programa, y pueden convivir mientras cada uno tenga su propio punto de emisión.

Si hay dudas sobre régimen, IVA o contabilidad, recomienda confirmarlo con su contador antes de pasar a producción.

## 7. Primera factura

En producción es una factura real con valor tributario: que sea de monto pequeño y a un cliente real (por ejemplo la propia persona con su cédula). En pruebas no tiene valor.

1. Crea un cliente real (por ejemplo, la propia persona con su cédula) o usa consumidor final (tope de USD 50).
2. Crea un producto o usa una línea libre: «Servicio de prueba», 1 dólar.
3. `crear_factura` → muestra el borrador → con el «sí» explícito, `emitir_factura` con `confirmado: true`.

   Si le das el enlace del dashboard para ver el borrador, antes comprueba que esté corriendo (`make arriba`) y que el puerto sea suyo: `lsof -nP -iTCP:8080 -sTCP:LISTEN`. Es común que otro proyecto (por ejemplo un contenedor de Docker) ya use el 8080, y entonces la persona ve otra aplicación en esa URL. En ese caso no detengas lo ajeno: cambia `HTTP_ADDR` y `PUBLIC_URL` en `.env` a un puerto libre (por ejemplo 8081) y corre `make arriba` de nuevo. Los enlaces que devuelven las herramientas MCP siguen con el puerto viejo hasta reiniciar Claude Code.
4. Lee el resultado:
   - **autorizada:** listo. En producción, que la verifique en el portal del SRI con la clave de acceso. El RIDE se ve en el dashboard (`make arriba` → la URL de `PUBLIC_URL`, por omisión http://localhost:8080) y se descarga con `descargar_ride`.
   - **devuelta / no autorizada:** muestra el mensaje del SRI tal cual. Causas comunes: ambiente (pruebas o producción) no habilitado para el RUC, firma que no corresponde al representante legal, datos del emisor distintos a los del RUC. Si el mensaje apunta a un error del software (estructura del XML, firma inválida con una firma correcta), revisa `internal/sri` antes de reintentar.
   - **en proceso:** el worker reintenta solo; consulta con `consultar_factura` y `actualizar_sri: true`.
5. En pruebas, recomienda repetir con casos distintos: cliente con RUC, IVA 0 %, descuento, crédito con plazo.

## 8. Opcional

- **Correo:** `SMTP_HOST`, `SMTP_PORT`, `SMTP_USUARIO`, `SMTP_CLAVE`, `SMTP_REMITENTE` en `.env` para que cada factura autorizada llegue sola al cliente con el PDF y el XML.
- **Recordatorios:** «Recuérdame facturarle a … el día 1 de cada mes».

## 9. Pasar de pruebas a producción

Solo si empezó en pruebas, cuando la persona lo pida:

1. La persona solicita el **ambiente de producción** en SRI en línea: **Facturación electrónica → Producción → Autorización → Solicitud de emisión → Siguiente**, con el mismo RUC que usó en pruebas.
2. `configurar_emisor` con `ambiente: 2`. La numeración de producción empieza en 1, aparte de la de pruebas.
3. Primera factura real de monto pequeño; que la verifique en el portal del SRI con la clave de acceso.

## Al terminar

Corre `make verificar` y resume en dos o tres líneas qué quedó listo y qué falta. Si todo está en `✓`, dile qué puede pedirle al agente a partir de ahora (ver «Lo que puedes pedirle» en el README).
