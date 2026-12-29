package domain

import (
	"strings"

	"github.com/google/uuid"
	"gopkg.in/yaml.v2"
)

type Environment struct {
	ApiVersion string   `yaml:"apiVersion"`
	Kind       string   `yaml:"kind"`
	MetaData   MetaData `yaml:"metadata"`
	Spec       EnvSpec  `yaml:"spec"`
}

func (e *Environment) ID() string {
	return e.MetaData.ID
}

func (e *Environment) GetKind() string {
	return e.Kind
}

func (e *Environment) SetName(name string) {
	e.MetaData.Name = name
}

func (e *Environment) GetName() string {
	return e.MetaData.Name
}

func (e *Environment) MarshalYaml() ([]byte, error) {
	return yaml.Marshal(e)
}

type EnvSpec struct {
	Values []KeyValue `yaml:"values"`
}

func (e *EnvSpec) Clone() EnvSpec {
	clone := EnvSpec{
		Values: make([]KeyValue, len(e.Values)),
	}

	for i, v := range e.Values {
		clone.Values[i] = KeyValue{
			ID:     uuid.NewString(),
			Key:    v.Key,
			Value:  v.Value,
			Enable: v.Enable,
			Secret: v.Secret,
			Locked: v.Locked,
			Unset:  v.Unset,
		}
	}

	return clone
}

// Copy returns a deep copy that keeps the value IDs, for editing an
// environment in place: saving it then rewrites only what changed.
func (e *EnvSpec) Copy() EnvSpec {
	return EnvSpec{Values: append(make([]KeyValue, 0, len(e.Values)), e.Values...)}
}

func NewEnvironment(name string) *Environment {
	return &Environment{
		ApiVersion: ApiVersion,
		Kind:       KindEnv,
		MetaData: MetaData{
			ID:   uuid.NewString(),
			Name: name,
		},
		Spec: EnvSpec{
			Values: make([]KeyValue, 0),
		},
	}
}

func (e *Environment) Clone() *Environment {
	clone := &Environment{
		ApiVersion: e.ApiVersion,
		Kind:       e.Kind,
		MetaData: MetaData{
			ID:   uuid.NewString(),
			Name: e.MetaData.Name,
		},
		Spec: e.Spec.Clone(),
	}

	return clone
}

// SetKey sets key to value and turns it on, adding it when it is missing: a
// value set by a script or a post-request action should be used by the next
// request.
func (e *Environment) SetKey(key string, value string) {
	for i, v := range e.Spec.Values {
		if v.Key == key {
			e.Spec.Values[i].Value = value
			e.Spec.Values[i].Enable = true
			return
		}
	}

	e.Spec.Values = append(e.Spec.Values, KeyValue{
		ID:     uuid.NewString(),
		Key:    key,
		Value:  value,
		Enable: true,
	})
}

// UnsetKey removes key and reports whether it was there.
func (e *Environment) UnsetKey(key string) bool {
	for i, v := range e.Spec.Values {
		if v.Key == key {
			e.Spec.Values = append(e.Spec.Values[:i], e.Spec.Values[i+1:]...)
			return true
		}
	}
	return false
}

func (e *Environment) ApplyToGRPCRequest(req *GRPCRequestSpec) {
	if e == nil || req == nil {
		return
	}

	for _, envKv := range e.Spec.Values {
		if !envKv.Usable() {
			continue
		}
		if strings.Contains(req.ServerInfo.Address, "{{"+envKv.Key+"}}") {
			req.ServerInfo.Address = strings.ReplaceAll(req.ServerInfo.Address, "{{"+envKv.Key+"}}", envKv.Value)
		}

		if strings.Contains(req.Body, "{{"+envKv.Key+"}}") {
			req.Body = strings.ReplaceAll(req.Body, "{{"+envKv.Key+"}}", envKv.Value)
		}

		for i, kv := range req.Metadata {
			if strings.Contains(kv.Value, "{{"+envKv.Key+"}}") {
				req.Metadata[i].Value = strings.ReplaceAll(kv.Value, "{{"+envKv.Key+"}}", envKv.Value)
			}
		}

		if req.Auth != (Auth{}) {
			if req.Auth.APIKeyAuth != nil {
				if strings.Contains(req.Auth.APIKeyAuth.Key, "{{"+envKv.Key+"}}") {
					req.Auth.APIKeyAuth.Key = strings.ReplaceAll(req.Auth.APIKeyAuth.Key, "{{"+envKv.Key+"}}", envKv.Value)
				}
			}

			if req.Auth.BasicAuth != nil {
				if strings.Contains(req.Auth.BasicAuth.Username, "{{"+envKv.Key+"}}") {
					req.Auth.BasicAuth.Username = strings.ReplaceAll(req.Auth.BasicAuth.Username, "{{"+envKv.Key+"}}", envKv.Value)
				}

				if strings.Contains(req.Auth.BasicAuth.Password, "{{"+envKv.Key+"}}") {
					req.Auth.BasicAuth.Password = strings.ReplaceAll(req.Auth.BasicAuth.Password, "{{"+envKv.Key+"}}", envKv.Value)
				}
			}

			if req.Auth.TokenAuth != nil {
				if strings.Contains(req.Auth.TokenAuth.Token, "{{"+envKv.Key+"}}") {
					req.Auth.TokenAuth.Token = strings.ReplaceAll(req.Auth.TokenAuth.Token, "{{"+envKv.Key+"}}", envKv.Value)
				}
			}
		}
	}
}

func (e *Environment) ApplyToHTTPRequest(req *HTTPRequestSpec) {
	if e == nil || req == nil {
		return
	}

	for _, envKv := range e.Spec.Values {
		if !envKv.Usable() {
			continue
		}
		for i, kv := range req.Request.Headers {
			// if value contain the variable in double curly braces then replace it
			if strings.Contains(kv.Value, "{{"+envKv.Key+"}}") {
				req.Request.Headers[i].Value = strings.ReplaceAll(kv.Value, "{{"+envKv.Key+"}}", envKv.Value)
			}
		}

		for i, kv := range req.Request.PathParams {
			// if value contain the variable in double curly braces then replace it
			if strings.Contains(kv.Value, "{{"+envKv.Key+"}}") {
				req.Request.PathParams[i].Value = strings.ReplaceAll(kv.Value, "{{"+envKv.Key+"}}", envKv.Value)
			}
		}

		for i, kv := range req.Request.QueryParams {
			// if value contain the variable in double curly braces then replace it
			if strings.Contains(kv.Value, "{{"+envKv.Key+"}}") {
				req.Request.QueryParams[i].Value = strings.ReplaceAll(kv.Value, "{{"+envKv.Key+"}}", envKv.Value)
			}
		}

		if strings.Contains(req.URL, "{{"+envKv.Key+"}}") {
			req.URL = strings.ReplaceAll(req.URL, "{{"+envKv.Key+"}}", envKv.Value)
		}

		if strings.Contains(req.Request.Body.Data, "{{"+envKv.Key+"}}") {
			req.Request.Body.Data = strings.ReplaceAll(req.Request.Body.Data, "{{"+envKv.Key+"}}", envKv.Value)
		}

		for i, field := range req.Request.Body.FormData.Fields {
			if field.Type == FormFieldTypeFile {
				continue
			}
			// if value contain the variable in double curly braces then replace it
			if strings.Contains(field.Value, "{{"+envKv.Key+"}}") {
				req.Request.Body.FormData.Fields[i].Value = strings.ReplaceAll(field.Value, "{{"+envKv.Key+"}}", envKv.Value)
			}
		}

		for i, kv := range req.Request.Body.URLEncoded {
			// if value contain the variable in double curly braces then replace it
			if strings.Contains(kv.Value, "{{"+envKv.Key+"}}") {
				req.Request.Body.URLEncoded[i].Value = strings.ReplaceAll(kv.Value, "{{"+envKv.Key+"}}", envKv.Value)
			}
		}

		if req.Request.Auth != (Auth{}) && req.Request.Auth.TokenAuth != nil {
			if strings.Contains(req.Request.Auth.TokenAuth.Token, "{{"+envKv.Key+"}}") {
				req.Request.Auth.TokenAuth.Token = strings.ReplaceAll(req.Request.Auth.TokenAuth.Token, "{{"+envKv.Key+"}}", envKv.Value)
			}
		}

		if req.Request.Auth != (Auth{}) && req.Request.Auth.BasicAuth != nil {
			if strings.Contains(req.Request.Auth.BasicAuth.Username, "{{"+envKv.Key+"}}") {
				req.Request.Auth.BasicAuth.Username = strings.ReplaceAll(req.Request.Auth.BasicAuth.Username, "{{"+envKv.Key+"}}", envKv.Value)
			}

			if strings.Contains(req.Request.Auth.BasicAuth.Password, "{{"+envKv.Key+"}}") {
				req.Request.Auth.BasicAuth.Password = strings.ReplaceAll(req.Request.Auth.BasicAuth.Password, "{{"+envKv.Key+"}}", envKv.Value)
			}
		}

		if req.Request.Auth != (Auth{}) && req.Request.Auth.APIKeyAuth != nil {
			if strings.Contains(req.Request.Auth.APIKeyAuth.Key, "{{"+envKv.Key+"}}") {
				req.Request.Auth.APIKeyAuth.Key = strings.ReplaceAll(req.Request.Auth.APIKeyAuth.Key, "{{"+envKv.Key+"}}", envKv.Value)
			}

			if strings.Contains(req.Request.Auth.APIKeyAuth.Value, "{{"+envKv.Key+"}}") {
				req.Request.Auth.APIKeyAuth.Value = strings.ReplaceAll(req.Request.Auth.APIKeyAuth.Value, "{{"+envKv.Key+"}}", envKv.Value)
			}
		}
	}
}

func (e *Environment) ApplyToGraphQLRequest(req *GraphQLRequestSpec) {
	if e == nil || req == nil {
		return
	}

	for _, envKv := range e.Spec.Values {
		if !envKv.Usable() {
			continue
		}
		if strings.Contains(req.URL, "{{"+envKv.Key+"}}") {
			req.URL = strings.ReplaceAll(req.URL, "{{"+envKv.Key+"}}", envKv.Value)
		}

		if strings.Contains(req.Query, "{{"+envKv.Key+"}}") {
			req.Query = strings.ReplaceAll(req.Query, "{{"+envKv.Key+"}}", envKv.Value)
		}

		if strings.Contains(req.Variables, "{{"+envKv.Key+"}}") {
			req.Variables = strings.ReplaceAll(req.Variables, "{{"+envKv.Key+"}}", envKv.Value)
		}

		for i, kv := range req.Headers {
			if strings.Contains(kv.Value, "{{"+envKv.Key+"}}") {
				req.Headers[i].Value = strings.ReplaceAll(kv.Value, "{{"+envKv.Key+"}}", envKv.Value)
			}
		}

		if req.Auth != (Auth{}) {
			if req.Auth.APIKeyAuth != nil {
				if strings.Contains(req.Auth.APIKeyAuth.Key, "{{"+envKv.Key+"}}") {
					req.Auth.APIKeyAuth.Key = strings.ReplaceAll(req.Auth.APIKeyAuth.Key, "{{"+envKv.Key+"}}", envKv.Value)
				}
				if strings.Contains(req.Auth.APIKeyAuth.Value, "{{"+envKv.Key+"}}") {
					req.Auth.APIKeyAuth.Value = strings.ReplaceAll(req.Auth.APIKeyAuth.Value, "{{"+envKv.Key+"}}", envKv.Value)
				}
			}

			if req.Auth.BasicAuth != nil {
				if strings.Contains(req.Auth.BasicAuth.Username, "{{"+envKv.Key+"}}") {
					req.Auth.BasicAuth.Username = strings.ReplaceAll(req.Auth.BasicAuth.Username, "{{"+envKv.Key+"}}", envKv.Value)
				}

				if strings.Contains(req.Auth.BasicAuth.Password, "{{"+envKv.Key+"}}") {
					req.Auth.BasicAuth.Password = strings.ReplaceAll(req.Auth.BasicAuth.Password, "{{"+envKv.Key+"}}", envKv.Value)
				}
			}

			if req.Auth.TokenAuth != nil {
				if strings.Contains(req.Auth.TokenAuth.Token, "{{"+envKv.Key+"}}") {
					req.Auth.TokenAuth.Token = strings.ReplaceAll(req.Auth.TokenAuth.Token, "{{"+envKv.Key+"}}", envKv.Value)
				}
			}
		}
	}
}

func (e *Environment) GetKeyValues() map[string]interface{} {
	if e == nil || len(e.Spec.Values) == 0 {
		return nil
	}

	values := make(map[string]interface{})

	for _, kv := range e.Spec.Values {
		if !kv.Usable() {
			continue
		}
		values[kv.Key] = kv.Value
	}

	return values
}

// ApplyToWebSocketRequest fills the environment's values into the handshake
// and the draft message. Saved messages are filled in when they are sent,
// with ApplyToString.
func (e *Environment) ApplyToWebSocketRequest(req *WebSocketRequestSpec) {
	if e == nil || req == nil {
		return
	}

	req.URL = e.ApplyToString(req.URL)
	req.Message = e.ApplyToString(req.Message)
	for i, kv := range req.Headers {
		req.Headers[i].Value = e.ApplyToString(kv.Value)
	}
	for i, p := range req.Subprotocols {
		req.Subprotocols[i] = e.ApplyToString(p)
	}
	if req.Auth.TokenAuth != nil {
		req.Auth.TokenAuth.Token = e.ApplyToString(req.Auth.TokenAuth.Token)
	}
	if req.Auth.BasicAuth != nil {
		req.Auth.BasicAuth.Username = e.ApplyToString(req.Auth.BasicAuth.Username)
		req.Auth.BasicAuth.Password = e.ApplyToString(req.Auth.BasicAuth.Password)
	}
	if req.Auth.APIKeyAuth != nil {
		req.Auth.APIKeyAuth.Key = e.ApplyToString(req.Auth.APIKeyAuth.Key)
		req.Auth.APIKeyAuth.Value = e.ApplyToString(req.Auth.APIKeyAuth.Value)
	}
}

// ApplyToString replaces the {{key}} placeholders of the environment's
// usable values in s.
func (e *Environment) ApplyToString(s string) string {
	if e == nil || !strings.Contains(s, "{{") {
		return s
	}
	for _, kv := range e.Spec.Values {
		if !kv.Usable() {
			continue
		}
		s = strings.ReplaceAll(s, "{{"+kv.Key+"}}", kv.Value)
	}
	return s
}
