-- Comprobantes importados: los que el emisor hizo con otro sistema (por
-- ejemplo el Facturador del SRI) antes de usar este. Se guardan para tener
-- el historial y los totales completos. Puede faltarles el XML firmado: el
-- SRI solo lo entrega por clave de acceso para comprobantes recientes.

ALTER TABLE facturas ADD COLUMN origen text NOT NULL DEFAULT 'facturador'
    CHECK (origen IN ('facturador', 'importada'));

ALTER TABLE facturas DROP CONSTRAINT facturas_check;
ALTER TABLE facturas ADD CONSTRAINT facturas_emitida_completa CHECK (
    estado = 'borrador'
    OR (secuencial IS NOT NULL AND clave_acceso IS NOT NULL AND (xml_firmado IS NOT NULL OR origen = 'importada'))
);

-- Una importada solo puede estar autorizada o anulada: no entra a la cola del SRI.
ALTER TABLE facturas ADD CONSTRAINT facturas_importada_estado CHECK (
    origen = 'facturador' OR estado IN ('borrador', 'autorizada', 'anulada')
);
