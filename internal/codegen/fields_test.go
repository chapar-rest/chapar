package codegen

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/chapar-rest/chapar/internal/domain"
)

type generateFunc func(*domain.HTTPRequestSpec, []domain.KeyValue, *domain.Auth) (string, error)

func generators(svc *Service) map[string]generateFunc {
	return map[string]generateFunc{
		"curl":   svc.GenerateCurlCommand,
		"python": svc.GeneratePythonRequest,
		"go":     svc.GenerateGoRequest,
		"axios":  svc.GenerateAxiosCommand,
		"fetch":  svc.GenerateFetchCommand,
		"kotlin": svc.GenerateKotlinOkHttpCommand,
		"java":   svc.GenerateJavaOkHttpCommand,
		"ruby":   svc.GenerateRubyNetHttpCommand,
		"dotnet": svc.GenerateDotNetHttpClientCommand,
	}
}

// hostile tries to end the string it is placed in, or to be expanded by it.
const hostile = "'\"`\\ $HOME $(echo x) ${1+1} #{1+1} \\u0041 ''' \"\"\" end\"\\"

func textField(key, value string) domain.FormField {
	return domain.FormField{Type: domain.FormFieldTypeText, Key: key, Value: value, Enable: true}
}

func fileField(key string, files ...string) domain.FormField {
	return domain.FormField{Type: domain.FormFieldTypeFile, Key: key, Files: files, Enable: true}
}

func formBody(fields ...domain.FormField) domain.Body {
	return domain.Body{Type: domain.RequestBodyTypeFormData, FormData: domain.FormData{Fields: fields}}
}

func postSpec(body domain.Body, headers ...domain.KeyValue) *domain.HTTPRequestSpec {
	return &domain.HTTPRequestSpec{
		Method:  domain.RequestMethodPOST,
		URL:     "https://api.example.com/users",
		Request: &domain.HTTPRequest{Headers: headers, Body: body},
	}
}

// mixedForm has every shape that needs separating: a file before a text field,
// several files in one field, a second file field, and disabled fields in the
// middle and at the end.
func mixedForm() domain.Body {
	off := textField("disabled-field", "x")
	off.Enable = false
	return formBody(
		fileField("one", "/tmp/a.txt"),
		textField("name", "test"),
		off,
		fileField("many", "/tmp/b.txt", "/tmp/c.txt"),
		fileField("empty"),
		off,
	)
}

func TestGenerateEmitsOnlyEnabledItems(t *testing.T) {
	headers := []domain.KeyValue{
		{Key: "X-On", Value: "1", Enable: true},
		{Key: "disabled-header", Value: "1"},
	}
	urlEncoded := domain.Body{Type: domain.RequestBodyTypeUrlencoded, URLEncoded: []domain.KeyValue{
		{Key: "tag", Value: "first", Enable: true},
		{Key: "tag", Value: "second", Enable: true},
		{Key: "disabled-field", Value: "x"},
	}}

	for name, generate := range generators(&Service{}) {
		t.Run(name, func(t *testing.T) {
			for _, tt := range []struct {
				body domain.Body
				want []string
			}{
				{mixedForm(), []string{"X-On", "one", "/tmp/a.txt", "name", "test", "many", "/tmp/b.txt", "/tmp/c.txt"}},
				{urlEncoded, []string{"X-On", "tag", "first", "second"}},
			} {
				code, err := generate(postSpec(tt.body, headers...), nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				for _, want := range tt.want {
					if !strings.Contains(code, want) {
						t.Errorf("%s: missing %q in:\n%s", tt.body.Type, want, code)
					}
				}
				if strings.Contains(code, "disabled-") {
					t.Errorf("%s: disabled item emitted in:\n%s", tt.body.Type, code)
				}
			}
		})
	}
}

// A multipart content type set by hand has no boundary, so it must give way to
// the one the generated code computes.
func TestGenerateFormDataDropsManualContentType(t *testing.T) {
	header := domain.KeyValue{Key: "content-type", Value: "multipart/form-data; manual", Enable: true}
	for name, generate := range generators(&Service{}) {
		code, err := generate(postSpec(mixedForm(), header), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(code, "manual") {
			t.Errorf("%s: manual content type emitted in:\n%s", name, code)
		}
	}
}

func TestGenerateDoesNotChangeRequest(t *testing.T) {
	spec := postSpec(mixedForm(), domain.KeyValue{Key: "X-Off", Value: "1"})
	want := spec.Clone()
	for name, generate := range generators(&Service{}) {
		if _, err := generate(spec, nil, nil); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(spec, want) {
			t.Fatalf("%s changed the request it was given", name)
		}
	}
}

// Runs the command in a real shell, with curl replaced by a function that
// prints its arguments, to see exactly what curl would be given.
func TestGenerateCurlCommandArguments(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh available")
	}
	base := []string{"-X", "POST", "https://api.example.com/users"}
	tests := []struct {
		name    string
		body    domain.Body
		headers []domain.KeyValue
		want    []string
	}{
		{name: "no body", body: domain.Body{Type: domain.RequestBodyTypeNone}},
		{name: "empty form", body: formBody()},
		{
			name: "mixed form", body: mixedForm(),
			want: []string{"-F", "one=@/tmp/a.txt", "--form-string", "name=test", "-F", "many=@/tmp/b.txt", "-F", "many=@/tmp/c.txt"},
		},
		{
			name: "mixed form with headers", body: mixedForm(),
			headers: []domain.KeyValue{{Key: "X-On", Value: "1", Enable: true}, {Key: "X-Off", Value: "1"}},
			want:    []string{"-H", "X-On: 1", "-F", "one=@/tmp/a.txt", "--form-string", "name=test", "-F", "many=@/tmp/b.txt", "-F", "many=@/tmp/c.txt"},
		},
		{
			name: "body ending in a backslash", body: domain.Body{Type: domain.RequestBodyTypeText, Data: `a\`},
			want: []string{"--data-raw", `a\`},
		},
		{
			name:    "hostile values",
			body:    formBody(textField("it's", hostile), fileField("f", `/tmp/a;b,"c".txt`)),
			headers: []domain.KeyValue{{Key: "X-On", Value: hostile, Enable: true}},
			want:    []string{"-H", "X-On: " + hostile, "--form-string", "it's=" + hostile, "-F", `f=@"/tmp/a;b,\"c\".txt"`},
		},
		{
			name: "hostile body", body: domain.Body{Type: domain.RequestBodyTypeXML, Data: "@" + hostile},
			want: []string{"--data-raw", "@" + hostile},
		},
		{
			name: "hostile urlencoded",
			body: domain.Body{Type: domain.RequestBodyTypeUrlencoded, URLEncoded: []domain.KeyValue{{Key: "a=b", Value: hostile, Enable: true}}},
			want: []string{"--data-urlencode", "a%3Db=" + hostile},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, err := (&Service{}).GenerateCurlCommand(postSpec(tt.body, tt.headers...), nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command(sh, "-c", `curl() { printf '%s\n' "$@"; }`+"\n"+code).CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s\n%s", err, out, code)
			}
			got := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
			want := append(append([]string{}, base...), tt.want...)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("curl arguments = %q, want %q\n%s", got, want, code)
			}
		})
	}
}

// Type checks the generated program, which catches unused imports and
// redeclared variables.
func TestGenerateGoRequestCompiles(t *testing.T) {
	fset := token.NewFileSet()
	conf := types.Config{Importer: importer.ForCompiler(fset, "source", nil)}
	for name, body := range map[string]domain.Body{
		"none":       {Type: domain.RequestBodyTypeNone},
		"json":       {Type: domain.RequestBodyTypeJSON, Data: `{"a": 1}`},
		"text":       {Type: domain.RequestBodyTypeText, Data: "hello"},
		"binary":     {Type: domain.RequestBodyTypeBinary, BinaryFilePath: "/tmp/a.txt"},
		"urlencoded": {Type: domain.RequestBodyTypeUrlencoded, URLEncoded: []domain.KeyValue{{Key: "a", Value: "b", Enable: true}}},
		"text form":  formBody(textField("a", "b")),
		"mixed form": mixedForm(),
		"xml":        {Type: domain.RequestBodyTypeXML, Data: "<a>" + hostile + "</a>"},
		"hostile":    formBody(textField(hostile, hostile), fileField(hostile, hostile)),
	} {
		t.Run(name, func(t *testing.T) {
			code, err := (&Service{}).GenerateGoRequest(postSpec(body), nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			file, err := parser.ParseFile(fset, name+".go", code, 0)
			if err != nil {
				t.Fatalf("%v\n%s", err, code)
			}
			if _, err := conf.Check("main", fset, []*ast.File{file}, nil); err != nil {
				t.Errorf("%v\n%s", err, code)
			}
		})
	}
}
