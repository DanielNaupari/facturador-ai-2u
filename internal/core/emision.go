package core

import (
	"context"
	"errors"
	"fmt"
	"html"
	"strings"
	"time"

	"facturador/internal/mail"
	"facturador/internal/ride"
	"facturador/internal/sri"

	"github.com/jackc/pgx/v5"
)

// EmitirFactura firma la factura, la envía al SRI y espera la autorización
// unos segundos. Si el SRI no responde, la factura queda firmada en la cola
// y el worker la reintenta: nunca se pierde un comprobante firmado.
func (a *App) EmitirFactura(ctx context.Context, emisorID, id int64) (*Factura, error) {
	if err := a.firmar(ctx, emisorID, id); err != nil {
		return nil, err
	}
	if err := a.procesarSRI(ctx, id, true); err != nil {
		a.Log.Warn("SRI sin respuesta; la factura queda en cola", "factura", id, "error", err)
	}
	return a.ObtenerFactura(ctx, emisorID, id)
}

// firmar asigna secuencial y clave de acceso, arma el XML y lo firma, todo
// en una transacción: si algo falla no se consume el secuencial.
func (a *App) firmar(ctx context.Context, emisorID, id int64) error {
	return a.enTx(ctx, func(tx pgx.Tx) error {
		f, err := scanFactura(tx.QueryRow(ctx, `SELECT `+facturaCols+facturaFrom+` WHERE f.id = $1 AND f.emisor_id = $2 FOR UPDATE OF f`, id, emisorID))
		if errors.Is(err, ErrNoEncontrado) {
			return fmt.Errorf("no existe la factura %d", id)
		}
		if err != nil {
			return err
		}
		switch f.Estado {
		case EstFirmada, EstEnviada:
			return nil // ya firmada: solo falta terminar el envío
		case EstAutorizada:
			return fmt.Errorf("la %s %s ya está autorizada", f.NombreDoc(), f.Numero)
		case EstAnulada:
			return fmt.Errorf("la %s %d está anulada", f.NombreDoc(), id)
		}
		if err := a.cargarLineas(ctx, tx, f); err != nil {
			return err
		}
		em, err := a.emisorPorID(ctx, tx, emisorID)
		if err != nil {
			return err
		}
		var pe PuntoEmision
		if err := tx.QueryRow(ctx, `SELECT id, establecimiento, punto_emision, dir_establecimiento FROM puntos_emision WHERE id = $1`,
			f.PuntoEmisionID).Scan(&pe.ID, &pe.Establecimiento, &pe.PuntoEmision, &pe.DirEstablecimiento); err != nil {
			return err
		}
		em.Punto = pe

		cert, err := a.Certificado(ctx, em)
		if err != nil {
			return fmt.Errorf("no se puede firmar: %w", err)
		}
		ahora := a.Ahora().In(a.Cfg.Zona)
		if err := cert.Vigente(ahora); err != nil {
			return err
		}

		// En la factura, los datos del comprador se toman del cliente al
		// momento de emitir. En la nota de crédito son los de la factura.
		comp := f.Comprador
		var sustento *Factura
		if f.EsNotaCredito() {
			if sustento, err = a.sustentoParaFirmar(ctx, tx, f, em); err != nil {
				return err
			}
		} else {
			cli, err := scanCliente(tx.QueryRow(ctx, `SELECT `+clienteCols+` FROM clientes WHERE id = $1`, f.ClienteID))
			if err != nil {
				return err
			}
			comp = sri.Comprador{TipoIdentificacion: cli.TipoIdentificacion, Identificacion: cli.Identificacion, RazonSocial: cli.RazonSocial, Direccion: cli.Direccion}
			if err := a.validarTope(comp, f.ImporteTotal); err != nil {
				return err
			}
		}

		// Secuencial: se reutiliza al corregir una devuelta, salvo que el SRI
		// diga que ya existe o que haya cambiado el ambiente.
		sec := f.Secuencial
		if sec == nil || f.Ambiente != em.Ambiente || sri.TieneMensaje(f.MensajesSRI, sri.MsgSecuencialRegistrado) {
			var n int64
			if err := tx.QueryRow(ctx, `INSERT INTO secuenciales (punto_emision_id, ambiente, cod_doc, ultimo)
				VALUES ($1, $2, $3, 1)
				ON CONFLICT (punto_emision_id, ambiente, cod_doc) DO UPDATE SET ultimo = secuenciales.ultimo + 1
				RETURNING ultimo`, pe.ID, em.Ambiente, f.CodDoc).Scan(&n); err != nil {
				return err
			}
			sec = &n
		}
		fecha := a.hoy()
		clave, err := sri.ClaveAcceso(fecha, f.CodDoc, em.RUC, em.Ambiente, pe.Establecimiento, pe.PuntoEmision, *sec, sri.CodigoNumerico())
		if err != nil {
			return err
		}
		info := append([]sri.CampoAdicional{}, f.InfoAdicional...)
		if f.CompradorEmail != "" && !tieneCampo(info, "email") {
			info = append([]sri.CampoAdicional{{Nombre: "Email", Valor: recortar(f.CompradorEmail, 300)}}, info...)
		}
		var detalles []sri.Detalle
		for _, l := range f.Lineas {
			detalles = append(detalles, sri.Detalle{CodigoPrincipal: l.Codigo, Descripcion: l.Descripcion, Cantidad: l.Cantidad,
				PrecioUnitario: l.PrecioUnitario, Descuento: l.Descuento, IVACodigoPorcentaje: l.IVACodigoPorcentaje})
		}
		tot, err := sri.Calcular(detalles)
		if err != nil {
			return err
		}
		var comprobante string
		if sustento != nil {
			if err := a.validarSaldo(ctx, tx, sustento, f.ID, tot.ImporteTotal); err != nil {
				return err
			}
			nc := sri.NotaCredito{
				Emisor:           a.datosSRIEmisor(em),
				Comprador:        comp,
				FechaEmision:     fecha,
				Secuencial:       *sec,
				ClaveAcceso:      clave,
				NumDocModificado: sustento.Numero,
				FechaDocSustento: *sustento.FechaEmision,
				Motivo:           f.Motivo,
				Detalles:         detalles,
				InfoAdicional:    info,
			}
			comprobante, err = nc.XML()
		} else {
			doc := sri.Factura{
				Emisor:        a.datosSRIEmisor(em),
				Comprador:     comp,
				FechaEmision:  fecha,
				Secuencial:    *sec,
				ClaveAcceso:   clave,
				FormaPago:     f.FormaPago,
				PlazoDias:     f.PlazoDias,
				InfoAdicional: info,
				Detalles:      detalles,
			}
			comprobante, err = doc.XML()
		}
		if err != nil {
			return err
		}
		firmado, err := cert.Firmar(comprobante, ahora)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE facturas SET estado = 'firmada', ambiente = $2, secuencial = $3, clave_acceso = $4,
			fecha_emision = $5, xml_firmado = $6, firma_serial = $7, comprador_tipo_id = $8, comprador_identificacion = $9,
			comprador_razon_social = $10, comprador_direccion = $11, subtotal = $12, total_descuento = $13, total_iva = $14,
			importe_total = $15, emitido_por = $16, emitida_en = now(), mensajes_sri = '[]', intentos = 0,
			proximo_intento = now() + interval '2 minutes'
			WHERE id = $1`, id, em.Ambiente, *sec, clave, fecha, firmado, cert.Cert.SerialNumber.String(),
			comp.TipoIdentificacion, comp.Identificacion, comp.RazonSocial, comp.Direccion,
			tot.TotalSinImpuestos, tot.TotalDescuento, tot.TotalIVA, tot.ImporteTotal, actor(ctx)); err != nil {
			return err
		}
		return a.auditar(ctx, tx, emisorID, "firmar", entidad(f.CodDoc), id, map[string]any{
			"numero": numero(pe.Establecimiento, pe.PuntoEmision, sec), "clave_acceso": clave, "ambiente": em.Ambiente,
			"certificado_serial": cert.Cert.SerialNumber.String(), "certificado_titular": cert.Cert.Subject.CommonName,
		})
	})
}

// procesarSRI avanza una factura firmada o enviada. Con esperar, consulta la
// autorización varias veces antes de dejarla para el worker.
func (a *App) procesarSRI(ctx context.Context, id int64, esperar bool) error {
	for paso := 0; paso < 8; paso++ {
		var estado string
		var amb, intentos, emisorID int
		var clave, xmlFirmado *string
		if err := a.DB.QueryRow(ctx, `SELECT estado, ambiente, clave_acceso, xml_firmado, intentos, emisor_id FROM facturas WHERE id = $1`, id).
			Scan(&estado, &amb, &clave, &xmlFirmado, &intentos, &emisorID); err != nil {
			return err
		}
		cli := a.SRI(amb)
		switch estado {
		case EstFirmada:
			r, err := cli.Recepcion(ctx, *xmlFirmado)
			if err != nil {
				return a.reprogramar(ctx, id, intentos, err)
			}
			if r.Estado == sri.EstadoRecibida || sri.TieneMensaje(r.Mensajes, sri.MsgClaveRegistrada) || sri.TieneMensaje(r.Mensajes, sri.MsgClaveEnProcesamiento) {
				if _, err := a.DB.Exec(ctx, `UPDATE facturas SET estado = 'enviada', mensajes_sri = $2, proximo_intento = now() + interval '2 minutes'
					WHERE id = $1 AND estado = 'firmada'`, id, nn(r.Mensajes)); err != nil {
					return err
				}
				continue
			}
			return a.rechazar(ctx, id, int64(emisorID), EstDevuelta, r.Mensajes)
		case EstEnviada:
			r, err := cli.Autorizacion(ctx, *clave)
			if err != nil {
				return a.reprogramar(ctx, id, intentos, err)
			}
			switch r.Estado {
			case sri.EstadoAutorizado:
				fecha := r.FechaAutorizacion
				if fecha.IsZero() {
					fecha = a.Ahora()
				}
				num := r.NumeroAutorizacion
				if num == "" {
					num = *clave
				}
				if _, err := a.DB.Exec(ctx, `UPDATE facturas SET estado = 'autorizada', numero_autorizacion = $2, fecha_autorizacion = $3,
					mensajes_sri = $4, proximo_intento = NULL WHERE id = $1 AND estado = 'enviada'`, id, num, fecha, nn(r.Mensajes)); err != nil {
					return err
				}
				if err := a.auditar(ctx, a.DB, int64(emisorID), "autorizar", "comprobante", id, map[string]any{"numero_autorizacion": num}); err != nil {
					return err
				}
				if a.Correo != nil {
					if err := a.EnviarCorreoFactura(ctx, int64(emisorID), id, ""); err != nil {
						a.Log.Warn("no se pudo enviar el correo", "factura", id, "error", err)
					}
				}
				return nil
			case sri.EstadoNoAutorizado:
				return a.rechazar(ctx, id, int64(emisorID), EstNoAutorizada, r.Mensajes)
			}
			// EN PROCESO o todavía sin respuesta.
			if !esperar || paso >= 7 {
				_, err := a.DB.Exec(ctx, `UPDATE facturas SET intentos = intentos + 1, proximo_intento = now() + interval '1 minute'
					WHERE id = $1 AND estado = 'enviada'`, id)
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(a.PausaAutorizacion):
			}
		default:
			return nil
		}
	}
	return nil
}

func nn[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func (a *App) reprogramar(ctx context.Context, id int64, intentos int, causa error) error {
	espera := time.Minute << min(intentos, 6) // 1, 2, 4 ... 64 min
	msg := []sri.Mensaje{{Identificador: "RED", Mensaje: causa.Error(), Tipo: "REINTENTO"}}
	if _, err := a.DB.Exec(ctx, `UPDATE facturas SET intentos = intentos + 1, proximo_intento = now() + $2::interval, mensajes_sri = $3
		WHERE id = $1 AND estado IN ('firmada', 'enviada')`, id, fmt.Sprintf("%d seconds", int(espera.Seconds())), msg); err != nil {
		return err
	}
	if intentos+1 == 6 {
		var emisorID int64
		if err := a.DB.QueryRow(ctx, `SELECT emisor_id FROM facturas WHERE id = $1`, id).Scan(&emisorID); err == nil {
			a.avisar(ctx, a.DB, emisorID, "sri_sin_respuesta", //nolint:errcheck
				fmt.Sprintf("El SRI no responde desde hace varios intentos para el comprobante %d. Sigue en cola: %s", id, causa), &id, nil)
		}
	}
	return causa
}

func (a *App) rechazar(ctx context.Context, id, emisorID int64, estado string, ms []sri.Mensaje) error {
	var num, codDoc string
	err := a.enTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `UPDATE facturas f SET estado = $2, mensajes_sri = $3, proximo_intento = NULL
			FROM puntos_emision p WHERE f.id = $1 AND p.id = f.punto_emision_id
			RETURNING p.establecimiento || '-' || p.punto_emision || '-' || lpad(f.secuencial::text, 9, '0'), f.cod_doc`, id, estado, nn(ms)).Scan(&num, &codDoc); err != nil {
			return err
		}
		var partes []string
		for _, m := range ms {
			partes = append(partes, m.String())
		}
		texto := fmt.Sprintf("El SRI %s la %s %s: %s. Pídele al agente que la corrija y la vuelva a emitir.",
			map[string]string{EstDevuelta: "devolvió", EstNoAutorizada: "no autorizó"}[estado], NombreDoc(codDoc), num, strings.Join(partes, "; "))
		if err := a.avisar(ctx, tx, emisorID, estado, texto, &id, nil); err != nil {
			return err
		}
		return a.auditar(ctx, tx, emisorID, estado, entidad(codDoc), id, ms)
	})
	if err != nil {
		return err
	}
	nombre := NombreDoc(codDoc)
	a.notificarEmisor(ctx, emisorID, mayuscula(nombre)+" "+num+" rechazada por el SRI", "La "+nombre+" "+num+" quedó "+estado+". Revisa los mensajes en el dashboard o pídele al agente que la corrija.")
	return nil
}

// ConsultarAutorizacion vuelve a preguntar al SRI por una factura pendiente.
func (a *App) ConsultarAutorizacion(ctx context.Context, emisorID, id int64) (*Factura, error) {
	f, err := a.ObtenerFactura(ctx, emisorID, id)
	if err != nil {
		return nil, err
	}
	if f.Estado == EstFirmada || f.Estado == EstEnviada {
		if err := a.procesarSRI(ctx, id, true); err != nil {
			a.Log.Warn("SRI sin respuesta", "factura", id, "error", err)
		}
		return a.ObtenerFactura(ctx, emisorID, id)
	}
	return f, nil
}

// ProcesarCola reintenta las facturas firmadas o enviadas cuyo turno llegó.
func (a *App) ProcesarCola(ctx context.Context) (int, error) {
	rows, err := a.DB.Query(ctx, `UPDATE facturas SET proximo_intento = now() + interval '5 minutes'
		WHERE id IN (SELECT id FROM facturas WHERE estado IN ('firmada', 'enviada')
			AND (proximo_intento IS NULL OR proximo_intento <= now())
			ORDER BY proximo_intento NULLS FIRST LIMIT 20 FOR UPDATE SKIP LOCKED)
		RETURNING id`)
	if err != nil {
		return 0, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		if err := a.procesarSRI(ctx, id, false); err != nil {
			a.Log.Info("reintento sin éxito", "factura", id, "error", err)
		}
	}
	return len(ids), nil
}

// ProcesarCorreos reintenta los correos de facturas autorizadas.
func (a *App) ProcesarCorreos(ctx context.Context) error {
	if a.Correo == nil {
		return nil
	}
	rows, err := a.DB.Query(ctx, `SELECT id, emisor_id FROM facturas
		WHERE estado = 'autorizada' AND origen = 'facturador' AND correo_enviado_en IS NULL AND comprador_email <> '' AND correo_intentos < 5
		  AND actualizado_en < now() - (correo_intentos * interval '10 minutes')
		ORDER BY id LIMIT 10`)
	if err != nil {
		return err
	}
	type par struct{ id, em int64 }
	pend, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (par, error) {
		var p par
		return p, r.Scan(&p.id, &p.em)
	})
	if err != nil {
		return err
	}
	for _, p := range pend {
		if err := a.EnviarCorreoFactura(ctx, p.em, p.id, ""); err != nil {
			a.Log.Info("correo pendiente", "factura", p.id, "error", err)
		}
	}
	return nil
}

var ErrCorreoNoConfigurado = errors.New("el correo no está configurado (faltan SMTP_HOST y SMTP_REMITENTE)")

// EnviarCorreoFactura manda el RIDE y el XML autorizado. destino vacío usa
// los correos de la factura.
func (a *App) EnviarCorreoFactura(ctx context.Context, emisorID, id int64, destino string) error {
	if a.Correo == nil {
		return ErrCorreoNoConfigurado
	}
	f, err := a.ObtenerFactura(ctx, emisorID, id)
	if err != nil {
		return err
	}
	if f.Estado != EstAutorizada {
		return fmt.Errorf("la %s está %s; solo se envían comprobantes autorizados", f.NombreDoc(), f.Estado)
	}
	if destino == "" {
		destino = f.CompradorEmail
	}
	para, err := mail.ParseDestinatarios(destino)
	if err != nil {
		return err
	}
	if len(para) == 0 {
		return fmt.Errorf("la %s no tiene correo de destino; indica uno", f.NombreDoc())
	}
	em, err := a.emisorPorID(ctx, a.DB, emisorID)
	if err != nil {
		return err
	}
	pdf, err := a.rideDe(ctx, em, f)
	if err != nil {
		return err
	}
	xmlAut := sri.XMLAutorizado(*f.XMLFirmado, *f.NumeroAutorizacion, f.FechaAutorizacion.In(a.Cfg.Zona), f.Ambiente)
	nombre := em.NombreComercial
	if nombre == "" {
		nombre = em.RazonSocial
	}
	detalle := ""
	if f.EsNotaCredito() {
		detalle = fmt.Sprintf("<p>Modifica la factura %s. Motivo: %s</p>\n", f.DocModificado, html.EscapeString(f.Motivo))
	}
	cuerpo := fmt.Sprintf(`<p>Estimado(a) %s:</p>
<p>Adjuntamos su %s electrónica <b>%s</b> por <b>USD %s</b>, emitida por %s.</p>
%s<p>Número de autorización: %s</p>
<p>Puede verificarla en el portal del SRI con la clave de acceso.</p>
<p>Saludos,<br>%s</p>`,
		html.EscapeString(f.Comprador.RazonSocial), f.NombreDoc(), f.Numero, f.ImporteTotal.StringFixed(2), html.EscapeString(em.RazonSocial),
		detalle, html.EscapeString(*f.NumeroAutorizacion), html.EscapeString(nombre))
	if f.Ambiente == 1 {
		cuerpo = "<p><b>PRUEBA SIN VALOR TRIBUTARIO</b> (ambiente de pruebas del SRI).</p>" + cuerpo
	}
	base := NombreArchivo(f)
	errEnvio := a.Correo.Enviar(ctx, mail.Mensaje{
		Para:   para,
		Asunto: fmt.Sprintf("%s %s de %s", mayuscula(f.NombreDoc()), f.Numero, nombre),
		HTML:   cuerpo,
		Adjuntos: []mail.Adjunto{
			{Nombre: base + ".pdf", Tipo: "application/pdf", Datos: pdf},
			{Nombre: base + ".xml", Tipo: "application/xml", Datos: []byte(xmlAut)},
		},
	})
	if errEnvio != nil {
		a.DB.Exec(ctx, `UPDATE facturas SET correo_intentos = correo_intentos + 1, correo_error = $2 WHERE id = $1`, id, errEnvio.Error()) //nolint:errcheck
		return errEnvio
	}
	if _, err := a.DB.Exec(ctx, `UPDATE facturas SET correo_enviado_en = now(), correo_error = '' WHERE id = $1`, id); err != nil {
		return err
	}
	return a.auditar(ctx, a.DB, emisorID, "enviar_correo", entidad(f.CodDoc), id, map[string]any{"para": para})
}

// MarcarAnulada registra que la factura se anuló en el portal del SRI (o que
// se descarta una devuelta). No anula nada en el SRI.
func (a *App) MarcarAnulada(ctx context.Context, emisorID, id int64, motivo string) (*Factura, error) {
	motivo = sri.Limpiar(motivo)
	if motivo == "" {
		return nil, errors.New("indica el motivo de la anulación")
	}
	err := a.enTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE facturas SET estado = 'anulada', anulada_motivo = $3, proximo_intento = NULL
			WHERE id = $1 AND emisor_id = $2 AND estado IN ('autorizada', 'devuelta', 'no_autorizada')`, id, emisorID, motivo)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return fmt.Errorf("solo se marcan como anulados comprobantes autorizados, devueltos o no autorizados")
		}
		return a.auditar(ctx, tx, emisorID, "anular", "comprobante", id, map[string]any{"motivo": motivo})
	})
	if err != nil {
		return nil, err
	}
	return a.ObtenerFactura(ctx, emisorID, id)
}

// RIDE genera el PDF. En borradores y facturas no autorizadas lleva marca de agua.
func (a *App) RIDE(ctx context.Context, emisorID, id int64) ([]byte, *Factura, error) {
	f, err := a.ObtenerFactura(ctx, emisorID, id)
	if err != nil {
		return nil, nil, err
	}
	em, err := a.emisorPorID(ctx, a.DB, emisorID)
	if err != nil {
		return nil, nil, err
	}
	pdf, err := a.rideDe(ctx, em, f)
	return pdf, f, err
}

// XMLAutorizado devuelve el XML para el cliente (o el firmado si aún no se autoriza).
func (a *App) XMLAutorizado(ctx context.Context, emisorID, id int64) (string, *Factura, error) {
	f, err := a.ObtenerFactura(ctx, emisorID, id)
	if err != nil {
		return "", nil, err
	}
	if f.XMLFirmado == nil {
		if f.Origen == OrigenImportada {
			return "", f, fmt.Errorf("la %s %s se importó sin su XML; descárgalo de SRI en línea si lo necesitas", f.NombreDoc(), f.Numero)
		}
		return "", f, fmt.Errorf("la %s todavía no está firmada", f.NombreDoc())
	}
	if f.Estado == EstAutorizada || (f.Estado == EstAnulada && f.NumeroAutorizacion != nil) {
		return sri.XMLAutorizado(*f.XMLFirmado, *f.NumeroAutorizacion, f.FechaAutorizacion.In(a.Cfg.Zona), f.Ambiente), f, nil
	}
	return *f.XMLFirmado, f, nil
}

func (a *App) rideDe(ctx context.Context, em *Emisor, f *Factura) ([]byte, error) {
	var pe PuntoEmision
	if err := a.DB.QueryRow(ctx, `SELECT id, establecimiento, punto_emision, dir_establecimiento FROM puntos_emision WHERE id = $1`,
		f.PuntoEmisionID).Scan(&pe.ID, &pe.Establecimiento, &pe.PuntoEmision, &pe.DirEstablecimiento); err != nil {
		return nil, err
	}
	em.Punto = pe
	e := a.datosSRIEmisor(em)
	e.Ambiente = f.Ambiente
	d := ride.Datos{
		CodDoc:             f.CodDoc,
		DocModificado:      f.DocModificado,
		FechaDocModificado: f.FechaDocModificado,
		Motivo:             f.Motivo,
		Emisor:             e,
		Comprador:          f.Comprador,
		Email:              f.CompradorEmail,
		Numero:             f.Numero,
		TotalSinImpuestos:  f.Subtotal,
		TotalDescuento:     f.TotalDescuento,
		TotalIVA:           f.TotalIVA,
		ImporteTotal:       f.ImporteTotal,
		FormaPago:          f.FormaPago,
		PlazoDias:          f.PlazoDias,
		InfoAdicional:      f.InfoAdicional,
	}
	if d.Numero == "" {
		d.Numero = pe.Establecimiento + "-" + pe.PuntoEmision + "-PENDIENTE"
	}
	if f.ClaveAcceso != nil {
		d.ClaveAcceso = *f.ClaveAcceso
	}
	if f.NumeroAutorizacion != nil {
		d.NumeroAutorizacion = *f.NumeroAutorizacion
	}
	if f.FechaAutorizacion != nil {
		t := f.FechaAutorizacion.In(a.Cfg.Zona)
		d.FechaAutorizacion = &t
	}
	if f.FechaEmision != nil {
		d.FechaEmision = *f.FechaEmision
	} else {
		d.FechaEmision = a.hoy()
	}
	var dets []sri.Detalle
	for _, l := range f.Lineas {
		d.Lineas = append(d.Lineas, ride.Linea{Codigo: l.Codigo, Descripcion: l.Descripcion, Cantidad: l.Cantidad,
			PrecioUnitario: l.PrecioUnitario, Descuento: l.Descuento, Subtotal: l.Subtotal})
		dets = append(dets, sri.Detalle{Descripcion: l.Descripcion, Cantidad: l.Cantidad, PrecioUnitario: l.PrecioUnitario,
			Descuento: l.Descuento, IVACodigoPorcentaje: l.IVACodigoPorcentaje})
	}
	if tot, err := sri.Calcular(dets); err == nil {
		d.Grupos = tot.Grupos
	}
	switch {
	case f.Estado == EstBorrador:
		d.Marca = "BORRADOR SIN VALOR"
	case f.Estado == EstAnulada:
		d.Marca = "ANULADA"
	case f.Estado != EstAutorizada:
		d.Marca = "NO AUTORIZADA"
	case f.Ambiente == sri.AmbientePruebas:
		d.Marca = "PRUEBAS SIN VALOR"
	}
	return ride.Generar(d)
}

// notificarEmisor manda un correo al emisor, si tiene correo de avisos.
func (a *App) notificarEmisor(ctx context.Context, emisorID int64, asunto, texto string) {
	if a.Correo == nil {
		return
	}
	var dest string
	if err := a.DB.QueryRow(ctx, `SELECT email_notificaciones FROM emisores WHERE id = $1`, emisorID).Scan(&dest); err != nil || dest == "" {
		return
	}
	para, err := mail.ParseDestinatarios(dest)
	if err != nil || len(para) == 0 {
		return
	}
	cuerpo := "<p>" + html.EscapeString(texto) + "</p>"
	if a.Cfg.PublicURL != "" {
		cuerpo += `<p><a href="` + html.EscapeString(a.Cfg.PublicURL) + `">Abrir el dashboard</a></p>`
	}
	if err := a.Correo.Enviar(ctx, mail.Mensaje{Para: para, Asunto: asunto, HTML: cuerpo}); err != nil {
		a.Log.Warn("no se pudo notificar al emisor", "error", err)
	}
}

func tieneCampo(cs []sri.CampoAdicional, nombre string) bool {
	for _, c := range cs {
		if strings.EqualFold(c.Nombre, nombre) {
			return true
		}
	}
	return false
}

func recortar(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// sustentoParaFirmar bloquea la factura que modifica la nota de crédito y
// comprueba que siga autorizada y en el mismo ambiente.
func (a *App) sustentoParaFirmar(ctx context.Context, tx pgx.Tx, nc *Factura, em *Emisor) (*Factura, error) {
	if nc.DocModificadoID == nil {
		return nil, fmt.Errorf("la nota de crédito %d no indica la factura que modifica", nc.ID)
	}
	fac, err := scanFactura(tx.QueryRow(ctx, `SELECT `+facturaCols+facturaFrom+` WHERE f.id = $1 FOR UPDATE OF f`, *nc.DocModificadoID))
	if err != nil {
		return nil, err
	}
	switch {
	case fac.Estado != EstAutorizada:
		return nil, fmt.Errorf("la factura %s está %s: la nota de crédito solo se emite sobre una factura autorizada", etiquetaNumero(fac), fac.Estado)
	case fac.Ambiente != em.Ambiente:
		return nil, fmt.Errorf("la factura %s es de otro ambiente que el emisor", fac.Numero)
	case fac.FechaEmision == nil:
		return nil, fmt.Errorf("la factura %s no tiene fecha de emisión", fac.Numero)
	}
	return fac, nil
}

// entidad es el nombre que va en la auditoría.
func entidad(codDoc string) string {
	if codDoc == sri.CodDocNotaCredito {
		return "nota_credito"
	}
	return "factura"
}

// NombreArchivo es la base del nombre de los archivos del comprobante:
// factura-001-001-000000001 o nota-credito-001-001-000000001.
func NombreArchivo(f *Factura) string {
	pre := "factura-"
	if f.EsNotaCredito() {
		pre = "nota-credito-"
	}
	if f.Numero == "" {
		return pre + fmt.Sprintf("borrador-%d", f.ID)
	}
	return pre + f.Numero
}

func mayuscula(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}
