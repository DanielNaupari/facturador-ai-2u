-- Esquema inicial del facturador.

CREATE TABLE emisores (
    id                     bigserial PRIMARY KEY,
    ruc                    varchar(13) NOT NULL UNIQUE CHECK (ruc ~ '^[0-9]{10}001$'),
    razon_social           text NOT NULL,
    nombre_comercial       text NOT NULL DEFAULT '',
    dir_matriz             text NOT NULL,
    obligado_contabilidad  boolean NOT NULL DEFAULT false,
    contribuyente_especial text NOT NULL DEFAULT '',
    agente_retencion       text NOT NULL DEFAULT '',
    regimen                text NOT NULL DEFAULT 'general'
                           CHECK (regimen IN ('general', 'rimpe_emprendedor', 'rimpe_negocio_popular')),
    ambiente               smallint NOT NULL DEFAULT 1 CHECK (ambiente IN (1, 2)),
    -- Nombre de la firma en el gestor de secretos; nunca la firma ni su clave.
    firma_ref              text NOT NULL DEFAULT '',
    email_notificaciones   text NOT NULL DEFAULT '',
    telefono               text NOT NULL DEFAULT '',
    creado_en              timestamptz NOT NULL DEFAULT now(),
    actualizado_en         timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE puntos_emision (
    id                  bigserial PRIMARY KEY,
    emisor_id           bigint NOT NULL REFERENCES emisores (id),
    establecimiento     char(3) NOT NULL CHECK (establecimiento ~ '^[0-9]{3}$'),
    punto_emision       char(3) NOT NULL CHECK (punto_emision ~ '^[0-9]{3}$'),
    dir_establecimiento text NOT NULL DEFAULT '',
    predeterminado      boolean NOT NULL DEFAULT false,
    UNIQUE (emisor_id, establecimiento, punto_emision)
);
CREATE UNIQUE INDEX puntos_emision_un_predeterminado ON puntos_emision (emisor_id) WHERE predeterminado;

-- Un contador por punto de emisión, ambiente y tipo de documento. Se
-- incrementa dentro de la misma transacción que firma el comprobante: el
-- bloqueo de fila evita duplicados y el rollback evita huecos.
CREATE TABLE secuenciales (
    punto_emision_id bigint NOT NULL REFERENCES puntos_emision (id),
    ambiente         smallint NOT NULL CHECK (ambiente IN (1, 2)),
    cod_doc          char(2) NOT NULL,
    ultimo           bigint NOT NULL CHECK (ultimo BETWEEN 0 AND 999999999),
    PRIMARY KEY (punto_emision_id, ambiente, cod_doc)
);

CREATE TABLE clientes (
    id                  bigserial PRIMARY KEY,
    emisor_id           bigint NOT NULL REFERENCES emisores (id),
    tipo_identificacion char(2) NOT NULL CHECK (tipo_identificacion IN ('04', '05', '06', '07', '08')),
    identificacion      varchar(20) NOT NULL,
    razon_social        text NOT NULL,
    email               text NOT NULL DEFAULT '',
    telefono            text NOT NULL DEFAULT '',
    direccion           text NOT NULL DEFAULT '',
    notas               text NOT NULL DEFAULT '',
    creado_en           timestamptz NOT NULL DEFAULT now(),
    actualizado_en      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (emisor_id, identificacion)
);
CREATE INDEX clientes_busqueda ON clientes (emisor_id, lower(razon_social));

CREATE TABLE productos (
    id                    bigserial PRIMARY KEY,
    emisor_id             bigint NOT NULL REFERENCES emisores (id),
    codigo                varchar(25) NOT NULL,
    descripcion           text NOT NULL,
    precio_unitario       numeric(18, 6) NOT NULL CHECK (precio_unitario >= 0),
    iva_codigo_porcentaje varchar(4) NOT NULL DEFAULT '4',
    activo                boolean NOT NULL DEFAULT true,
    creado_en             timestamptz NOT NULL DEFAULT now(),
    actualizado_en        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (emisor_id, codigo)
);

CREATE TABLE recordatorios (
    id                bigserial PRIMARY KEY,
    emisor_id         bigint NOT NULL REFERENCES emisores (id),
    cliente_id        bigint NOT NULL REFERENCES clientes (id),
    nombre            text NOT NULL,
    dia_mes           smallint NOT NULL CHECK (dia_mes BETWEEN 1 AND 31),
    -- avisar: solo avisa; borrador: crea la factura en borrador; emitir: la emite.
    accion            text NOT NULL DEFAULT 'borrador' CHECK (accion IN ('avisar', 'borrador', 'emitir')),
    lineas            jsonb NOT NULL DEFAULT '[]',
    forma_pago        char(2) NOT NULL DEFAULT '20',
    plazo_dias        int NOT NULL DEFAULT 0,
    activo            boolean NOT NULL DEFAULT true,
    proxima_fecha     date NOT NULL,
    ultima_ejecucion  timestamptz,
    ultima_factura_id bigint,
    creado_en         timestamptz NOT NULL DEFAULT now(),
    actualizado_en    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX recordatorios_pendientes ON recordatorios (proxima_fecha) WHERE activo;

CREATE TABLE facturas (
    id                       bigserial PRIMARY KEY,
    emisor_id                bigint NOT NULL REFERENCES emisores (id),
    punto_emision_id         bigint NOT NULL REFERENCES puntos_emision (id),
    cliente_id               bigint NOT NULL REFERENCES clientes (id),
    ambiente                 smallint NOT NULL CHECK (ambiente IN (1, 2)),
    estado                   text NOT NULL DEFAULT 'borrador'
                             CHECK (estado IN ('borrador', 'firmada', 'enviada', 'autorizada',
                                               'devuelta', 'no_autorizada', 'anulada')),
    secuencial               bigint,
    clave_acceso             char(49) UNIQUE,
    -- NULL en borrador: se fija al emitir.
    fecha_emision            date,
    comprador_tipo_id        char(2) NOT NULL,
    comprador_identificacion varchar(20) NOT NULL,
    comprador_razon_social   text NOT NULL,
    comprador_direccion      text NOT NULL DEFAULT '',
    comprador_email          text NOT NULL DEFAULT '',
    forma_pago               char(2) NOT NULL DEFAULT '20',
    plazo_dias               int NOT NULL DEFAULT 0,
    subtotal                 numeric(14, 2) NOT NULL DEFAULT 0,
    total_descuento          numeric(14, 2) NOT NULL DEFAULT 0,
    total_iva                numeric(14, 2) NOT NULL DEFAULT 0,
    importe_total            numeric(14, 2) NOT NULL DEFAULT 0,
    info_adicional           jsonb NOT NULL DEFAULT '[]',
    observaciones            text NOT NULL DEFAULT '',
    xml_firmado              text,
    firma_serial             text,
    numero_autorizacion      text,
    fecha_autorizacion       timestamptz,
    mensajes_sri             jsonb NOT NULL DEFAULT '[]',
    intentos                 int NOT NULL DEFAULT 0,
    proximo_intento          timestamptz,
    correo_enviado_en        timestamptz,
    correo_intentos          int NOT NULL DEFAULT 0,
    correo_error             text NOT NULL DEFAULT '',
    recordatorio_id          bigint REFERENCES recordatorios (id) ON DELETE SET NULL,
    creado_por               text NOT NULL DEFAULT '',
    emitido_por              text NOT NULL DEFAULT '',
    emitida_en               timestamptz,
    anulada_motivo           text NOT NULL DEFAULT '',
    creado_en                timestamptz NOT NULL DEFAULT now(),
    actualizado_en           timestamptz NOT NULL DEFAULT now(),
    UNIQUE (punto_emision_id, ambiente, secuencial),
    CHECK (estado = 'borrador' OR (secuencial IS NOT NULL AND clave_acceso IS NOT NULL AND xml_firmado IS NOT NULL))
);
CREATE INDEX facturas_emisor_fecha ON facturas (emisor_id, fecha_emision DESC);
CREATE INDEX facturas_cola ON facturas (proximo_intento) WHERE estado IN ('firmada', 'enviada');
CREATE INDEX facturas_correo ON facturas (id) WHERE estado = 'autorizada' AND correo_enviado_en IS NULL;

ALTER TABLE recordatorios ADD FOREIGN KEY (ultima_factura_id) REFERENCES facturas (id) ON DELETE SET NULL;

CREATE TABLE factura_lineas (
    id                    bigserial PRIMARY KEY,
    factura_id            bigint NOT NULL REFERENCES facturas (id) ON DELETE CASCADE,
    orden                 int NOT NULL,
    producto_id           bigint REFERENCES productos (id),
    codigo                varchar(25) NOT NULL DEFAULT '',
    descripcion           text NOT NULL,
    cantidad              numeric(18, 6) NOT NULL CHECK (cantidad > 0),
    precio_unitario       numeric(18, 6) NOT NULL CHECK (precio_unitario >= 0),
    descuento             numeric(14, 2) NOT NULL DEFAULT 0 CHECK (descuento >= 0),
    iva_codigo_porcentaje varchar(4) NOT NULL,
    iva_tarifa            numeric(5, 2) NOT NULL,
    subtotal              numeric(14, 2) NOT NULL,
    iva_valor             numeric(14, 2) NOT NULL,
    UNIQUE (factura_id, orden)
);

-- Avisos para el usuario: lo que el agente cuenta al empezar la conversación
-- y lo que se ve en el dashboard.
CREATE TABLE avisos (
    id              bigserial PRIMARY KEY,
    emisor_id       bigint NOT NULL REFERENCES emisores (id),
    tipo            text NOT NULL,
    mensaje         text NOT NULL,
    factura_id      bigint REFERENCES facturas (id) ON DELETE CASCADE,
    recordatorio_id bigint REFERENCES recordatorios (id) ON DELETE CASCADE,
    leido_en        timestamptz,
    creado_en       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX avisos_pendientes ON avisos (emisor_id, creado_en DESC) WHERE leido_en IS NULL;

CREATE TABLE auditoria (
    id         bigserial PRIMARY KEY,
    emisor_id  bigint REFERENCES emisores (id),
    actor      text NOT NULL,
    accion     text NOT NULL,
    entidad    text NOT NULL,
    entidad_id bigint,
    detalle    jsonb NOT NULL DEFAULT '{}',
    creado_en  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX auditoria_entidad ON auditoria (entidad, entidad_id);

-- Inmutabilidad: una factura autorizada solo puede pasar a anulada y
-- registrar el envío del correo. Nada más cambia.
CREATE FUNCTION facturas_proteger() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        IF OLD.estado <> 'borrador' THEN
            RAISE EXCEPTION 'solo se pueden borrar facturas en borrador (la % está %)', OLD.id, OLD.estado;
        END IF;
        RETURN OLD;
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
           OR NEW.ambiente IS DISTINCT FROM OLD.ambiente THEN
            RAISE EXCEPTION 'la factura % está % y no se puede modificar', OLD.id, OLD.estado;
        END IF;
    END IF;
    NEW.actualizado_en := now();
    RETURN NEW;
END $$;

CREATE TRIGGER facturas_proteger
    BEFORE UPDATE OR DELETE ON facturas
    FOR EACH ROW EXECUTE FUNCTION facturas_proteger();

-- Las líneas solo cambian mientras la factura se puede corregir.
CREATE FUNCTION factura_lineas_proteger() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    est text;
BEGIN
    SELECT estado INTO est FROM facturas WHERE id = COALESCE(NEW.factura_id, OLD.factura_id);
    IF est IS NOT NULL AND est NOT IN ('borrador', 'devuelta', 'no_autorizada') THEN
        RAISE EXCEPTION 'las líneas de una factura % no se pueden modificar', est;
    END IF;
    IF TG_OP = 'DELETE' THEN
        RETURN OLD;
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER factura_lineas_proteger
    BEFORE INSERT OR UPDATE OR DELETE ON factura_lineas
    FOR EACH ROW EXECUTE FUNCTION factura_lineas_proteger();
