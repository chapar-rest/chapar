package codegen

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"text/template"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	"github.com/chapar-rest/chapar/internal/domain"
	"github.com/chapar-rest/chapar/internal/variables"
)

var DefaultService = New()

type Service struct {
	currentEnvironment *domain.Environment
}

func New() *Service {
	return &Service{}
}

func (svc *Service) OnActiveEnvironmentChange(env *domain.Environment) {
	svc.currentEnvironment = env
}

func (svc *Service) applyVariables(req *domain.HTTPRequestSpec, collectionHeaders []domain.KeyValue, collectionAuth *domain.Auth) *domain.HTTPRequestSpec {
	vars := variables.GetVariables()
	r := req.Clone()

	// apply headers from collection
	r.Request.Headers = domain.MergeHeaders(collectionHeaders, r.Request.Headers)

	if collectionAuth != nil && collectionAuth.Type != domain.AuthTypeNone && r.Request.Auth.Type == domain.AuthTypeInherit {
		r.Request.Auth = *collectionAuth
	}

	r.RenderParams()
	variables.ApplyToHTTPRequest(vars, r)

	if r.Method == "" {
		r.Method = domain.RequestMethodGET
	}

	if svc.currentEnvironment != nil {
		variables.ApplyToEnv(vars, &svc.currentEnvironment.Spec)
		svc.currentEnvironment.ApplyToHTTPRequest(r)
	}

	// Apply authentication to headers for code generation
	svc.applyAuthToHeaders(r)

	keepSendable(r.Request)

	return r
}

// keepSendable reduces the request to what would actually be sent, so the
// templates can emit every item they are given: disabled items are dropped, and
// a file field with several files becomes one field per file, each holding
// exactly one path, the way the request itself is sent.
func keepSendable(req *domain.HTTPRequest) {
	req.Headers = enabledOnly(req.Headers)
	req.Body.URLEncoded = enabledOnly(req.Body.URLEncoded)

	var fields []domain.FormField
	for _, field := range req.Body.FormData.Fields {
		if !field.Enable {
			continue
		}
		if field.Type != domain.FormFieldTypeFile {
			fields = append(fields, field)
			continue
		}
		for _, file := range field.Files {
			single := field
			single.Files = []string{file}
			fields = append(fields, single)
		}
	}
	req.Body.FormData.Fields = fields

	// The multipart content type carries a boundary only the generated code
	// knows, so one set by hand would make the body unreadable.
	if req.Body.Type == domain.RequestBodyTypeFormData {
		req.Headers = slices.DeleteFunc(req.Headers, isContentType)
	}
}

func enabledOnly(items []domain.KeyValue) []domain.KeyValue {
	var enabled []domain.KeyValue
	for _, item := range items {
		if item.Enable {
			enabled = append(enabled, item)
		}
	}
	return enabled
}

func (svc *Service) applyAuthToHeaders(req *domain.HTTPRequestSpec) {
	if req.Request.Auth == (domain.Auth{}) {
		return
	}

	switch req.Request.Auth.Type {
	case domain.AuthTypeToken:
		if req.Request.Auth.TokenAuth != nil && req.Request.Auth.TokenAuth.Token != "" {
			// Check if Authorization header already exists
			hasAuthHeader := false
			for i, h := range req.Request.Headers {
				if h.Key == "Authorization" {
					req.Request.Headers[i].Value = "Bearer " + req.Request.Auth.TokenAuth.Token
					req.Request.Headers[i].Enable = true
					hasAuthHeader = true
					break
				}
			}
			if !hasAuthHeader {
				req.Request.Headers = append(req.Request.Headers, domain.KeyValue{
					Key:    "Authorization",
					Value:  "Bearer " + req.Request.Auth.TokenAuth.Token,
					Enable: true,
				})
			}
		}
	case domain.AuthTypeBasic:
		if req.Request.Auth.BasicAuth != nil &&
			req.Request.Auth.BasicAuth.Username != "" &&
			req.Request.Auth.BasicAuth.Password != "" {
			// For basic auth, we'll add a comment in templates since the encoding varies by language
			// Add as a custom header with the credentials
			basicAuthValue := req.Request.Auth.BasicAuth.Username + ":" + req.Request.Auth.BasicAuth.Password
			hasAuthHeader := false
			for i, h := range req.Request.Headers {
				if h.Key == "Authorization" {
					req.Request.Headers[i].Value = "Basic " + basicAuthValue
					req.Request.Headers[i].Enable = true
					hasAuthHeader = true
					break
				}
			}
			if !hasAuthHeader {
				req.Request.Headers = append(req.Request.Headers, domain.KeyValue{
					Key:    "Authorization",
					Value:  "Basic " + basicAuthValue,
					Enable: true,
				})
			}
		}
	case domain.AuthTypeAPIKey:
		if req.Request.Auth.APIKeyAuth != nil &&
			req.Request.Auth.APIKeyAuth.Key != "" &&
			req.Request.Auth.APIKeyAuth.Value != "" {
			// Add API key as custom header
			hasHeader := false
			for i, h := range req.Request.Headers {
				if h.Key == req.Request.Auth.APIKeyAuth.Key {
					req.Request.Headers[i].Value = req.Request.Auth.APIKeyAuth.Value
					req.Request.Headers[i].Enable = true
					hasHeader = true
					break
				}
			}
			if !hasHeader {
				req.Request.Headers = append(req.Request.Headers, domain.KeyValue{
					Key:    req.Request.Auth.APIKeyAuth.Key,
					Value:  req.Request.Auth.APIKeyAuth.Value,
					Enable: true,
				})
			}
		}
	}
}

func (svc *Service) generate(codeTmpl string, reqSpec *domain.HTTPRequestSpec, collectionHeaders []domain.KeyValue, collectionAuth *domain.Auth) (string, error) {
	req := svc.applyVariables(reqSpec, collectionHeaders, collectionAuth)

	// The method becomes a bare word in most languages, so it can't be quoted.
	if !validMethod.MatchString(req.Method) {
		return "", fmt.Errorf("%q is not a valid request method", req.Method)
	}

	// Parse and execute the template
	tmpl, err := template.New("code-template").Funcs(template.FuncMap{
		"hasFiles": func(fields []domain.FormField) bool {
			return slices.ContainsFunc(fields, func(f domain.FormField) bool {
				return f.Type == domain.FormFieldTypeFile
			})
		},
		"lower": strings.ToLower,
		"titleize": func(s string) string {
			return cases.Title(language.English).String(strings.ToLower(s))
		},
		"contentType":   contentType,
		"isContentType": isContentType,
	}).Funcs(quoteFuncs).Parse(codeTmpl)
	if err != nil {
		return "", err
	}

	var buf bytes.Buffer
	if err = tmpl.Execute(&buf, req); err != nil {
		return "", err
	}
	return strings.TrimSpace(buf.String()) + "\n", nil
}

func (svc *Service) GeneratePythonRequest(reqSpec *domain.HTTPRequestSpec, collectionHeaders []domain.KeyValue, collectionAuth *domain.Auth) (string, error) {
	// Define a Go template to generate the Python `requests` code
	const pythonTemplate = `import requests

url = {{ str .URL }}

headers = {
{{- range $i, $header := .Request.Headers }}
     {{ str .Key }}: {{ str .Value }},
{{- end }}
}

{{- if or (eq .Request.Body.Type "json") (eq .Request.Body.Type "text") (eq .Request.Body.Type "xml") }}
data = {{ pyText .Request.Body.Data }}.encode("utf-8")
{{- else if eq .Request.Body.Type "formData" }}
files = [
{{- range .Request.Body.FormData.Fields }}
	{{- if eq .Type "file" }}
    ({{ str .Key }}, open({{ str (index .Files 0) }}, "rb")),
	{{- else }}
    ({{ str .Key }}, (None, {{ str .Value }})),
	{{- end }}
{{- end }}
]
{{- else if eq .Request.Body.Type "urlencoded" }}
data = [
{{- range .Request.Body.URLEncoded }}
    ({{ str .Key }}, {{ str .Value }}),
{{- end }}
]
{{- else if eq .Request.Body.Type "binary" }}
with open({{ str .Request.Body.BinaryFilePath }}, "rb") as f:
    data = f.read()
{{- else }}
data = None
{{- end }}

response = requests.{{ .Method | lower }}(
    url, headers=headers,
{{- if eq .Request.Body.Type "formData" }}
    files=files
{{- else }}
    data=data
{{- end }}
)

print(response.status_code)
print(response.text)
`

	return svc.generate(pythonTemplate, reqSpec, collectionHeaders, collectionAuth)
}

func (svc *Service) GenerateCurlCommand(reqSpec *domain.HTTPRequestSpec, collectionHeaders []domain.KeyValue, collectionAuth *domain.Auth) (string, error) {
	// Define a Go template to generate the `curl` command
	//
	// Every argument brings its own leading line continuation, so none depends
	// on what comes before or after it.
	const curlTemplate = `{{- if eq .Method "HEAD" }}curl --head {{ shell .URL }}{{- else }}curl -X {{ .Method }} {{ shell .URL }}{{- end }}
{{- if curlGlobs .URL }} \
    --globoff
{{- end }}
{{- range .Request.Headers }} \
    -H {{ shell (print .Key ": " .Value) }}
{{- end }}
{{- if or (eq .Request.Body.Type "json") (eq .Request.Body.Type "text") (eq .Request.Body.Type "xml") }} \
    --data-raw {{ shell .Request.Body.Data }}
{{- else if eq .Request.Body.Type "formData" }}
	{{- range .Request.Body.FormData.Fields }}
		{{- if eq .Type "file" }} \
    -F {{ curlFile . }}
		{{- else }} \
    --form-string {{ shell (print .Key "=" .Value) }}
		{{- end }}
	{{- end }}
{{- else if eq .Request.Body.Type "binary" }} \
    --data-binary {{ shell (print "@" .Request.Body.BinaryFilePath) }}
{{- else if eq .Request.Body.Type "urlencoded" }}
	{{- range .Request.Body.URLEncoded }} \
    --data-urlencode {{ curlEncoded . }}
	{{- end }}
{{- end }}
`

	return svc.generate(curlTemplate, reqSpec, collectionHeaders, collectionAuth)
}

func (svc *Service) GenerateGoRequest(reqSpec *domain.HTTPRequestSpec, collectionHeaders []domain.KeyValue, collectionAuth *domain.Auth) (string, error) {
	const goTemplate = `package main

import (
{{- if eq .Request.Body.Type "formData" }}
	"bytes"
{{- end }}
	"fmt"
	"io"
{{- if eq .Request.Body.Type "formData" }}
	"mime/multipart"
{{- end }}
	"net/http"
{{- if eq .Request.Body.Type "urlencoded" }}
	"net/url"
{{- end }}
{{- if eq .Request.Body.Type "binary" }}
	"os"
{{- else if and (eq .Request.Body.Type "formData") (hasFiles .Request.Body.FormData.Fields) }}
	"os"
	"path/filepath"
{{- end }}
{{- if or (eq .Request.Body.Type "json") (eq .Request.Body.Type "text") (eq .Request.Body.Type "xml") (eq .Request.Body.Type "urlencoded") }}
	"strings"
{{- end }}
)

func main() {
	  requestURL := {{ str .URL }}

      {{- if or (eq .Request.Body.Type "json") (eq .Request.Body.Type "text") (eq .Request.Body.Type "xml") }}
	  payload := strings.NewReader({{ goText .Request.Body.Data }})
	  {{- else if eq .Request.Body.Type "formData" }}
	  payload := &bytes.Buffer{}
	  writer := multipart.NewWriter(payload)
	  {{- range .Request.Body.FormData.Fields }}
	  	{{- if eq .Type "file" }}
	  {
		  file, err := os.Open({{ str (index .Files 0) }})
		  if err != nil {
			  fmt.Println(err)
			  return
		  }
		  defer file.Close()

		  part, err := writer.CreateFormFile({{ str .Key }}, filepath.Base({{ str (index .Files 0) }}))
		  if err != nil {
			  fmt.Println(err)
			  return
		  }

		  if _, err := io.Copy(part, file); err != nil {
			  fmt.Println(err)
			  return
		  }
	  }
	  	{{- else }}
	  _ = writer.WriteField({{ str .Key }}, {{ str .Value }})
	  	{{- end }}
	  {{- end }}
	  if err := writer.Close(); err != nil {
	  	  fmt.Println(err)
	  	  return
	  }
	  {{- else if eq .Request.Body.Type "urlencoded" }}
	  data := url.Values{}
	  {{- range $i, $field := .Request.Body.URLEncoded }}
	  data.Add({{ str $field.Key }}, {{ str $field.Value }})
	  {{- end }}
	  payload := strings.NewReader(data.Encode())
	  {{- else if eq .Request.Body.Type "binary" }}
	  file, err := os.Open({{ str .Request.Body.BinaryFilePath }})
	  if err != nil {
	  	  fmt.Println(err)
	  	  return
	  }
	  defer file.Close()
	  payload := file
	  {{- else }}
	  var payload io.Reader = nil
	  {{- end }}
	  client := &http.Client{}

	  req, err := http.NewRequest({{ str .Method }}, requestURL, payload)
	  if err != nil {
	  	  fmt.Println(err)
	  	  return
      }
{{- range $i, $header := .Request.Headers }}
	  req.Header.Add({{ str $header.Key }}, {{ str $header.Value }})
{{- end }}
{{- if eq .Request.Body.Type "formData" }}
	  req.Header.Set("Content-Type", writer.FormDataContentType())
{{- else if eq .Request.Body.Type "urlencoded" }}
	  req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
{{- end }}

	  res, err := client.Do(req)
	  if err != nil {
	  	  fmt.Println(err)
	  	  return
      }
	  defer res.Body.Close()
		
	  body, err := io.ReadAll(res.Body)
	  if err != nil {
	  	  fmt.Println(err)
	  	  return
	  }
	  fmt.Println(string(body))
}`

	return svc.generate(goTemplate, reqSpec, collectionHeaders, collectionAuth)
}

func (svc *Service) GenerateAxiosCommand(reqSpec *domain.HTTPRequestSpec, collectionHeaders []domain.KeyValue, collectionAuth *domain.Auth) (string, error) {
	const axiosTemplate = `const axios = require('axios');
{{- if eq .Request.Body.Type "formData" }}
const FormData = require('form-data');
const fs = require('fs');
{{- else if eq .Request.Body.Type "binary" }}
const fs = require('fs');
{{- end }}

{{- if eq .Request.Body.Type "formData" }}
const formData = new FormData();
{{- range $i, $field := .Request.Body.FormData.Fields }}
		{{- if eq $field.Type "file" }}
			{{- range $j, $file := $field.Files }}
formData.append({{ jsStr $field.Key }}, fs.createReadStream({{ jsStr $file }}));
			{{- end }}
		{{- else }}
formData.append({{ jsStr $field.Key }}, {{ jsStr $field.Value }});
		{{- end }}
{{- end }}
{{- end }}

axios({
    method: {{ jsStr .Method }},
    url: {{ jsStr .URL }},
    {{- if or .Request.Headers (eq .Request.Body.Type "formData") }}
    headers: {
        {{- range $i, $header := .Request.Headers }}
        {{ jsStr $header.Key }}: {{ jsStr $header.Value }},
        {{- end }}
		{{- if eq .Request.Body.Type "formData" }}
        ...formData.getHeaders(),
		{{- end }}
    },
    {{- end }}
    {{- if eq .Request.Body.Type "json" }}
    data: {{ jsJSON .Request.Body.Data }},
    {{- else if or (eq .Request.Body.Type "text") (eq .Request.Body.Type "xml") }}
    data: {{ jsStr .Request.Body.Data }},
    {{- else if eq .Request.Body.Type "formData" }}
    data: formData,
    {{- else if eq .Request.Body.Type "urlencoded" }}
    data: new URLSearchParams([
		{{- range $i, $field := .Request.Body.URLEncoded }}
        [{{ jsStr $field.Key }}, {{ jsStr $field.Value }}],
		{{- end }}
    ]),
    {{- else if eq .Request.Body.Type "binary" }}
    data: fs.readFileSync({{ jsStr .Request.Body.BinaryFilePath }}),
    {{- end }}
}).then(response => {
    console.log(response.status);
    console.log(response.data);
}).catch(error => {
    console.error(error.message);
});
`
	return svc.generate(axiosTemplate, reqSpec, collectionHeaders, collectionAuth)
}

func (svc *Service) GenerateFetchCommand(reqSpec *domain.HTTPRequestSpec, collectionHeaders []domain.KeyValue, collectionAuth *domain.Auth) (string, error) {
	const fetchTemplate = `{{- if eq .Request.Body.Type "formData" }}
const fs = require('fs');
const path = require('path');

const formData = new FormData();
{{- range $i, $field := .Request.Body.FormData.Fields }}
		{{- if eq $field.Type "file" }}
			{{- range $j, $file := $field.Files }}
formData.append({{ jsStr $field.Key }}, new Blob([fs.readFileSync({{ jsStr $file }})]), path.basename({{ jsStr $file }}));
			{{- end }}
		{{- else }}
formData.append({{ jsStr $field.Key }}, {{ jsStr $field.Value }});
		{{- end }}
{{- end }}

{{- else if eq .Request.Body.Type "binary" }}
const fs = require('fs');
const binaryData = fs.readFileSync({{ jsStr .Request.Body.BinaryFilePath }});

{{- end }}
fetch({{ jsStr .URL }}, {
    method: {{ jsStr .Method }},
    {{- if .Request.Headers }}
    headers: {
        {{- range $i, $header := .Request.Headers }}
        {{ jsStr $header.Key }}: {{ jsStr $header.Value }},
        {{- end }}
    },
    {{- end }}
    {{- if eq .Request.Body.Type "json" }}
    body: {{ jsBody .Request.Body.Data }},
    {{- else if or (eq .Request.Body.Type "text") (eq .Request.Body.Type "xml") }}
    body: {{ jsStr .Request.Body.Data }},
    {{- else if eq .Request.Body.Type "formData" }}
    body: formData,
    {{- else if eq .Request.Body.Type "urlencoded" }}
    body: new URLSearchParams([
		{{- range $i, $field := .Request.Body.URLEncoded }}
        [{{ jsStr $field.Key }}, {{ jsStr $field.Value }}],
		{{- end }}
    ]),
    {{- else if eq .Request.Body.Type "binary" }}
    body: binaryData,
    {{- end }}
})
.then(response => {
    console.log('Status:', response.status);
    return response.text();
})
.then(data => console.log(data))
.catch(error => console.error(error));
`
	return svc.generate(fetchTemplate, reqSpec, collectionHeaders, collectionAuth)
}

func (svc *Service) GenerateKotlinOkHttpCommand(reqSpec *domain.HTTPRequestSpec, collectionHeaders []domain.KeyValue, collectionAuth *domain.Auth) (string, error) {
	const kotlinTemplate = `import okhttp3.*
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody.Companion.asRequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import java.io.File
import java.io.IOException

val client = OkHttpClient()

{{- if eq .Request.Body.Type "json" }}
val requestBody = {{ kotlinText .Request.Body.Data }}.toRequestBody({{ kotlinStr (contentType .Request "application/json") }}.toMediaType())
{{- else if eq .Request.Body.Type "text" }}
val requestBody = {{ kotlinText .Request.Body.Data }}.toRequestBody({{ kotlinStr (contentType .Request "text/plain") }}.toMediaType())
{{- else if eq .Request.Body.Type "xml" }}
val requestBody = {{ kotlinText .Request.Body.Data }}.toRequestBody({{ kotlinStr (contentType .Request "application/xml") }}.toMediaType())
{{- else if eq .Request.Body.Type "formData" }}
val requestBody = MultipartBody.Builder()
    .setType(MultipartBody.FORM)
	{{- range $i, $field := .Request.Body.FormData.Fields }}
			{{- if eq $field.Type "file" }}
				{{- range $j, $file := $field.Files }}
    .addFormDataPart({{ kotlinStr $field.Key }}, File({{ kotlinStr $file }}).name, File({{ kotlinStr $file }}).asRequestBody("application/octet-stream".toMediaType()))
				{{- end }}
			{{- else }}
    .addFormDataPart({{ kotlinStr $field.Key }}, {{ kotlinStr $field.Value }})
			{{- end }}
	{{- end }}
    .build()
{{- else if eq .Request.Body.Type "urlencoded" }}
val requestBody = FormBody.Builder()
	{{- range $i, $field := .Request.Body.URLEncoded }}
    .add({{ kotlinStr $field.Key }}, {{ kotlinStr $field.Value }})
	{{- end }}
    .build()
{{- else if eq .Request.Body.Type "binary" }}
val requestBody = File({{ kotlinStr .Request.Body.BinaryFilePath }}).asRequestBody({{ kotlinStr (contentType .Request "application/octet-stream") }}.toMediaType())
{{- else }}
val requestBody = null
{{- end }}

val request = Request.Builder()
    .url({{ kotlinStr .URL }})
    .method({{ kotlinStr .Method }}, requestBody)
    {{- range $i, $header := .Request.Headers }}
    .addHeader({{ kotlinStr $header.Key }}, {{ kotlinStr $header.Value }})
    {{- end }}
    .build()

client.newCall(request).enqueue(object : Callback {
    override fun onFailure(call: Call, e: IOException) {
        e.printStackTrace()
    }

    override fun onResponse(call: Call, response: Response) {
        println("Status: ${response.code}")
        response.body?.string()?.let { println(it) }
    }
})
`
	return svc.generate(kotlinTemplate, reqSpec, collectionHeaders, collectionAuth)
}

func (svc *Service) GenerateJavaOkHttpCommand(reqSpec *domain.HTTPRequestSpec, collectionHeaders []domain.KeyValue, collectionAuth *domain.Auth) (string, error) {
	const javaTemplate = `import okhttp3.*;
import java.io.File;
import java.io.IOException;

public class ApiRequest {
    public static void main(String[] args) {
        OkHttpClient client = new OkHttpClient();

        {{- if eq .Request.Body.Type "json" }}
        RequestBody requestBody = RequestBody.create(
            {{ javaText .Request.Body.Data }},
            MediaType.parse({{ str (contentType .Request "application/json") }})
        );
        {{- else if eq .Request.Body.Type "text" }}
        RequestBody requestBody = RequestBody.create(
            {{ javaText .Request.Body.Data }},
            MediaType.parse({{ str (contentType .Request "text/plain") }})
        );
        {{- else if eq .Request.Body.Type "xml" }}
        RequestBody requestBody = RequestBody.create(
            {{ javaText .Request.Body.Data }},
            MediaType.parse({{ str (contentType .Request "application/xml") }})
        );
        {{- else if eq .Request.Body.Type "formData" }}
        MultipartBody.Builder formBuilder = new MultipartBody.Builder()
            .setType(MultipartBody.FORM);
		{{- range $i, $field := .Request.Body.FormData.Fields }}
				{{- if eq $field.Type "file" }}
					{{- range $j, $file := $field.Files }}
        formBuilder.addFormDataPart({{ str $field.Key }}, 
            new File({{ str $file }}).getName(),
            RequestBody.create(new File({{ str $file }}), MediaType.parse("application/octet-stream"))
        );
					{{- end }}
				{{- else }}
        formBuilder.addFormDataPart({{ str $field.Key }}, {{ str $field.Value }});
				{{- end }}
		{{- end }}
        RequestBody requestBody = formBuilder.build();
        {{- else if eq .Request.Body.Type "urlencoded" }}
        FormBody.Builder formBuilder = new FormBody.Builder();
		{{- range $i, $field := .Request.Body.URLEncoded }}
        formBuilder.add({{ str $field.Key }}, {{ str $field.Value }});
		{{- end }}
        RequestBody requestBody = formBuilder.build();
        {{- else if eq .Request.Body.Type "binary" }}
        RequestBody requestBody = RequestBody.create(
            new File({{ str .Request.Body.BinaryFilePath }}),
            MediaType.parse({{ str (contentType .Request "application/octet-stream") }})
        );
        {{- else }}
        RequestBody requestBody = null;
        {{- end }}

        Request request = new Request.Builder()
            .url({{ str .URL }})
            .method({{ str .Method }}, requestBody)
			{{- range $i, $header := .Request.Headers }}
            .addHeader({{ str $header.Key }}, {{ str $header.Value }})
            {{- end }}
            .build();

        client.newCall(request).enqueue(new Callback() {
            @Override
            public void onFailure(Call call, IOException e) {
                e.printStackTrace();
            }

            @Override
            public void onResponse(Call call, Response response) throws IOException {
                System.out.println("Status: " + response.code());
                System.out.println(response.body().string());
            }
        });
    }
}
`
	return svc.generate(javaTemplate, reqSpec, collectionHeaders, collectionAuth)
}

func (svc *Service) GenerateRubyNetHttpCommand(reqSpec *domain.HTTPRequestSpec, collectionHeaders []domain.KeyValue, collectionAuth *domain.Auth) (string, error) {
	const rubyTemplate = `require 'net/http'
require 'uri'

uri = URI.parse({{ rubyStr .URL }})
http = Net::HTTP.new(uri.host, uri.port)
http.use_ssl = uri.scheme == "https"

request = Net::HTTP::{{ .Method | titleize }}.new(uri.request_uri)

{{- range $i, $header := .Request.Headers }}
request[{{ rubyStr $header.Key }}] = {{ rubyStr $header.Value }}
{{- end }}

{{- if eq .Request.Body.Type "json" }}
request.body = {{ rubyText .Request.Body.Data }}
request["Content-Type"] = {{ rubyStr (contentType .Request "application/json") }}
{{- else if eq .Request.Body.Type "text" }}
request.body = {{ rubyText .Request.Body.Data }}
request["Content-Type"] = {{ rubyStr (contentType .Request "text/plain") }}
{{- else if eq .Request.Body.Type "xml" }}
request.body = {{ rubyText .Request.Body.Data }}
request["Content-Type"] = {{ rubyStr (contentType .Request "application/xml") }}
{{- else if eq .Request.Body.Type "urlencoded" }}
request.set_form_data([
	{{- range $i, $field := .Request.Body.URLEncoded }}
  [{{ rubyStr $field.Key }}, {{ rubyStr $field.Value }}],
	{{- end }}
])
{{- else if eq .Request.Body.Type "binary" }}
request.body = File.read({{ rubyStr .Request.Body.BinaryFilePath }})
request["Content-Type"] = {{ rubyStr (contentType .Request "application/octet-stream") }}
{{- else if eq .Request.Body.Type "formData" }}
request.set_form([
	{{- range .Request.Body.FormData.Fields }}
		{{- if eq .Type "file" }}
  [{{ rubyStr .Key }}, File.open({{ rubyStr (index .Files 0) }}, "rb")],
		{{- else }}
  [{{ rubyStr .Key }}, {{ rubyStr .Value }}],
		{{- end }}
	{{- end }}
], "multipart/form-data")
{{- end }}

response = http.request(request)
puts "Response code: #{response.code}"
puts "Response body: #{response.body}"
`

	return svc.generate(rubyTemplate, reqSpec, collectionHeaders, collectionAuth)
}

func (svc *Service) GenerateDotNetHttpClientCommand(reqSpec *domain.HTTPRequestSpec, collectionHeaders []domain.KeyValue, collectionAuth *domain.Auth) (string, error) {
	const dotNetTemplate = `using System;
using System.IO;
using System.Net.Http;
using System.Net.Http.Headers;
using System.Text;
using System.Threading.Tasks;
{{- if eq .Request.Body.Type "urlencoded" }}
using System.Collections.Generic;
{{- end }}

public class Program {
    private static readonly HttpClient client = new HttpClient();

    public static async Task Main(string[] args) {
        var url = {{ str .URL }};
        var request = new HttpRequestMessage(HttpMethod.{{ .Method | titleize }}, url);
        
        {{- range $i, $header := .Request.Headers }}
		{{- if not (isContentType $header) }}
        request.Headers.Add({{ str $header.Key }}, {{ str $header.Value }});
		{{- end }}
        {{- end }}
        
        {{- if eq .Request.Body.Type "json" }}
        request.Content = new StringContent({{ csText .Request.Body.Data }}, Encoding.UTF8);
        request.Content.Headers.ContentType = MediaTypeHeaderValue.Parse({{ str (contentType .Request "application/json") }});
        {{- else if eq .Request.Body.Type "text" }}
        request.Content = new StringContent({{ csText .Request.Body.Data }}, Encoding.UTF8);
        request.Content.Headers.ContentType = MediaTypeHeaderValue.Parse({{ str (contentType .Request "text/plain") }});
        {{- else if eq .Request.Body.Type "xml" }}
        request.Content = new StringContent({{ csText .Request.Body.Data }}, Encoding.UTF8);
        request.Content.Headers.ContentType = MediaTypeHeaderValue.Parse({{ str (contentType .Request "application/xml") }});
        {{- else if eq .Request.Body.Type "formData" }}
        var formData = new MultipartFormDataContent();
		{{- range $i, $field := .Request.Body.FormData.Fields }}
				{{- if eq $field.Type "file" }}
					{{- range $j, $file := $field.Files }}
        var fileStream{{ $i }}_{{ $j }} = File.OpenRead({{ str $file }});
        formData.Add(new StreamContent(fileStream{{ $i }}_{{ $j }}), {{ str $field.Key }}, Path.GetFileName({{ str $file }}));
					{{- end }}
				{{- else }}
        formData.Add(new StringContent({{ str $field.Value }}), {{ str $field.Key }});
				{{- end }}
		{{- end }}
        request.Content = formData;
        {{- else if eq .Request.Body.Type "urlencoded" }}
        var formData = new FormUrlEncodedContent(new KeyValuePair<string, string>[] {
			{{- range $i, $field := .Request.Body.URLEncoded }}
            new KeyValuePair<string, string>({{ str $field.Key }}, {{ str $field.Value }}),
			{{- end }}
        });
        request.Content = formData;
        {{- else if eq .Request.Body.Type "binary" }}
        var fileBytes = File.ReadAllBytes({{ str .Request.Body.BinaryFilePath }});
        request.Content = new ByteArrayContent(fileBytes);
        request.Content.Headers.ContentType = MediaTypeHeaderValue.Parse({{ str (contentType .Request "application/octet-stream") }});
        {{- end }}

        HttpResponseMessage response = await client.SendAsync(request);
        string responseBody = await response.Content.ReadAsStringAsync();
        Console.WriteLine("Response Code: " + response.StatusCode);
        Console.WriteLine("Response Body: " + responseBody);
    }
}
`

	return svc.generate(dotNetTemplate, reqSpec, collectionHeaders, collectionAuth)
}
