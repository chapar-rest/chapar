package codegen

import (
	"strings"
	"testing"

	"github.com/chapar-rest/chapar/internal/domain"
)

func TestQuote(t *testing.T) {
	for _, tt := range []struct{ fn, in, want string }{
		{"str", "a\"b\\c\r\n\t\x00\u2028'é", `"a\"b\\c\r\n\t\u0000\u2028'é"`},
		{"jsStr", `it's "x"`, `'it\'s "x"'`},
		{"kotlinStr", `$a ${b}`, `"\$a \${b}"`},
		{"rubyStr", `#{a} #$b #@c #d`, `"\#{a} \#$b \#@c #d"`},
		{"shell", `it's`, `'it'\''s'`},
		{"pyText", "{\n  \"a\": true\n}", "'''{\n  \"a\": true\n}'''"},
		{"pyText", `a'''b`, `"a'''b"`},
		{"pyText", `a'`, `"a'"`},
		{"pyText", `a\nb`, `"a\\nb"`},
		{"goText", "a\nb", "`a\nb`"},
		{"goText", "a`b", "\"a`b\""},
		{"goText", "a\r\nb", `"a\r\nb"`},
		{"kotlinText", `{"a": 1}`, `"""{"a": 1}"""`},
		{"kotlinText", `$a`, `"\$a"`},
		{"kotlinText", `"a"`, `"\"a\""`},
		{"javaText", "a\n\"b\"\n", "\"a\\n\" +\n            \"\\\"b\\\"\\n\""},
		{"javaText", "", `""`},
		{"rubyText", "it's #{a}\n\\", "'it\\'s #{a}\n\\\\'"},
		{"csText", "a\"b\\\n", "@\"a\"\"b\\\n\""},
		{"jsJSON", `{"a": 1}`, `{"a": 1}`},
		{"jsJSON", `{}, x: evil()`, `'{}, x: evil()'`},
		{"jsBody", `{"a": 1}`, `JSON.stringify({"a": 1})`},
		{"jsBody", `evil()`, `'evil()'`},
	} {
		if got := quoteFuncs[tt.fn].(func(string) string)(tt.in); got != tt.want {
			t.Errorf("%s(%q) = %s, want %s", tt.fn, tt.in, got, tt.want)
		}
	}
}

func TestGenerateRejectsMethodThatIsNotAWord(t *testing.T) {
	spec := postSpec(domain.Body{})
	spec.Method = "GET; echo x"
	for name, generate := range generators(&Service{}) {
		if code, err := generate(spec, nil, nil); err == nil {
			t.Errorf("%s: no error, got:\n%s", name, code)
		}
	}
}

func TestGenerateXMLBody(t *testing.T) {
	for name, generate := range generators(&Service{}) {
		for _, headers := range [][]domain.KeyValue{nil, {{Key: "Content-Type", Value: "text/xml", Enable: true}}} {
			code, err := generate(postSpec(domain.Body{Type: domain.RequestBodyTypeXML, Data: "<a/>"}, headers...), nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(code, "<a/>") {
				t.Errorf("%s: body missing in:\n%s", name, code)
			}
			if headers != nil && (!strings.Contains(code, "text/xml") || strings.Contains(code, "application/xml")) {
				t.Errorf("%s: content type from the headers not used in:\n%s", name, code)
			}
		}
	}
}
