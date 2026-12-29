package codegen

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"text/template"

	"github.com/chapar-rest/chapar/internal/domain"
)

// Values come from the user or from an imported collection, so a template must
// never place one in the code as it is: it could end the string it stands in
// and be run. Each function here returns a complete literal, quotes included.
var quoteFuncs = template.FuncMap{
	"shell":       shellQuote,
	"curlFile":    curlFile,
	"curlEncoded": func(kv domain.KeyValue) string { return shellQuote(url.QueryEscape(kv.Key) + "=" + kv.Value) },
	"curlGlobs":   func(url string) bool { return strings.ContainsAny(url, "[]{}") },

	// str works for Python, Go, Java and C#.
	"str":       func(s string) string { return quote(s, '"') },
	"jsStr":     func(s string) string { return quote(s, '\'') },
	"kotlinStr": func(s string) string { return strings.ReplaceAll(quote(s, '"'), "$", `\$`) },
	"rubyStr":   func(s string) string { return rubyInterpolation.ReplaceAllString(quote(s, '"'), `\#$1`) },

	// The text functions are for bodies, and keep them readable over several
	// lines where the language has a literal that allows it.
	"pyText":     pyText,
	"goText":     goText,
	"jsJSON":     jsJSON,
	"jsBody":     jsBody,
	"kotlinText": kotlinText,
	"javaText":   javaText,
	"rubyText":   rubyText,
	"csText":     func(s string) string { return `@"` + strings.ReplaceAll(s, `"`, `""`) + `"` },
}

var (
	// "#" only starts an interpolation in front of these.
	rubyInterpolation = regexp.MustCompile(`#([{$@])`)

	validMethod = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)
)

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// curlFile is the -F argument for a file. In an unquoted path curl reads ";"
// and "," as the start of its own options.
func curlFile(field domain.FormField) string {
	path := field.Files[0]
	if strings.ContainsAny(path, `;,"\`) {
		path = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(path) + `"`
	}
	return shellQuote(field.Key + "=@" + path)
}

// quote returns a one-line string literal, using only escapes that all the
// target languages share.
func quote(s string, delim rune) string {
	var b strings.Builder
	b.WriteRune(delim)
	for _, r := range s {
		switch {
		case r == delim || r == '\\':
			b.WriteRune('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || (r >= 0x7f && r < 0xa0) || r == 0x2028 || r == 0x2029:
			// Control characters, and the ones some languages end a line at.
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteRune(delim)
	return b.String()
}

// hasControl reports characters that do not survive in a multi-line literal:
// most languages turn "\r\n" in their source into "\n".
func hasControl(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f || r == 0xfeff
	})
}

func pyText(s string) string {
	if hasControl(s) || strings.Contains(s, `\`) || strings.Contains(s, "'''") || strings.HasSuffix(s, "'") {
		return quote(s, '"')
	}
	return "'''" + s + "'''"
}

func goText(s string) string {
	if hasControl(s) || strings.Contains(s, "`") {
		return quote(s, '"')
	}
	return "`" + s + "`"
}

// jsJSON places a JSON body as an object, which is how it reads best, but only
// if it is nothing else than JSON.
func jsJSON(s string) string {
	if !json.Valid([]byte(s)) {
		return quote(s, '\'')
	}
	return s
}

// jsBody is jsJSON for fetch, which only takes a string.
func jsBody(s string) string {
	if !json.Valid([]byte(s)) {
		return quote(s, '\'')
	}
	return "JSON.stringify(" + s + ")"
}

func kotlinText(s string) string {
	if hasControl(s) || strings.Contains(s, "$") || strings.Contains(s, `"""`) || strings.HasSuffix(s, `"`) {
		return strings.ReplaceAll(quote(s, '"'), "$", `\$`)
	}
	return `"""` + s + `"""`
}

// javaText joins one literal per line: a text block would need Java 15 and
// strips indentation.
func javaText(s string) string {
	lines := strings.SplitAfter(s, "\n")
	if len(lines) > 1 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for i, line := range lines {
		lines[i] = quote(line, '"')
	}
	return strings.Join(lines, " +\n            ")
}

func rubyText(s string) string {
	if hasControl(s) {
		return rubyInterpolation.ReplaceAllString(quote(s, '"'), `\#$1`)
	}
	return "'" + strings.NewReplacer(`\`, `\\`, "'", `\'`).Replace(s) + "'"
}

// contentType is the body's media type: the one from the request's headers, or
// else fallback.
func contentType(req *domain.HTTPRequest, fallback string) string {
	for _, h := range req.Headers {
		if isContentType(h) {
			return h.Value
		}
	}
	return fallback
}

func isContentType(h domain.KeyValue) bool {
	return strings.EqualFold(h.Key, "Content-Type")
}
