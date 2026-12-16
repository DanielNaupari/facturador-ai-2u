package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"facturador/internal/pruebas"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func conectar(t *testing.T) (*mcp.ClientSession, *pruebas.Entorno) {
	t.Helper()
	e := pruebas.Preparar(t)
	srv := Nuevo(e.App)
	ct, st := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := srv.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cli := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "0"}, nil)
	ses, err := cli.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ses.Close() })
	return ses, e
}

func llamar(t *testing.T, ses *mcp.ClientSession, nombre string, args map[string]any) map[string]any {
	t.Helper()
	res, err := ses.CallTool(context.Background(), &mcp.CallToolParams{Name: nombre, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", nombre, err)
	}
	texto := res.Content[0].(*mcp.TextContent).Text
	if res.IsError {
		t.Fatalf("%s devolvió error: %s", nombre, texto)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(texto), &out); err != nil {
		t.Fatalf("%s: respuesta no es JSON: %s", nombre, texto)
	}
	return out
}

func llamarError(t *testing.T, ses *mcp.ClientSession, nombre string, args map[string]any) string {
	t.Helper()
	res, err := ses.CallTool(context.Background(), &mcp.CallToolParams{Name: nombre, Arguments: args})
	if err != nil {
		return err.Error()
	}
	if !res.IsError {
		t.Fatalf("%s debía fallar", nombre)
	}
	return res.Content[0].(*mcp.TextContent).Text
}

func TestHerramientasYEsquemas(t *testing.T) {
	ses, _ := conectar(t)
	res, err := ses.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	porNombre := map[string]*mcp.Tool{}
	for _, tl := range res.Tools {
		porNombre[tl.Name] = tl
	}
	for _, n := range []string{"resumen", "configurar_emisor", "guardar_cliente", "buscar_clientes", "guardar_producto",
		"crear_factura", "editar_factura", "emitir_factura", "consultar_factura", "listar_facturas", "guardar_recordatorio",
		"listar_recordatorios", "marcar_avisos_leidos", "catalogos_sri", "descargar_ride", "enviar_factura_por_correo",
		"crear_nota_credito", "editar_nota_credito", "emitir_nota_credito", "consultar_ruc"} {
		if porNombre[n] == nil {
			t.Errorf("falta la herramienta %s", n)
		}
	}
	// Los structs embebidos se aplanan: crear_factura pide cliente e items al nivel raíz.
	b, _ := json.Marshal(porNombre["crear_factura"].InputSchema)
	esquema := string(b)
	for _, campo := range []string{`"cliente"`, `"items"`, `"emisor_ruc"`, `"forma_pago"`} {
		if !strings.Contains(esquema, campo) {
			t.Errorf("el esquema de crear_factura no tiene %s: %s", campo, esquema)
		}
	}
	if !strings.Contains(esquema, `"required":["cliente","items"]`) {
		t.Errorf("crear_factura debe exigir solo cliente e items: %s", esquema)
	}
}

func TestFlujoPorChat(t *testing.T) {
	ses, e := conectar(t)

	r := llamar(t, ses, "resumen", nil)
	if r["resumen"].(map[string]any)["ruc"] != "1790011674001" {
		t.Fatalf("resumen: %v", r)
	}
	llamar(t, ses, "guardar_cliente", map[string]any{"identificacion": "1710034065001", "razon_social": "Juan Pérez", "email": "juan@cliente.test"})
	llamar(t, ses, "guardar_producto", map[string]any{"codigo": "SOP", "descripcion": "Soporte mensual", "precio_unitario": 250})

	r = llamar(t, ses, "crear_factura", map[string]any{
		"cliente": "Juan",
		"items":   []any{map[string]any{"producto": "SOP"}, map[string]any{"descripcion": "Horas extra", "cantidad": 3, "precio_unitario": 20}},
	})
	f := r["factura"].(map[string]any)
	if f["estado"] != "borrador" || f["total"] != "356.50" {
		t.Fatalf("borrador: %v", f)
	}
	id := f["id"].(float64)

	// Sin confirmación no emite.
	if msg := llamarError(t, ses, "emitir_factura", map[string]any{"factura": "1", "confirmado": false}); !strings.Contains(msg, "confirm") {
		t.Fatalf("mensaje: %s", msg)
	}
	r = llamar(t, ses, "emitir_factura", map[string]any{"factura": "1", "confirmado": true})
	f = r["factura"].(map[string]any)
	if f["estado"] != "autorizada" || f["numero"] != "001-001-000000001" || f["id"].(float64) != id {
		t.Fatalf("emitida: %v", f)
	}
	r = llamar(t, ses, "consultar_factura", map[string]any{"factura": "001-001-000000001"})
	if r["factura"].(map[string]any)["correo"] == nil {
		t.Fatalf("no registró el correo: %v", r)
	}
	r = llamar(t, ses, "listar_facturas", map[string]any{"estado": "autorizada"})
	if r["cantidad"].(float64) != 1 || r["total_autorizado"] != "356.50" {
		t.Fatalf("listar: %v", r)
	}

	r = llamar(t, ses, "guardar_recordatorio", map[string]any{"cliente": "1710034065001", "dia_mes": 1, "items": []any{map[string]any{"producto": "SOP"}}})
	if r["proxima_fecha"] != "2026-12-01" {
		t.Fatalf("recordatorio: %v", r)
	}

	e.App.Cfg.DirSalida = t.TempDir()
	r = llamar(t, ses, "descargar_ride", map[string]any{"factura": "1"})
	if !strings.HasSuffix(r["pdf"].(string), "factura-001-001-000000001.pdf") || r["xml"] == nil {
		t.Fatalf("ride: %v", r)
	}
	if msg := llamarError(t, ses, "crear_factura", map[string]any{"cliente": "nadie", "items": []any{map[string]any{"descripcion": "x", "precio_unitario": 1}}}); !strings.Contains(msg, "guardar_cliente") {
		t.Fatalf("error de cliente inexistente poco útil: %s", msg)
	}
}

func TestNotaCreditoYRUCPorChat(t *testing.T) {
	ses, e := conectar(t)

	// Cliente solo con RUC: el resto sale del SRI (catastro falso en pruebas).
	r := llamar(t, ses, "guardar_cliente", map[string]any{"identificacion": "1790890392001", "email": "pagos@grya.test"})
	if r["cliente"].(map[string]any)["razon_social"] != "GRYA CIA. LTDA." || r["advertencia"] == nil {
		t.Fatalf("cliente desde el SRI: %v", r)
	}
	r = llamar(t, ses, "consultar_ruc", map[string]any{"ruc": "1790890392001"})
	if r["activo"] != true || r["regimen"] != "general" {
		t.Fatalf("consultar_ruc: %v", r)
	}

	llamar(t, ses, "crear_factura", map[string]any{"cliente": "1790890392001", "items": []any{map[string]any{"descripcion": "Kallary", "precio_unitario": 90}}})
	llamar(t, ses, "emitir_factura", map[string]any{"factura": "1", "confirmado": true})

	r = llamar(t, ses, "crear_nota_credito", map[string]any{"factura": "001-001-000000001", "motivo": "Devolución"})
	nc := r["nota_credito"].(map[string]any)
	if nc["tipo"] != "nota de crédito" || nc["total"] != "103.50" || !strings.HasPrefix(nc["modifica_factura"].(string), "001-001-000000001") ||
		!strings.Contains(nc["siguiente_paso"].(string), "emitir_nota_credito") || nc["dashboard"] == nil {
		t.Fatalf("borrador de nota: %v", nc)
	}
	// emitir_factura no emite notas de crédito y emitir_nota_credito pide confirmación.
	if msg := llamarError(t, ses, "emitir_factura", map[string]any{"factura": "2", "confirmado": true}); !strings.Contains(msg, "emitir_nota_credito") {
		t.Fatalf("emitir_factura con una nota: %s", msg)
	}
	if msg := llamarError(t, ses, "emitir_nota_credito", map[string]any{"nota_credito": "2", "confirmado": false}); !strings.Contains(msg, "confirm") {
		t.Fatalf("sin confirmación: %s", msg)
	}
	r = llamar(t, ses, "emitir_nota_credito", map[string]any{"nota_credito": "2", "confirmado": true})
	if nc = r["nota_credito"].(map[string]any); nc["estado"] != "autorizada" || nc["numero"] != "001-001-000000001" {
		t.Fatalf("nota emitida: %v", nc)
	}
	// Por número: sin prefijo es la factura, con NC es la nota.
	if r = llamar(t, ses, "consultar_factura", map[string]any{"factura": "NC 001-001-000000001"}); r["factura"].(map[string]any)["tipo"] != "nota de crédito" {
		t.Fatalf("NC por número: %v", r)
	}
	r = llamar(t, ses, "listar_facturas", nil)
	if r["neto"] != "0.00" || r["notas_credito_autorizadas"] != "103.50" {
		t.Fatalf("listar con notas: %v", r)
	}
	e.App.Cfg.DirSalida = t.TempDir()
	r = llamar(t, ses, "descargar_ride", map[string]any{"factura": "2"})
	if !strings.HasSuffix(r["pdf"].(string), "nota-credito-001-001-000000001.pdf") {
		t.Fatalf("ride de la nota: %v", r)
	}
}
