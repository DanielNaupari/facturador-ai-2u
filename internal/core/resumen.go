package core

import (
	"context"
	"time"

	"facturador/internal/sri"

	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

type Aviso struct {
	ID             int64     `json:"id"`
	Tipo           string    `json:"tipo"`
	Mensaje        string    `json:"mensaje"`
	FacturaID      *int64    `json:"factura_id,omitempty"`
	RecordatorioID *int64    `json:"recordatorio_id,omitempty"`
	CreadoEn       time.Time `json:"creado_en"`
}

type MesTotal struct {
	Mes      string          `json:"mes"`
	Etiqueta string          `json:"etiqueta"`
	Total    decimal.Decimal `json:"total"`
	Facturas int             `json:"facturas"`
}

type EstadoFirma struct {
	Configurada bool                 `json:"configurada"`
	Error       string               `json:"error,omitempty"`
	Info        *sri.InfoCertificado `json:"certificado,omitempty"`
}

type Resumen struct {
	Emisor   string `json:"emisor"`
	RUC      string `json:"ruc"`
	Ambiente string `json:"ambiente"`
	Mes      string `json:"mes"`
	// Facturado e IVA del mes son netos: facturas menos notas de crédito.
	FacturadoMes          decimal.Decimal  `json:"facturado_mes"`
	IVAMes                decimal.Decimal  `json:"iva_mes"`
	FacturasMes           int              `json:"facturas_autorizadas_mes"`
	NotasCreditoMes       decimal.Decimal  `json:"notas_credito_mes"`
	CantNotasCreditoMes   int              `json:"notas_credito_autorizadas_mes"`
	PendientesSRI         []FacturaResumen `json:"pendientes_sri"`
	ConProblemas          []FacturaResumen `json:"con_problemas"`
	Borradores            []FacturaResumen `json:"borradores"`
	ProximosRecordatorios []Recordatorio   `json:"proximos_recordatorios"`
	Avisos                []Aviso          `json:"avisos"`
	UltimosMeses          []MesTotal       `json:"ultimos_meses"`
	Firma                 EstadoFirma      `json:"firma"`
	CorreoConfigurado     bool             `json:"correo_configurado"`
}

// Resumen junta lo que el usuario necesita saber de un vistazo.
func (a *App) Resumen(ctx context.Context, em *Emisor) (*Resumen, error) {
	hoy := a.hoy()
	ini := time.Date(hoy.Year(), hoy.Month(), 1, 0, 0, 0, 0, time.UTC)
	r := &Resumen{
		Emisor: em.RazonSocial, RUC: em.RUC, Ambiente: em.NombreAmbiente(), Mes: NombreMes(hoy),
		CorreoConfigurado: a.Correo != nil,
	}
	if err := a.DB.QueryRow(ctx, `SELECT
			COALESCE(sum(CASE WHEN cod_doc = '04' THEN -importe_total ELSE importe_total END), 0),
			COALESCE(sum(CASE WHEN cod_doc = '04' THEN -total_iva ELSE total_iva END), 0),
			count(*) FILTER (WHERE cod_doc = '01'),
			COALESCE(sum(importe_total) FILTER (WHERE cod_doc = '04'), 0),
			count(*) FILTER (WHERE cod_doc = '04')
		FROM facturas WHERE emisor_id = $1 AND ambiente = $2 AND estado = 'autorizada' AND fecha_emision >= $3`,
		em.ID, em.Ambiente, ini).Scan(&r.FacturadoMes, &r.IVAMes, &r.FacturasMes, &r.NotasCreditoMes, &r.CantNotasCreditoMes); err != nil {
		return nil, err
	}
	var err error
	if r.PendientesSRI, err = a.facturasEn(ctx, em.ID, "firmada", "enviada"); err != nil {
		return nil, err
	}
	if r.ConProblemas, err = a.facturasEn(ctx, em.ID, "devuelta", "no_autorizada"); err != nil {
		return nil, err
	}
	if r.Borradores, err = a.facturasEn(ctx, em.ID, "borrador"); err != nil {
		return nil, err
	}
	recs, err := a.ListarRecordatorios(ctx, em.ID, true)
	if err != nil {
		return nil, err
	}
	r.ProximosRecordatorios = []Recordatorio{}
	for _, x := range recs {
		if !x.ProximaFecha.After(hoy.AddDate(0, 0, 15)) {
			r.ProximosRecordatorios = append(r.ProximosRecordatorios, x)
		}
	}
	if r.Avisos, err = a.ListarAvisos(ctx, em.ID, true, 20); err != nil {
		return nil, err
	}
	if r.UltimosMeses, err = a.UltimosMeses(ctx, em, 6); err != nil {
		return nil, err
	}
	r.Firma = a.EstadoFirma(ctx, em)
	return r, nil
}

func (a *App) EstadoFirma(ctx context.Context, em *Emisor) EstadoFirma {
	if em.FirmaRef == "" {
		return EstadoFirma{Error: "sin firma configurada (firma_ref)"}
	}
	c, err := a.Certificado(ctx, em)
	if err != nil {
		return EstadoFirma{Configurada: true, Error: err.Error()}
	}
	info := c.Info(a.Ahora())
	e := EstadoFirma{Configurada: true, Info: &info}
	if err := c.Vigente(a.Ahora()); err != nil {
		e.Error = err.Error()
	}
	return e
}

func (a *App) facturasEn(ctx context.Context, emisorID int64, estados ...string) ([]FacturaResumen, error) {
	var out []FacturaResumen
	for _, e := range estados {
		fs, err := a.ListarFacturas(ctx, emisorID, FiltroFacturas{Estado: e, Limite: 20})
		if err != nil {
			return nil, err
		}
		out = append(out, fs...)
	}
	if out == nil {
		out = []FacturaResumen{}
	}
	return out, nil
}

func (a *App) UltimosMeses(ctx context.Context, em *Emisor, n int) ([]MesTotal, error) {
	hoy := a.hoy()
	ini := time.Date(hoy.Year(), hoy.Month()-time.Month(n-1), 1, 0, 0, 0, 0, time.UTC)
	rows, err := a.DB.Query(ctx, `SELECT to_char(fecha_emision, 'YYYY-MM'),
			sum(CASE WHEN cod_doc = '04' THEN -importe_total ELSE importe_total END), count(*) FILTER (WHERE cod_doc = '01')
		FROM facturas WHERE emisor_id = $1 AND ambiente = $2 AND estado = 'autorizada' AND fecha_emision >= $3
		GROUP BY 1`, em.ID, em.Ambiente, ini)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	por := map[string]MesTotal{}
	for rows.Next() {
		var m MesTotal
		if err := rows.Scan(&m.Mes, &m.Total, &m.Facturas); err != nil {
			return nil, err
		}
		por[m.Mes] = m
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []MesTotal
	for i := 0; i < n; i++ {
		t := ini.AddDate(0, i, 0)
		k := t.Format("2006-01")
		m := por[k]
		m.Mes = k
		m.Etiqueta = mesesES[t.Month()-1][:3]
		out = append(out, m)
	}
	return out, nil
}

func (a *App) ListarAvisos(ctx context.Context, emisorID int64, soloPendientes bool, limite int) ([]Aviso, error) {
	rows, err := a.DB.Query(ctx, `SELECT id, tipo, mensaje, factura_id, recordatorio_id, creado_en FROM avisos
		WHERE emisor_id = $1 AND (leido_en IS NULL OR NOT $2) ORDER BY creado_en DESC LIMIT $3`, emisorID, soloPendientes, limite)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Aviso, error) {
		var x Aviso
		return x, r.Scan(&x.ID, &x.Tipo, &x.Mensaje, &x.FacturaID, &x.RecordatorioID, &x.CreadoEn)
	})
	if out == nil {
		out = []Aviso{}
	}
	return out, err
}

// MarcarAvisosLeidos marca los indicados, o todos si ids está vacío.
func (a *App) MarcarAvisosLeidos(ctx context.Context, emisorID int64, ids []int64) (int64, error) {
	if ids == nil {
		ids = []int64{}
	}
	tag, err := a.DB.Exec(ctx, `UPDATE avisos SET leido_en = now()
		WHERE emisor_id = $1 AND leido_en IS NULL AND (cardinality($2::bigint[]) = 0 OR id = ANY($2))`, emisorID, ids)
	return tag.RowsAffected(), err
}

// Trabajar ejecuta una vuelta del worker: recordatorios, cola del SRI y correos.
func (a *App) Trabajar(ctx context.Context) {
	if n, err := a.ProcesarRecordatorios(ctx); err != nil {
		a.Log.Error("recordatorios", "error", err)
	} else if n > 0 {
		a.Log.Info("recordatorios ejecutados", "n", n)
	}
	if _, err := a.ProcesarCola(ctx); err != nil {
		a.Log.Error("cola SRI", "error", err)
	}
	if err := a.ProcesarCorreos(ctx); err != nil {
		a.Log.Error("correos", "error", err)
	}
}

// Worker corre Trabajar cada intervalo hasta que se cancele el contexto.
func (a *App) Worker(ctx context.Context) {
	ctx = ConActor(ctx, "worker")
	t := time.NewTicker(a.Cfg.IntervaloWorker)
	defer t.Stop()
	for {
		a.Trabajar(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
