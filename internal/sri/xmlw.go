package sri

import (
	"strings"
	"unicode"
)

// xw escribe XML ya canonicalizado (C14N 1.0 inclusivo): sin espacios entre
// elementos, sin etiquetas vacías autocerradas y con el escape exacto de C14N.
// Así el texto que se firma es el mismo que el SRI recalcula al validar.
type xw struct{ b strings.Builder }

// open escribe la etiqueta de apertura. attrs va en pares nombre, valor y
// debe venir en orden C14N: primero xmlns, luego atributos por nombre.
func (w *xw) open(name string, attrs ...string) {
	w.b.WriteByte('<')
	w.b.WriteString(name)
	for i := 0; i+1 < len(attrs); i += 2 {
		w.b.WriteByte(' ')
		w.b.WriteString(attrs[i])
		w.b.WriteString(`="`)
		w.b.WriteString(escAttr(attrs[i+1]))
		w.b.WriteByte('"')
	}
	w.b.WriteByte('>')
}

func (w *xw) close(name string) {
	w.b.WriteString("</")
	w.b.WriteString(name)
	w.b.WriteByte('>')
}

// el escribe un elemento con texto.
func (w *xw) el(name, text string, attrs ...string) {
	w.open(name, attrs...)
	w.b.WriteString(escText(text))
	w.close(name)
}

// opt escribe el elemento solo si tiene texto.
func (w *xw) opt(name, text string) {
	if text != "" {
		w.el(name, text)
	}
}

func (w *xw) raw(s string) { w.b.WriteString(s) }

func (w *xw) String() string { return w.b.String() }

func escText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '\r':
			b.WriteString("&#xD;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func escAttr(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '"':
			b.WriteString("&quot;")
		case '\t':
			b.WriteString("&#x9;")
		case '\n':
			b.WriteString("&#xA;")
		case '\r':
			b.WriteString("&#xD;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Limpiar deja un texto apto para el SRI: una sola línea, sin caracteres de
// control y sin espacios repetidos.
func Limpiar(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) || r == '�' {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}
