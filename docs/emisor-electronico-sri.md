# Emisor electrónico ante el SRI

Qué hace falta para que una empresa (primero AI-2U) emita facturas electrónicas con software propio.

> El SRI no evalúa, homologa ni certifica el software. Valida cada comprobante al recibirlo. El emisor siempre es la empresa dueña del RUC, nunca el software.

## 1. Trámites de la empresa emisora (AI-2U)

Ninguno bloquea el desarrollo; hacen falta el día de probar contra el SRI.

1. **RUC en regla**
   - Activo, con la actividad económica correcta.
   - Establecimiento matriz registrado.
   - Sin obligaciones pendientes.
2. **Firma electrónica en archivo `.p12`**
   - De una entidad de certificación acreditada (Security Data, Uanataca, ANF, entre otras).
   - A nombre del representante legal, como persona jurídica (miembro de empresa).
   - En **archivo**, no en token: el servidor tiene que poder firmar.
   - Guardar la contraseña; anotar la fecha de vencimiento.
3. **SRI en línea** (con la clave del RUC de la empresa)
   - Facturación electrónica → aceptar el acuerdo de uso de medios electrónicos.
   - Habilitar el ambiente de **pruebas**; después, el de **producción**.
4. **Establecimiento y punto de emisión**
   - Por ejemplo `001-001`. En comprobantes electrónicos el código lo asigna el contribuyente.
   - Si la empresa ya emite con otro sistema, usar un punto de emisión distinto: los secuenciales no se comparten.
5. **Datos tributarios a confirmar con el contador**
   - Régimen: general o RIMPE (cambia las leyendas y si emite factura o nota de venta).
   - Obligado a llevar contabilidad: sí/no.
   - Contribuyente especial o agente de retención: número de resolución.
   - Tarifa de IVA de los servicios que vende (no darla por sentada).

## 2. Lo que exige el SRI a cada comprobante (esquema offline)

| Pieza | Qué es |
|---|---|
| XML | Esquema de factura del SRI (v1.1.0 o v2.1.0) |
| Clave de acceso | 49 dígitos con verificador módulo 11 |
| Firma | XAdES-BES con el `.p12`; la parte más delicada |
| Recepción | Web service `RecepcionComprobantesOffline` |
| Autorización | Web service `AutorizacionComprobantesOffline` |
| RIDE | PDF que se entrega al cliente |
| Envío | Correo al cliente con XML autorizado + RIDE |

Ambientes:

- Pruebas: `celcer.sri.gob.ec` (sin valor tributario).
- Producción: `cel.sri.gob.ec`.

## 3. Lo que tiene que hacer el software

- **Multi-emisor desde el día uno.** Por cada emisor:

  | Por emisor | Detalle |
  |---|---|
  | Identidad | RUC, razón social, régimen, obligaciones |
  | Firma | `.p12` y su clave en un gestor de secretos, nunca en la BD ni en el repo |
  | Numeración | Establecimientos, puntos de emisión, secuenciales |
  | Ambiente | Pruebas o producción, por separado |

- **Cliente:** tipo de identificación (RUC, cédula, pasaporte, consumidor final). El consumidor final tiene un tope de monto.
- **Producto:** código y tarifa de IVA (códigos de impuesto del SRI).
- **Formas de pago** con los códigos del SRI.
- **Secuencial con bloqueo en BD:** sin huecos ni duplicados.
- **Estados:** borrador → firmada → enviada → autorizada / devuelta / no autorizada.
- **Cola de reintentos:** el SRI se cae seguido; nunca perder un comprobante firmado.
- **Inmutabilidad:** una factura autorizada no se edita. Se corrige con nota de crédito (fase posterior) o se anula en el portal del SRI.
- **Auditoría:** quién emitió cada comprobante y con qué firma.

## 4. Orden sugerido

1. Modelo de emisor, cliente, factura, líneas y secuencial.
2. XML de factura + clave de acceso, validados contra el XSD del SRI.
3. Firma XAdES-BES (primero con un certificado de prueba).
4. Envío y autorización en el ambiente de pruebas.
5. RIDE en PDF y correo al cliente.
6. Cola de reintentos y consulta de autorización.
7. Paso a producción: primera factura real de monto pequeño.
8. Después: notas de crédito, retenciones, integración con Kallary.

## 5. Si se emite por terceros (clientes de Kallary)

Custodiar la firma electrónica de otra empresa exige:

- Un acuerdo escrito con cada emisor.
- Registro de quién emitió cada comprobante.
- Aislamiento de certificados por emisor.

## Pendientes de AI-2U

- [ ] Comprar la firma `.p12` del representante legal.
- [ ] Habilitar facturación electrónica (pruebas) en SRI en línea.
- [ ] Definir establecimiento y punto de emisión.
- [ ] Confirmar régimen, contabilidad y tarifa de IVA con el contador.

## Estado del software (diciembre 2026)

- Pasos 1 a 7 del orden sugerido completos: facturas autorizadas en pruebas y la primera en producción (16 de diciembre de 2026).
- Notas de crédito y consulta de RUC implementadas y probadas contra un SRI simulado.
- Lo que falta integrar y cómo hacerlo: [integraciones-sri.md](integraciones-sri.md).
