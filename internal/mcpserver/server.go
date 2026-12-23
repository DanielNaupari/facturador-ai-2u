// Package mcpserver expone el facturador como herramientas MCP, para manejarlo
// desde el chat (Claude Desktop, Claude Code o cualquier cliente MCP).
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"facturador/internal/core"
	"facturador/internal/sri"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/shopspring/decimal"
)

const instrucciones = `Eres el asistente de facturación electrónica ante el SRI de Ecuador. El usuario maneja todo desde este chat.

Al empezar una conversación llama a "resumen" y cuéntale en pocas líneas lo pendiente: avisos, recordatorios que tocan, borradores y facturas con problemas. Si no hay emisor, guíalo con "configurar_emisor".

Para facturar:
1. Ubica al cliente con "buscar_clientes"; si no existe, pide su identificación y su correo y créalo con "guardar_cliente". Con RUC, la razón social y la dirección se toman del SRI si no las das; con cédula o pasaporte pide también los nombres. Si "guardar_cliente" devuelve una advertencia (razón social distinta a la del SRI, RUC no activo), cuéntasela al usuario. Nunca inventes RUC, cédulas ni correos.
2. Usa productos guardados ("buscar_productos") o líneas libres con descripción y precio.
3. Crea el borrador con "crear_factura" y muestra cliente, líneas, subtotal, IVA y total, junto con los enlaces "dashboard" (para ver la factura) y "ride_pdf" que devuelve la herramienta. Haz lo mismo cada vez que "editar_factura" deje un borrador.
4. Emite con "emitir_factura" solo cuando el usuario confirme de forma explícita ese borrador. En producción una factura emitida no se puede editar: solo se anula en el portal del SRI.
5. Si el SRI la devuelve o no la autoriza, explica los mensajes en lenguaje simple, corrígela con "editar_factura" y vuelve a emitirla tras confirmar.

Notas de crédito (devolución, descuento posterior o corrección de una factura ya autorizada):
1. Ubica la factura y crea el borrador con "crear_nota_credito": factura, motivo (sale en el comprobante) y, si no es por el total, las líneas a acreditar. Sin líneas acredita la factura completa.
2. Muestra la factura que modifica, el motivo, las líneas, el total y los enlaces "dashboard" y "ride_pdf".
3. Emite con "emitir_nota_credito" solo con la confirmación explícita del usuario. Corrige una devuelta con "editar_nota_credito".
No se emiten notas de crédito a consumidor final ni por más de lo que queda de la factura.

Para ver los datos de un contribuyente en el SRI (razón social, estado, régimen, establecimientos) usa "consultar_ruc". Es un servicio no oficial del SRI: si falla, pide los datos al usuario.

Los precios son sin IVA. Si el usuario da un precio con IVA incluido, calcula el precio sin IVA (dividiendo para 1 + tarifa) y confírmalo antes de crear la factura.
Para facturas recurrentes ofrece "guardar_recordatorio": en el día indicado deja la factura en borrador (o solo avisa, o la emite si el usuario lo pide).
Responde en español, breve, con montos en dólares con dos decimales.`

type Servidor struct {
	app *core.App
}

func Nuevo(app *core.App) *mcp.Server {
	s := &Servidor{app: app}
	srv := mcp.NewServer(&mcp.Implementation{Name: "facturador-sri", Title: "Facturador SRI (AI-2U)", Version: "0.1.0", WebsiteURL: "https://ai-2u.com"},
		&mcp.ServerOptions{Instructions: instrucciones})
	s.registrar(srv)
	return srv
}

// ConEmisor va en todas las herramientas: solo hace falta si hay varios emisores.
type ConEmisor struct {
	EmisorRUC string `json:"emisor_ruc,omitempty" jsonschema:"RUC del emisor; solo si hay más de uno"`
}

func (s *Servidor) ctx(ctx context.Context) context.Context {
	return core.ConActor(ctx, s.app.Cfg.Usuario)
}

func (s *Servidor) emisor(ctx context.Context, ruc string) (*core.Emisor, error) {
	return s.app.ResolverEmisor(ctx, ruc)
}

func (s *Servidor) url(p string) string {
	return strings.TrimRight(s.app.Cfg.PublicURL, "/") + p
}

func (s *Servidor) registrar(srv *mcp.Server) {
	anotar := func(t *mcp.Tool, soloLectura, destructiva bool) *mcp.Tool {
		t.Annotations = &mcp.ToolAnnotations{ReadOnlyHint: soloLectura}
		if !soloLectura {
			t.Annotations.DestructiveHint = &destructiva
		}
		return t
	}

	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "resumen", Description: "Estado general: facturado en el mes, avisos sin leer, recordatorios próximos, borradores, facturas pendientes o rechazadas por el SRI y estado de la firma. Ejecuta también los recordatorios vencidos. Llámala al empezar."}, true, false), s.resumen)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "configurar_emisor", Description: "Crea o actualiza la empresa emisora (RUC, razón social, régimen, ambiente, firma, establecimiento y punto de emisión). Solo cambia los campos que envíes. Pasar a ambiente 2 (producción) hace que las facturas tengan valor tributario: confírmalo con el usuario."}, false, false), s.configurarEmisor)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "ver_emisor", Description: "Muestra los datos del emisor, su punto de emisión, el ambiente y si la firma electrónica está lista y vigente."}, true, false), s.verEmisor)

	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "guardar_cliente", Description: "Crea un cliente o actualiza uno existente (se identifica por RUC, cédula o pasaporte). Al actualizar solo cambia los campos enviados."}, false, false), s.guardarCliente)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "consultar_ruc", Description: "Consulta un RUC en el SRI: razón social, estado (activo, suspendido), régimen, obligado a llevar contabilidad, agente de retención y establecimientos con su dirección. Sirve para crear clientes o configurar el emisor sin errores."}, true, false), s.consultarRUC)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "buscar_clientes", Description: "Busca clientes por nombre, identificación o correo. Sin texto lista todos."}, true, false), s.buscarClientes)

	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "guardar_producto", Description: "Crea un producto o servicio, o actualiza uno existente por su código (precio sin IVA, tarifa de IVA, activo)."}, false, false), s.guardarProducto)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "buscar_productos", Description: "Busca productos y servicios por código o descripción. Sin texto lista todos los activos."}, true, false), s.buscarProductos)

	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "crear_factura", Description: "Crea una factura en BORRADOR (no va al SRI ni consume numeración). Devuelve los totales para mostrarlos al usuario antes de emitir."}, false, false), s.crearFactura)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "editar_factura", Description: "Reemplaza cliente, líneas y condiciones de una factura en borrador, devuelta o no autorizada. Envía la factura completa, no solo lo que cambia."}, false, false), s.editarFactura)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "eliminar_borrador", Description: "Elimina una factura en borrador."}, false, true), s.eliminarBorrador)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "emitir_factura", Description: "Firma la factura, la envía al SRI y espera la autorización; si sale autorizada se envía por correo al cliente. Úsala SOLO después de que el usuario confirme explícitamente el borrador (cliente, líneas y total). Si el SRI no responde, queda en cola y se reintenta sola."}, false, true), s.emitirFactura)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "consultar_factura", Description: "Detalle de una factura por id o número (001-001-000000123): líneas, totales, estado en el SRI, mensajes y enlaces al RIDE. Con actualizar_sri vuelve a preguntar al SRI si está pendiente."}, true, false), s.consultarFactura)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "listar_facturas", Description: "Lista facturas filtrando por estado, cliente y rango de fechas."}, true, false), s.listarFacturas)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "enviar_factura_por_correo", Description: "Envía (o reenvía) el RIDE en PDF y el XML autorizado al correo del cliente o a otro que indiques."}, false, false), s.enviarCorreo)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "descargar_ride", Description: "Guarda el RIDE (PDF) y el XML de una factura en la carpeta de salida y devuelve las rutas. En borradores genera una vista previa con marca de agua."}, false, false), s.descargarRIDE)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "crear_nota_credito", Description: "Crea una nota de crédito en BORRADOR sobre una factura autorizada (devolución, descuento o corrección). Sin items acredita la factura completa. No va al SRI ni consume numeración."}, false, false), s.crearNotaCredito)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "editar_nota_credito", Description: "Reemplaza motivo y líneas de una nota de crédito en borrador, devuelta o no autorizada. Envía la nota completa."}, false, false), s.editarNotaCredito)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "emitir_nota_credito", Description: "Firma la nota de crédito, la envía al SRI y espera la autorización; si sale autorizada se envía por correo al cliente. Úsala SOLO después de que el usuario confirme explícitamente el borrador."}, false, true), s.emitirNotaCredito)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "marcar_anulada", Description: "Registra que una factura autorizada se anuló en el portal del SRI (o descarta una devuelta). No anula nada en el SRI: la anulación se hace en SRI en línea."}, false, true), s.marcarAnulada)

	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "guardar_recordatorio", Description: "Crea o modifica un recordatorio mensual para facturar a un cliente. En el día indicado deja la factura en borrador (accion=borrador), solo avisa (avisar) o la emite sola (emitir)."}, false, false), s.guardarRecordatorio)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "listar_recordatorios", Description: "Lista los recordatorios de facturación con su próxima fecha."}, true, false), s.listarRecordatorios)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "eliminar_recordatorio", Description: "Elimina un recordatorio. Para pausarlo usa guardar_recordatorio con activo=false."}, false, true), s.eliminarRecordatorio)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "marcar_avisos_leidos", Description: "Marca avisos como leídos (todos si no se indican ids). Hazlo después de contárselos al usuario."}, false, false), s.marcarAvisos)
	mcp.AddTool(srv, anotar(&mcp.Tool{Name: "catalogos_sri", Description: "Códigos del SRI: tarifas de IVA, formas de pago, tipos de identificación y regímenes."}, true, false), s.catalogos)
}

// ---- resumen y emisor ----

type resumenIn struct{ ConEmisor }

func (s *Servidor) resumen(ctx context.Context, _ *mcp.CallToolRequest, in resumenIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	if _, err := s.app.ProcesarRecordatorios(core.ConActor(ctx, "recordatorio")); err != nil {
		s.app.Log.Warn("recordatorios", "error", err)
	}
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	r, err := s.app.Resumen(ctx, em)
	if err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"resumen": r, "dashboard": s.url("/")}, nil
}

type configurarEmisorIn struct {
	core.EmisorInput
}

func (s *Servidor) configurarEmisor(ctx context.Context, _ *mcp.CallToolRequest, in configurarEmisorIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.app.ConfigurarEmisor(ctx, in.EmisorInput)
	if err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"emisor": em, "ambiente": em.NombreAmbiente(), "firma": s.app.EstadoFirma(ctx, em)}, nil
}

func (s *Servidor) verEmisor(ctx context.Context, _ *mcp.CallToolRequest, in resumenIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	todos, err := s.app.ListarEmisores(ctx)
	if err != nil {
		return nil, nil, err
	}
	var otros []string
	for _, e := range todos {
		if e.ID != em.ID {
			otros = append(otros, e.RUC+" "+e.RazonSocial)
		}
	}
	return nil, map[string]any{
		"emisor":           em,
		"regimen":          sri.Regimenes[em.Regimen],
		"ambiente":         em.NombreAmbiente(),
		"firma":            s.app.EstadoFirma(ctx, em),
		"correo_saliente":  s.app.Correo != nil,
		"otros_emisores":   otros,
		"consumidor_final": "tope USD " + s.app.Cfg.ConsumidorFinalTope.StringFixed(2),
	}, nil
}

// ---- clientes y productos ----

type guardarClienteIn struct {
	ConEmisor
	core.ClienteInput
}

func (s *Servidor) guardarCliente(ctx context.Context, _ *mcp.CallToolRequest, in guardarClienteIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	c, creado, adv, err := s.app.GuardarCliente(ctx, em.ID, in.ClienteInput)
	if err != nil {
		return nil, nil, err
	}
	out := map[string]any{"cliente": c, "creado": creado}
	if adv != "" {
		out["advertencia"] = adv
	}
	return nil, out, nil
}

type buscarIn struct {
	ConEmisor
	Texto            string `json:"texto,omitempty" jsonschema:"texto a buscar"`
	Limite           int    `json:"limite,omitempty"`
	IncluirInactivos bool   `json:"incluir_inactivos,omitempty" jsonschema:"solo para productos"`
}

func (s *Servidor) buscarClientes(ctx context.Context, _ *mcp.CallToolRequest, in buscarIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	cs, err := s.app.BuscarClientes(ctx, em.ID, in.Texto, in.Limite)
	if err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"clientes": cs, "total": len(cs)}, nil
}

type guardarProductoIn struct {
	ConEmisor
	core.ProductoInput
}

func (s *Servidor) guardarProducto(ctx context.Context, _ *mcp.CallToolRequest, in guardarProductoIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	p, creado, err := s.app.GuardarProducto(ctx, em.ID, in.ProductoInput)
	if err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"producto": p, "creado": creado}, nil
}

func (s *Servidor) buscarProductos(ctx context.Context, _ *mcp.CallToolRequest, in buscarIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	ps, err := s.app.BuscarProductos(ctx, em.ID, in.Texto, in.IncluirInactivos, in.Limite)
	if err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"productos": ps, "total": len(ps)}, nil
}

// ---- facturas ----

type vistaLinea struct {
	Descripcion    string `json:"descripcion"`
	Codigo         string `json:"codigo,omitempty"`
	Cantidad       string `json:"cantidad"`
	PrecioUnitario string `json:"precio_unitario"`
	Descuento      string `json:"descuento,omitempty"`
	IVA            string `json:"iva"`
	Subtotal       string `json:"subtotal"`
}

type vistaFactura struct {
	ID                 int64                `json:"id"`
	Tipo               string               `json:"tipo"`
	Importada          bool                 `json:"importada,omitempty"`
	Modifica           string               `json:"modifica_factura,omitempty"`
	Motivo             string               `json:"motivo,omitempty"`
	Numero             string               `json:"numero,omitempty"`
	Estado             string               `json:"estado"`
	Ambiente           string               `json:"ambiente"`
	FechaEmision       string               `json:"fecha_emision,omitempty"`
	Cliente            string               `json:"cliente"`
	Identificacion     string               `json:"identificacion"`
	Email              string               `json:"email,omitempty"`
	FormaPago          string               `json:"forma_pago"`
	Lineas             []vistaLinea         `json:"lineas"`
	Subtotales         []string             `json:"subtotales"`
	Subtotal           string               `json:"subtotal_sin_impuestos"`
	Descuento          string               `json:"descuento,omitempty"`
	IVA                string               `json:"iva"`
	Total              string               `json:"total"`
	ClaveAcceso        string               `json:"clave_acceso,omitempty"`
	NumeroAutorizacion string               `json:"numero_autorizacion,omitempty"`
	FechaAutorizacion  string               `json:"fecha_autorizacion,omitempty"`
	MensajesSRI        []string             `json:"mensajes_sri,omitempty"`
	Correo             string               `json:"correo,omitempty"`
	InfoAdicional      []sri.CampoAdicional `json:"info_adicional,omitempty"`
	Enlace             string               `json:"dashboard"`
	RIDE               string               `json:"ride_pdf"`
	Siguiente          string               `json:"siguiente_paso"`
}

func (s *Servidor) vista(f *core.Factura) vistaFactura {
	v := vistaFactura{
		ID: f.ID, Tipo: f.NombreDoc(), Importada: f.Origen == core.OrigenImportada, Motivo: f.Motivo, Numero: f.Numero, Estado: f.Estado, Cliente: f.Comprador.RazonSocial, Identificacion: f.Comprador.Identificacion,
		Email: f.CompradorEmail, FormaPago: f.FormaPago + " " + sri.FormasPago[f.FormaPago],
		Subtotal: f.Subtotal.StringFixed(2), IVA: f.TotalIVA.StringFixed(2), Total: f.ImporteTotal.StringFixed(2),
		InfoAdicional: f.InfoAdicional,
		Enlace:        s.url(fmt.Sprintf("/facturas/%d", f.ID)),
		RIDE:          s.url(fmt.Sprintf("/facturas/%d/ride.pdf", f.ID)),
		Ambiente:      map[int]string{1: "pruebas", 2: "producción"}[f.Ambiente],
	}
	if f.PlazoDias > 0 {
		v.FormaPago += fmt.Sprintf(", plazo %d días", f.PlazoDias)
	}
	if f.TotalDescuento.IsPositive() {
		v.Descuento = f.TotalDescuento.StringFixed(2)
	}
	if f.EsNotaCredito() {
		v.FormaPago = ""
		v.Modifica = f.DocModificado
		if f.FechaDocModificado != nil {
			v.Modifica += " del " + f.FechaDocModificado.Format("2006-01-02")
		}
	}
	if f.FechaEmision != nil {
		v.FechaEmision = f.FechaEmision.Format("2006-01-02")
	}
	if f.ClaveAcceso != nil {
		v.ClaveAcceso = *f.ClaveAcceso
	}
	if f.NumeroAutorizacion != nil {
		v.NumeroAutorizacion = *f.NumeroAutorizacion
	}
	if f.FechaAutorizacion != nil {
		v.FechaAutorizacion = f.FechaAutorizacion.In(s.app.Cfg.Zona).Format("2006-01-02 15:04:05")
	}
	grupos := map[string]decimal.Decimal{}
	for _, l := range f.Lineas {
		vl := vistaLinea{Descripcion: l.Descripcion, Codigo: l.Codigo, Cantidad: l.Cantidad.String(),
			PrecioUnitario: l.PrecioUnitario.String(), IVA: sri.TarifasIVA[l.IVACodigoPorcentaje].Nombre, Subtotal: l.Subtotal.StringFixed(2)}
		if l.Descuento.IsPositive() {
			vl.Descuento = l.Descuento.StringFixed(2)
		}
		v.Lineas = append(v.Lineas, vl)
		grupos[l.IVACodigoPorcentaje] = grupos[l.IVACodigoPorcentaje].Add(l.Subtotal)
	}
	var cods []string
	for c := range grupos {
		cods = append(cods, c)
	}
	sort.Strings(cods)
	for _, c := range cods {
		v.Subtotales = append(v.Subtotales, fmt.Sprintf("Subtotal %s: %s", sri.TarifasIVA[c].Nombre, grupos[c].StringFixed(2)))
	}
	for _, m := range f.MensajesSRI {
		v.MensajesSRI = append(v.MensajesSRI, m.String())
	}
	switch {
	case f.CorreoEnviadoEn != nil:
		v.Correo = "enviado " + f.CorreoEnviadoEn.In(s.app.Cfg.Zona).Format("2006-01-02 15:04")
	case f.CorreoError != "":
		v.Correo = "falló: " + f.CorreoError
	}
	emitir, editar := "emitir_factura", "editar_factura"
	if f.EsNotaCredito() {
		emitir, editar = "emitir_nota_credito", "editar_nota_credito"
	}
	switch f.Estado {
	case core.EstBorrador:
		v.Siguiente = "Muestra el borrador al usuario con los enlaces dashboard y ride_pdf y, si lo confirma, llama a " + emitir + " con confirmado=true."
	case core.EstFirmada, core.EstEnviada:
		v.Siguiente = "El SRI todavía la procesa. Se reintenta sola; puedes consultar_factura con actualizar_sri en unos minutos."
	case core.EstAutorizada:
		switch {
		case f.CorreoEnviadoEn != nil:
			v.Siguiente = "Autorizada y enviada al cliente."
		case s.app.Correo == nil:
			v.Siguiente = "Autorizada. El correo no está configurado: comparte el RIDE o usa descargar_ride."
		case f.CompradorEmail == "":
			v.Siguiente = "Autorizada. El cliente no tiene correo: pide uno y usa enviar_factura_por_correo."
		default:
			v.Siguiente = "Autorizada. El correo está pendiente; se reintenta solo."
		}
		if f.Ambiente == sri.AmbientePruebas {
			v.Siguiente += " Es del ambiente de pruebas: no tiene valor tributario."
		}
	case core.EstDevuelta, core.EstNoAutorizada:
		v.Siguiente = "Explica los mensajes del SRI, corrige con " + editar + " y vuelve a emitir tras confirmar."
	case core.EstAnulada:
		v.Siguiente = "Anulada: " + f.AnuladaMotivo
	}
	return v
}

type crearFacturaIn struct {
	ConEmisor
	core.FacturaInput
}

func (s *Servidor) crearFactura(ctx context.Context, _ *mcp.CallToolRequest, in crearFacturaIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	f, err := s.app.CrearFactura(ctx, em, in.FacturaInput)
	if err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"factura": s.vista(f)}, nil
}

type facturaRef struct {
	Factura string `json:"factura" jsonschema:"id del comprobante o número de la factura (001-001-000000123); para una nota de crédito por número antepone NC (NC 001-001-000000001)"`
}

// resolverFactura acepta un id, un número de factura o "NC <número>" para una
// nota de crédito.
func (s *Servidor) resolverFactura(ctx context.Context, em *core.Emisor, ref string) (*core.Factura, error) {
	return s.resolverComprobante(ctx, em, ref, sri.CodDocFactura)
}

func (s *Servidor) resolverComprobante(ctx context.Context, em *core.Emisor, ref, codDoc string) (*core.Factura, error) {
	ref = strings.TrimSpace(strings.TrimPrefix(ref, "#"))
	if r := strings.ToUpper(ref); strings.HasPrefix(r, "NC") {
		codDoc = sri.CodDocNotaCredito
		ref = strings.TrimSpace(strings.TrimLeft(ref[2:], " :-"))
	}
	if ref == "" {
		return nil, errors.New("indica el comprobante (id o número)")
	}
	if !strings.Contains(ref, "-") && len(ref) < 9 {
		if id, err := strconv.ParseInt(ref, 10, 64); err == nil {
			return s.app.ObtenerFactura(ctx, em.ID, id)
		}
	}
	return s.app.BuscarComprobantePorNumero(ctx, em.ID, codDoc, ref)
}

type editarFacturaIn struct {
	ConEmisor
	facturaRef
	core.FacturaInput
}

func (s *Servidor) editarFactura(ctx context.Context, _ *mcp.CallToolRequest, in editarFacturaIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	f, err := s.resolverFactura(ctx, em, in.Factura)
	if err != nil {
		return nil, nil, err
	}
	f, err = s.app.EditarFactura(ctx, em, f.ID, in.FacturaInput)
	if err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"factura": s.vista(f)}, nil
}

type facturaIn struct {
	ConEmisor
	facturaRef
}

func (s *Servidor) eliminarBorrador(ctx context.Context, _ *mcp.CallToolRequest, in facturaIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	f, err := s.resolverFactura(ctx, em, in.Factura)
	if err != nil {
		return nil, nil, err
	}
	if err := s.app.EliminarBorrador(ctx, em.ID, f.ID); err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"eliminada": f.ID}, nil
}

type emitirIn struct {
	ConEmisor
	facturaRef
	Confirmado bool `json:"confirmado" jsonschema:"true solo si el usuario confirmó explícitamente esta factura"`
}

func (s *Servidor) emitirFactura(ctx context.Context, _ *mcp.CallToolRequest, in emitirIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	if !in.Confirmado {
		return nil, nil, errors.New("antes de emitir muestra el borrador al usuario y pide su confirmación; luego llama con confirmado=true")
	}
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	f, err := s.resolverFactura(ctx, em, in.Factura)
	if err != nil {
		return nil, nil, err
	}
	if f.EsNotaCredito() {
		return nil, nil, fmt.Errorf("el comprobante %d es una nota de crédito: usa emitir_nota_credito", f.ID)
	}
	f, err = s.app.EmitirFactura(ctx, em.ID, f.ID)
	if err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"factura": s.vista(f)}, nil
}

type consultarIn struct {
	ConEmisor
	facturaRef
	ActualizarSRI bool `json:"actualizar_sri,omitempty" jsonschema:"si está pendiente, vuelve a consultar al SRI"`
}

func (s *Servidor) consultarFactura(ctx context.Context, _ *mcp.CallToolRequest, in consultarIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	f, err := s.resolverFactura(ctx, em, in.Factura)
	if err != nil {
		return nil, nil, err
	}
	if in.ActualizarSRI {
		if f, err = s.app.ConsultarAutorizacion(ctx, em.ID, f.ID); err != nil {
			return nil, nil, err
		}
	}
	return nil, map[string]any{"factura": s.vista(f)}, nil
}

type listarFacturasIn struct {
	ConEmisor
	core.FiltroFacturas
}

func (s *Servidor) listarFacturas(ctx context.Context, _ *mcp.CallToolRequest, in listarFacturasIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	fs, err := s.app.ListarFacturas(ctx, em.ID, in.FiltroFacturas)
	if err != nil {
		return nil, nil, err
	}
	total, notas := decimal.Zero, decimal.Zero
	for _, f := range fs {
		if f.Estado != core.EstAutorizada {
			continue
		}
		if f.Tipo == core.NombreDoc(sri.CodDocNotaCredito) {
			notas = notas.Add(f.ImporteTotal)
		} else {
			total = total.Add(f.ImporteTotal)
		}
	}
	out := map[string]any{"facturas": fs, "cantidad": len(fs), "total_autorizado": total.StringFixed(2)}
	if notas.IsPositive() {
		out["notas_credito_autorizadas"] = notas.StringFixed(2)
		out["neto"] = total.Sub(notas).StringFixed(2)
	}
	return nil, out, nil
}

type correoIn struct {
	ConEmisor
	facturaRef
	Email string `json:"email,omitempty" jsonschema:"correo(s) de destino; por omisión los de la factura"`
}

func (s *Servidor) enviarCorreo(ctx context.Context, _ *mcp.CallToolRequest, in correoIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	f, err := s.resolverFactura(ctx, em, in.Factura)
	if err != nil {
		return nil, nil, err
	}
	if err := s.app.EnviarCorreoFactura(ctx, em.ID, f.ID, in.Email); err != nil {
		return nil, nil, err
	}
	dest := in.Email
	if dest == "" {
		dest = f.CompradorEmail
	}
	return nil, map[string]any{"enviado_a": dest, "factura": f.Numero}, nil
}

func (s *Servidor) descargarRIDE(ctx context.Context, _ *mcp.CallToolRequest, in facturaIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	f, err := s.resolverFactura(ctx, em, in.Factura)
	if err != nil {
		return nil, nil, err
	}
	pdf, f, err := s.app.RIDE(ctx, em.ID, f.ID)
	if err != nil {
		return nil, nil, err
	}
	dir := filepath.Join(s.app.Cfg.DirSalida, em.RUC)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, nil, err
	}
	base := core.NombreArchivo(f)
	pdfPath := filepath.Join(dir, base+".pdf")
	if err := os.WriteFile(pdfPath, pdf, 0o640); err != nil {
		return nil, nil, err
	}
	out := map[string]any{"pdf": s.app.Cfg.RutaVisible(pdfPath), "url": s.url(fmt.Sprintf("/facturas/%d/ride.pdf", f.ID))}
	if x, _, err := s.app.XMLAutorizado(ctx, em.ID, f.ID); err == nil {
		xmlPath := filepath.Join(dir, base+".xml")
		if err := os.WriteFile(xmlPath, []byte(x), 0o640); err != nil {
			return nil, nil, err
		}
		out["xml"] = s.app.Cfg.RutaVisible(xmlPath)
	}
	return nil, out, nil
}

type anularIn struct {
	ConEmisor
	facturaRef
	Motivo string `json:"motivo" jsonschema:"motivo de la anulación"`
}

func (s *Servidor) marcarAnulada(ctx context.Context, _ *mcp.CallToolRequest, in anularIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	f, err := s.resolverFactura(ctx, em, in.Factura)
	if err != nil {
		return nil, nil, err
	}
	f, err = s.app.MarcarAnulada(ctx, em.ID, f.ID, in.Motivo)
	if err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"factura": s.vista(f), "recuerda": "Si estaba autorizada, la anulación también debe hacerse en SRI en línea y el cliente debe aceptarla."}, nil
}

// ---- notas de crédito ----

type crearNCIn struct {
	ConEmisor
	core.NotaCreditoInput
}

func (s *Servidor) crearNotaCredito(ctx context.Context, _ *mcp.CallToolRequest, in crearNCIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	f, err := s.app.CrearNotaCredito(ctx, em, in.NotaCreditoInput)
	if err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"nota_credito": s.vista(f)}, nil
}

type notaRef struct {
	NotaCredito string `json:"nota_credito" jsonschema:"id de la nota de crédito o su número (001-001-000000123)"`
}

func (s *Servidor) resolverNota(ctx context.Context, em *core.Emisor, ref string) (*core.Factura, error) {
	f, err := s.resolverComprobante(ctx, em, ref, sri.CodDocNotaCredito)
	if err != nil {
		return nil, err
	}
	if !f.EsNotaCredito() {
		return nil, fmt.Errorf("el comprobante %d es una factura, no una nota de crédito", f.ID)
	}
	return f, nil
}

type editarNCIn struct {
	ConEmisor
	notaRef
	core.NotaCreditoInput
}

func (s *Servidor) editarNotaCredito(ctx context.Context, _ *mcp.CallToolRequest, in editarNCIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	f, err := s.resolverNota(ctx, em, in.NotaCredito)
	if err != nil {
		return nil, nil, err
	}
	if f, err = s.app.EditarNotaCredito(ctx, em, f.ID, in.NotaCreditoInput); err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"nota_credito": s.vista(f)}, nil
}

type emitirNCIn struct {
	ConEmisor
	notaRef
	Confirmado bool `json:"confirmado" jsonschema:"true solo si el usuario confirmó explícitamente esta nota de crédito"`
}

func (s *Servidor) emitirNotaCredito(ctx context.Context, _ *mcp.CallToolRequest, in emitirNCIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	if !in.Confirmado {
		return nil, nil, errors.New("antes de emitir muestra el borrador de la nota de crédito al usuario y pide su confirmación; luego llama con confirmado=true")
	}
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	f, err := s.resolverNota(ctx, em, in.NotaCredito)
	if err != nil {
		return nil, nil, err
	}
	if f, err = s.app.EmitirFactura(ctx, em.ID, f.ID); err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"nota_credito": s.vista(f)}, nil
}

type rucIn struct {
	RUC string `json:"ruc" jsonschema:"RUC de 13 dígitos"`
}

func (s *Servidor) consultarRUC(ctx context.Context, _ *mcp.CallToolRequest, in rucIn) (*mcp.CallToolResult, any, error) {
	info, err := s.app.ConsultarRUC(s.ctx(ctx), in.RUC)
	if err != nil {
		return nil, nil, err
	}
	out := map[string]any{"contribuyente": info, "activo": info.Activo(), "fuente": "Catastro del SRI (servicio público no oficial)"}
	if r := info.RegimenFacturador(); r != "" {
		out["regimen"] = r
	}
	return nil, out, nil
}

// ---- recordatorios y avisos ----

type guardarRecIn struct {
	ConEmisor
	core.RecordatorioInput
}

func (s *Servidor) guardarRecordatorio(ctx context.Context, _ *mcp.CallToolRequest, in guardarRecIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	r, err := s.app.GuardarRecordatorio(ctx, em, in.RecordatorioInput)
	if err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"recordatorio": r, "proxima_fecha": r.ProximaFecha.Format("2006-01-02")}, nil
}

type listarRecIn struct {
	ConEmisor
	IncluirPausados bool `json:"incluir_pausados,omitempty"`
}

func (s *Servidor) listarRecordatorios(ctx context.Context, _ *mcp.CallToolRequest, in listarRecIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	rs, err := s.app.ListarRecordatorios(ctx, em.ID, !in.IncluirPausados)
	if err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"recordatorios": rs}, nil
}

type idIn struct {
	ConEmisor
	ID int64 `json:"id" jsonschema:"id del recordatorio"`
}

func (s *Servidor) eliminarRecordatorio(ctx context.Context, _ *mcp.CallToolRequest, in idIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	if err := s.app.EliminarRecordatorio(ctx, em.ID, in.ID); err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"eliminado": in.ID}, nil
}

type avisosIn struct {
	ConEmisor
	IDs []int64 `json:"ids,omitempty" jsonschema:"ids de los avisos; vacío marca todos"`
}

func (s *Servidor) marcarAvisos(ctx context.Context, _ *mcp.CallToolRequest, in avisosIn) (*mcp.CallToolResult, any, error) {
	ctx = s.ctx(ctx)
	em, err := s.emisor(ctx, in.EmisorRUC)
	if err != nil {
		return nil, nil, err
	}
	n, err := s.app.MarcarAvisosLeidos(ctx, em.ID, in.IDs)
	if err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"marcados": n}, nil
}

type vacioIn struct{}

func (s *Servidor) catalogos(_ context.Context, _ *mcp.CallToolRequest, _ vacioIn) (*mcp.CallToolResult, any, error) {
	type item struct {
		Codigo string `json:"codigo"`
		Nombre string `json:"nombre"`
	}
	orden := func(m map[string]string) []item {
		var out []item
		for k, v := range m {
			out = append(out, item{k, v})
		}
		sort.Slice(out, func(i, j int) bool {
			a, _ := strconv.Atoi(out[i].Codigo)
			b, _ := strconv.Atoi(out[j].Codigo)
			if a == b {
				return out[i].Codigo < out[j].Codigo
			}
			return a < b
		})
		return out
	}
	ivas := map[string]string{}
	for k, v := range sri.TarifasIVA {
		ivas[k] = v.Nombre + " — " + v.Descripcion
	}
	return nil, map[string]any{
		"tarifas_iva":          orden(ivas),
		"formas_pago":          orden(sri.FormasPago),
		"tipos_identificacion": orden(sri.TiposIdentificacion),
		"regimenes":            sri.Regimenes,
		"nota":                 "Confirma con el contador la tarifa de IVA de cada producto.",
		"fecha":                time.Now().Format("2006-01-02"),
	}, nil
}
