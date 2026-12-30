package main

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// fold quita acentos y mayúsculas para comparar nombres.
func fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// matches comprueba que todas las palabras de query aparecen en alguno de los campos.
func matches(query string, fields ...string) bool {
	hay := fold(strings.Join(fields, " "))
	if d := digits(query); len(d) >= 6 && strings.Contains(digits(hay), d) {
		return true
	}
	for _, w := range strings.Fields(fold(query)) {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

func digits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

func prettyJID(jid string) string {
	user, server, _ := strings.Cut(jid, "@")
	switch server {
	case "s.whatsapp.net":
		return "+" + user
	case "lid":
		return "Contacto sin número (" + user + ")"
	case "g.us":
		return "Grupo sin nombre"
	}
	return jid
}

// visible hace evidentes los caracteres de control y de cambio de dirección, que
// podrían usarse para que un texto se lea distinto de lo que es.
func visible(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
			return '�'
		}
		return r
	}, s)
}

func oneLine(s string) string { return strings.Join(strings.Fields(visible(s)), " ") }
