package core

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"facturador/internal/mail"
	"facturador/internal/sri"

	"github.com/jackc/pgx/v5"
)

type PuntoEmision struct {
	ID                 int64  `json:"id"`
	Establecimiento    string `json:"establecimiento"`
	PuntoEmision       string `json:"punto_emision"`
	DirEstablecimiento string `json:"dir_establecimiento"`
}

type Emisor struct {
	ID                    int64        `json:"id"`
	RUC                   string       `json:"ruc"`
	RazonSocial           string       `json:"razon_social"`
	NombreComercial       string       `json:"nombre_comercial,omitempty"`
	DirMatriz             string       `json:"dir_matriz"`
	ObligadoContabilidad  bool         `json:"obligado_contabilidad"`
	ContribuyenteEspecial string       `json:"contribuyente_especial,omitempty"`
	AgenteRetencion       string       `json:"agente_retencion,omitempty"`
	Regimen               string       `json:"regimen"`
	Ambiente              int          `json:"ambiente"`
	FirmaRef              string       `json:"firma_ref,omitempty"`
	EmailNotificaciones   string       `json:"email_notificaciones,omitempty"`
	Telefono              string       `json:"telefono,omitempty"`
	Punto                 PuntoEmision `json:"punto_emision"`
}

func (e *Emisor) NombreAmbiente() string {
	if e.Ambiente == sri.AmbienteProduccion {
		return "producción"
	}
	return "pruebas"
}

// EmisorInput crea o actualiza un emisor. Solo se cambian los campos que vienen.
type EmisorInput struct {
	RUC                   string  `json:"ruc" jsonschema:"RUC de la empresa emisora (13 dígitos)"`
	RazonSocial           *string `json:"razon_social,omitempty" jsonschema:"razón social tal como está en el RUC"`
	NombreComercial       *string `json:"nombre_comercial,omitempty"`
	DirMatriz             *string `json:"dir_matriz,omitempty" jsonschema:"dirección de la matriz"`
	ObligadoContabilidad  *bool   `json:"obligado_contabilidad,omitempty"`
	ContribuyenteEspecial *string `json:"contribuyente_especial,omitempty" jsonschema:"número de resolución si es contribuyente especial; vacío si no"`
	AgenteRetencion       *string `json:"agente_retencion,omitempty" jsonschema:"número de resolución si es agente de retención; vacío si no"`
	Regimen               *string `json:"regimen,omitempty" jsonschema:"general | rimpe_emprendedor | rimpe_negocio_popular"`
	Ambiente              *int    `json:"ambiente,omitempty" jsonschema:"1 = pruebas, 2 = producción"`
	FirmaRef              *string `json:"firma_ref,omitempty" jsonschema:"nombre de la firma en el entorno: se leen FIRMA_<NOMBRE>_P12 y FIRMA_<NOMBRE>_CLAVE"`
	EmailNotificaciones   *string `json:"email_notificaciones,omitempty" jsonschema:"correo donde avisar recordatorios y problemas con el SRI"`
	Telefono              *string `json:"telefono,omitempty"`
	Establecimiento       *string `json:"establecimiento,omitempty" jsonschema:"código de establecimiento, p. ej. 001"`
	PuntoEmision          *string `json:"punto_emision,omitempty" jsonschema:"código de punto de emisión, p. ej. 001"`
	DirEstablecimiento    *string `json:"dir_establecimiento,omitempty" jsonschema:"dirección del establecimiento"`
}

var tresDigitos = regexp.MustCompile(`^[0-9]{3}$`)

const emisorCols = `e.id, e.ruc, e.razon_social, e.nombre_comercial, e.dir_matriz, e.obligado_contabilidad,
	e.contribuyente_especial, e.agente_retencion, e.regimen, e.ambiente, e.firma_ref, e.email_notificaciones, e.telefono,
	p.id, p.establecimiento, p.punto_emision, p.dir_establecimiento`

const emisorFrom = ` FROM emisores e JOIN puntos_emision p ON p.emisor_id = e.id AND p.predeterminado `

func scanEmisor(r pgx.Row) (*Emisor, error) {
	var e Emisor
	err := r.Scan(&e.ID, &e.RUC, &e.RazonSocial, &e.NombreComercial, &e.DirMatriz, &e.ObligadoContabilidad,
		&e.ContribuyenteEspecial, &e.AgenteRetencion, &e.Regimen, &e.Ambiente, &e.FirmaRef, &e.EmailNotificaciones, &e.Telefono,
		&e.Punto.ID, &e.Punto.Establecimiento, &e.Punto.PuntoEmision, &e.Punto.DirEstablecimiento)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoEncontrado
	}
	return &e, err
}

func (a *App) emisorPorID(ctx context.Context, q dbtx, id int64) (*Emisor, error) {
	return scanEmisor(q.QueryRow(ctx, `SELECT `+emisorCols+emisorFrom+` WHERE e.id = $1`, id))
}

func (a *App) ListarEmisores(ctx context.Context) ([]Emisor, error) {
	rows, err := a.DB.Query(ctx, `SELECT `+emisorCols+emisorFrom+` ORDER BY e.razon_social`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Emisor
	for rows.Next() {
		e, err := scanEmisor(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

// ResolverEmisor elige el emisor: el RUC indicado, el predeterminado de la
// configuración o el único que exista.
func (a *App) ResolverEmisor(ctx context.Context, ruc string) (*Emisor, error) {
	ruc = strings.TrimSpace(ruc)
	if ruc == "" {
		ruc = a.Cfg.EmisorPredeterminado
	}
	if ruc != "" {
		e, err := scanEmisor(a.DB.QueryRow(ctx, `SELECT `+emisorCols+emisorFrom+` WHERE e.ruc = $1`, ruc))
		if errors.Is(err, ErrNoEncontrado) {
			return nil, fmt.Errorf("no hay un emisor con RUC %s; créalo con configurar_emisor", ruc)
		}
		return e, err
	}
	es, err := a.ListarEmisores(ctx)
	if err != nil {
		return nil, err
	}
	switch len(es) {
	case 0:
		return nil, errors.New("todavía no hay un emisor configurado; usa configurar_emisor con el RUC, la razón social y la dirección matriz")
	case 1:
		return &es[0], nil
	}
	var rucs []string
	for _, e := range es {
		rucs = append(rucs, e.RUC+" ("+e.RazonSocial+")")
	}
	return nil, fmt.Errorf("hay varios emisores; indica emisor_ruc: %s", strings.Join(rucs, ", "))
}

func (a *App) ConfigurarEmisor(ctx context.Context, in EmisorInput) (*Emisor, error) {
	in.RUC = strings.TrimSpace(in.RUC)
	if adv, err := sri.ValidarIdentificacion(sri.IDRUC, in.RUC); err != nil {
		return nil, err
	} else if adv != "" {
		a.Log.Warn("RUC del emisor", "advertencia", adv)
	}
	if in.Regimen != nil && sri.Regimenes[*in.Regimen] == "" {
		return nil, fmt.Errorf("régimen %q inválido: usa general, rimpe_emprendedor o rimpe_negocio_popular", *in.Regimen)
	}
	if in.Ambiente != nil && *in.Ambiente != 1 && *in.Ambiente != 2 {
		return nil, errors.New("ambiente inválido: 1 = pruebas, 2 = producción")
	}
	if in.EmailNotificaciones != nil && *in.EmailNotificaciones != "" {
		if _, err := mail.ParseDestinatarios(*in.EmailNotificaciones); err != nil {
			return nil, err
		}
	}
	for _, c := range []*string{in.Establecimiento, in.PuntoEmision} {
		if c != nil && !tresDigitos.MatchString(*c) {
			return nil, fmt.Errorf("los códigos de establecimiento y punto de emisión tienen 3 dígitos (%q)", *c)
		}
	}
	limpiar := func(p *string) *string {
		if p == nil {
			return nil
		}
		return ptr(sri.Limpiar(*p))
	}

	var id int64
	err := a.enTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT id FROM emisores WHERE ruc = $1 FOR UPDATE`, in.RUC).Scan(&id)
		nuevo := errors.Is(err, pgx.ErrNoRows)
		if err != nil && !nuevo {
			return err
		}
		if nuevo {
			if in.RazonSocial == nil || sri.Limpiar(*in.RazonSocial) == "" || in.DirMatriz == nil || sri.Limpiar(*in.DirMatriz) == "" {
				return errors.New("para crear el emisor hacen falta razon_social y dir_matriz")
			}
			if err := tx.QueryRow(ctx, `INSERT INTO emisores (ruc, razon_social, dir_matriz) VALUES ($1, $2, $3) RETURNING id`,
				in.RUC, sri.Limpiar(*in.RazonSocial), sri.Limpiar(*in.DirMatriz)).Scan(&id); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE emisores SET
			razon_social = COALESCE($2, razon_social),
			nombre_comercial = COALESCE($3, nombre_comercial),
			dir_matriz = COALESCE($4, dir_matriz),
			obligado_contabilidad = COALESCE($5, obligado_contabilidad),
			contribuyente_especial = COALESCE($6, contribuyente_especial),
			agente_retencion = COALESCE($7, agente_retencion),
			regimen = COALESCE($8, regimen),
			ambiente = COALESCE($9, ambiente),
			firma_ref = COALESCE($10, firma_ref),
			email_notificaciones = COALESCE($11, email_notificaciones),
			telefono = COALESCE($12, telefono),
			actualizado_en = now()
			WHERE id = $1`, id,
			limpiar(in.RazonSocial), limpiar(in.NombreComercial), limpiar(in.DirMatriz), in.ObligadoContabilidad,
			limpiar(in.ContribuyenteEspecial), limpiar(in.AgenteRetencion), in.Regimen, in.Ambiente,
			limpiar(in.FirmaRef), limpiar(in.EmailNotificaciones), limpiar(in.Telefono))
		if err != nil {
			return err
		}

		// Punto de emisión predeterminado.
		var tienePunto bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM puntos_emision WHERE emisor_id = $1 AND predeterminado)`, id).Scan(&tienePunto); err != nil {
			return err
		}
		if !tienePunto || in.Establecimiento != nil || in.PuntoEmision != nil {
			var estab, pto string
			if tienePunto {
				if err := tx.QueryRow(ctx, `SELECT establecimiento, punto_emision FROM puntos_emision WHERE emisor_id = $1 AND predeterminado`, id).Scan(&estab, &pto); err != nil {
					return err
				}
			} else {
				estab, pto = "001", "001"
			}
			if in.Establecimiento != nil {
				estab = *in.Establecimiento
			}
			if in.PuntoEmision != nil {
				pto = *in.PuntoEmision
			}
			if _, err := tx.Exec(ctx, `UPDATE puntos_emision SET predeterminado = false WHERE emisor_id = $1`, id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO puntos_emision (emisor_id, establecimiento, punto_emision, predeterminado)
				VALUES ($1, $2, $3, true)
				ON CONFLICT (emisor_id, establecimiento, punto_emision) DO UPDATE SET predeterminado = true`, id, estab, pto); err != nil {
				return err
			}
		}
		if in.DirEstablecimiento != nil {
			if _, err := tx.Exec(ctx, `UPDATE puntos_emision SET dir_establecimiento = $2 WHERE emisor_id = $1 AND predeterminado`,
				id, sri.Limpiar(*in.DirEstablecimiento)); err != nil {
				return err
			}
		}
		accion := "actualizar"
		if nuevo {
			accion = "crear"
		}
		return a.auditar(ctx, tx, id, accion, "emisor", id, in)
	})
	if err != nil {
		return nil, err
	}
	return a.emisorPorID(ctx, a.DB, id)
}

// Certificado abre la firma del emisor.
func (a *App) Certificado(ctx context.Context, e *Emisor) (*sri.Certificado, error) {
	p12, clave, err := a.Secrets.Firma(ctx, e.FirmaRef)
	if err != nil {
		return nil, err
	}
	return sri.CargarP12(p12, clave)
}

func (a *App) datosSRIEmisor(e *Emisor) sri.Emisor {
	return sri.Emisor{
		Ambiente:              e.Ambiente,
		RUC:                   e.RUC,
		RazonSocial:           e.RazonSocial,
		NombreComercial:       e.NombreComercial,
		DirMatriz:             e.DirMatriz,
		DirEstablecimiento:    e.Punto.DirEstablecimiento,
		Estab:                 e.Punto.Establecimiento,
		PtoEmi:                e.Punto.PuntoEmision,
		ContribuyenteEspecial: e.ContribuyenteEspecial,
		ObligadoContabilidad:  e.ObligadoContabilidad,
		AgenteRetencion:       e.AgenteRetencion,
		Regimen:               e.Regimen,
	}
}
