-- Notas de crédito (comprobante 04). Viven en la misma tabla que las
-- facturas: comparten firma, cola de reintentos, correo, RIDE e
-- inmutabilidad. cod_doc distingue el tipo y doc_modificado_id apunta a la
-- factura que modifican.

ALTER TABLE facturas
    ADD COLUMN cod_doc char(2) NOT NULL DEFAULT '01' CHECK (cod_doc IN ('01', '04')),
    ADD COLUMN doc_modificado_id bigint REFERENCES facturas (id),
    ADD COLUMN motivo text NOT NULL DEFAULT '';

ALTER TABLE facturas ADD CONSTRAINT facturas_nota_credito_sustento
    CHECK ((cod_doc = '04') = (doc_modificado_id IS NOT NULL));

-- La numeración es por tipo de comprobante: la factura 001-001-000000001 y
-- la nota de crédito 001-001-000000001 pueden existir a la vez.
ALTER TABLE facturas DROP CONSTRAINT facturas_punto_emision_id_ambiente_secuencial_key;
ALTER TABLE facturas ADD CONSTRAINT facturas_numero_unico UNIQUE (punto_emision_id, ambiente, cod_doc, secuencial);

CREATE INDEX facturas_doc_modificado ON facturas (doc_modificado_id) WHERE doc_modificado_id IS NOT NULL;

CREATE OR REPLACE FUNCTION facturas_proteger() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        IF OLD.estado <> 'borrador' THEN
            RAISE EXCEPTION 'solo se pueden borrar comprobantes en borrador (el % está %)', OLD.id, OLD.estado;
        END IF;
        RETURN OLD;
    END IF;
    IF NEW.cod_doc IS DISTINCT FROM OLD.cod_doc OR NEW.doc_modificado_id IS DISTINCT FROM OLD.doc_modificado_id THEN
        RAISE EXCEPTION 'el tipo de comprobante y la factura que modifica no cambian (comprobante %)', OLD.id;
    END IF;
    IF OLD.estado IN ('autorizada', 'anulada') THEN
        IF NEW.estado NOT IN ('autorizada', 'anulada')
           OR (OLD.estado = 'anulada' AND NEW.estado <> 'anulada')
           OR NEW.secuencial IS DISTINCT FROM OLD.secuencial
           OR NEW.clave_acceso IS DISTINCT FROM OLD.clave_acceso
           OR NEW.xml_firmado IS DISTINCT FROM OLD.xml_firmado
           OR NEW.numero_autorizacion IS DISTINCT FROM OLD.numero_autorizacion
           OR NEW.fecha_autorizacion IS DISTINCT FROM OLD.fecha_autorizacion
           OR NEW.fecha_emision IS DISTINCT FROM OLD.fecha_emision
           OR NEW.cliente_id IS DISTINCT FROM OLD.cliente_id
           OR NEW.comprador_identificacion IS DISTINCT FROM OLD.comprador_identificacion
           OR NEW.comprador_razon_social IS DISTINCT FROM OLD.comprador_razon_social
           OR NEW.importe_total IS DISTINCT FROM OLD.importe_total
           OR NEW.subtotal IS DISTINCT FROM OLD.subtotal
           OR NEW.total_iva IS DISTINCT FROM OLD.total_iva
           OR NEW.motivo IS DISTINCT FROM OLD.motivo
           OR NEW.ambiente IS DISTINCT FROM OLD.ambiente THEN
            RAISE EXCEPTION 'el comprobante % está % y no se puede modificar', OLD.id, OLD.estado;
        END IF;
    END IF;
    NEW.actualizado_en := now();
    RETURN NEW;
END $$;
