//go:build !hub && !agent

package app

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/xtulnx/webhook/internal/networkconfig"
	yaml "gopkg.in/yaml.v2"
)

// The form uses existing flag/network types; there is no second configuration
// schema or browser-side YAML parser to maintain.
type configurationFormSchema struct {
	Kind   string                              `json:"kind"`
	Fields map[string]*configurationFormSchema `json:"fields,omitempty"`
	Item   *configurationFormSchema            `json:"item,omitempty"`
}

func configurationFormFields() map[string]*configurationFormSchema {
	fields := map[string]*configurationFormSchema{}
	newServiceConfigSchema().VisitAll(func(f *flag.Flag) {
		fields[f.Name] = configurationSchemaFor(reflect.TypeOf(f.Value.(flag.Getter).Get()))
	})
	for _, key := range []string{"hooks", "hooks-dir", "header"} {
		fields[key] = &configurationFormSchema{Kind: "list", Item: &configurationFormSchema{Kind: "string"}}
	}
	fields["network"] = configurationSchemaFor(reflect.TypeOf(networkconfig.Config{}))
	return fields
}

func configurationSchemaFor(t reflect.Type) *configurationFormSchema {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t == reflect.TypeOf(time.Duration(0)) {
		return &configurationFormSchema{Kind: "string"}
	}
	s := &configurationFormSchema{}
	switch t.Kind() {
	case reflect.Struct:
		s.Kind, s.Fields = "object", map[string]*configurationFormSchema{}
		for i := 0; i < t.NumField(); i++ {
			field := t.Field(i)
			key := strings.Split(field.Tag.Get("yaml"), ",")[0]
			if field.PkgPath == "" && key != "" && key != "-" {
				s.Fields[key] = configurationSchemaFor(field.Type)
			}
		}
	case reflect.Map:
		s.Kind, s.Item = "map", configurationSchemaFor(t.Elem())
	case reflect.Slice:
		s.Kind, s.Item = "list", configurationSchemaFor(t.Elem())
	case reflect.Bool:
		s.Kind = "boolean"
	case reflect.Int, reflect.Int64:
		s.Kind = "integer"
	default:
		s.Kind = "string"
	}
	return s
}

// Display scalars as strings, including integers, so the browser cannot round a
// large integer merely by reading and saving a different field.
func configurationFormValue(value interface{}) (interface{}, error) {
	return configurationValue(value, true)
}

func configurationValue(value interface{}, display bool) (interface{}, error) {
	switch v := value.(type) {
	case nil:
		return nil, nil
	case map[string]interface{}:
		out := map[string]interface{}{}
		for key, item := range v {
			next, err := configurationValue(item, display)
			if err != nil {
				return nil, err
			}
			out[key] = next
		}
		return out, nil
	case map[interface{}]interface{}:
		out := map[string]interface{}{}
		for key, item := range v {
			name, ok := key.(string)
			if !ok {
				return nil, errors.New("结构化编辑要求映射使用字符串键，请使用原文编辑")
			}
			next, err := configurationValue(item, display)
			if err != nil {
				return nil, err
			}
			out[name] = next
		}
		return out, nil
	case []interface{}:
		out := make([]interface{}, len(v))
		for i, item := range v {
			var err error
			out[i], err = configurationValue(item, display)
			if err != nil {
				return nil, err
			}
		}
		return out, nil
	default:
		if display {
			return fmt.Sprint(value), nil
		}
		return value, nil
	}
}

func describeConfiguration(path string, data []byte) configurationDocument {
	doc := configurationDocument{Path: path, Content: string(data), Revision: configurationRevision(data)}
	cfg, err := validateEditableConfiguration(path, data)
	if err != nil {
		doc.ValidationError = err.Error()
		return doc
	}
	value, err := configurationFormValue(cfg)
	if err != nil {
		doc.ValidationError = err.Error()
		return doc
	}
	doc.Values = value.(map[string]interface{})
	for _, key := range []string{"hooks", "hooks-dir", "header"} {
		if value, ok := doc.Values[key].(string); ok {
			doc.Values[key] = []interface{}{value}
		}
	}
	doc.Schema = configurationFormFields()
	return doc
}

func decodeConfigurationForm(s *configurationFormSchema, value interface{}) (interface{}, error) {
	if value == nil {
		return nil, nil
	}
	switch s.Kind {
	case "object", "map":
		items, ok := value.(map[string]interface{})
		if !ok {
			return nil, errors.New("需要对象")
		}
		out := map[string]interface{}{}
		for key, item := range items {
			child := s.Item
			if s.Kind == "object" {
				child = s.Fields[key]
			}
			if child == nil || key == "" {
				return nil, errors.New("包含未知字段或空名称")
			}
			next, err := decodeConfigurationForm(child, item)
			if err != nil {
				return nil, err
			}
			out[key] = next
		}
		return out, nil
	case "list":
		items, ok := value.([]interface{})
		if !ok {
			return nil, errors.New("需要列表")
		}
		out := make([]interface{}, len(items))
		for i, item := range items {
			var err error
			out[i], err = decodeConfigurationForm(s.Item, item)
			if err != nil {
				return nil, err
			}
		}
		return out, nil
	default:
		text, ok := value.(string)
		if !ok {
			return nil, errors.New("字段格式无效")
		}
		switch s.Kind {
		case "boolean":
			if text != "true" && text != "false" {
				return nil, errors.New("需要 true 或 false")
			}
			return text == "true", nil
		case "integer":
			number, err := strconv.ParseInt(text, 10, 64)
			if err != nil {
				return nil, errors.New("需要有效整数")
			}
			return number, nil
		default:
			return text, nil
		}
	}
}

func (s *configAdmin) previewConfiguration(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Content string                     `json:"content"`
		Changes map[string]json.RawMessage `json:"changes"`
		Unset   []string                   `json:"unset"`
	}
	if decodeConfigurationRequest(w, r, 6*maxConfigurationBytes+4096, &request) != nil {
		return
	}
	data := []byte(request.Content)
	cfg, err := validateEditableConfiguration(s.path, data)
	if err != nil {
		writeAdminError(w, http.StatusBadRequest, err.Error())
		return
	}
	schema := configurationFormFields()
	for _, key := range request.Unset {
		if schema[key] == nil || request.Changes[key] != nil {
			writeAdminError(w, http.StatusBadRequest, "移除字段无效或与修改冲突")
			return
		}
		delete(cfg, key)
	}
	for key, raw := range request.Changes {
		var value interface{}
		if schema[key] == nil || json.Unmarshal(raw, &value) != nil {
			writeAdminError(w, http.StatusBadRequest, "结构化编辑包含未知字段或无效值")
			return
		}
		cfg[key], err = decodeConfigurationForm(schema[key], value)
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, fmt.Sprintf("字段 %q：%s", key, err))
			return
		}
	}
	if len(request.Changes) != 0 || len(request.Unset) != 0 {
		if strings.EqualFold(filepath.Ext(s.path), ".json") {
			var value interface{}
			value, err = configurationValue(cfg, false)
			if err == nil {
				data, err = json.MarshalIndent(value, "", "  ")
			}
			data = append(data, '\n')
		} else {
			data, err = yaml.Marshal(cfg)
		}
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "无法生成总配置")
			return
		}
		if strings.Contains(request.Content, "\r\n") {
			data = []byte(strings.ReplaceAll(string(data), "\n", "\r\n"))
		}
	}
	if _, err := validateEditableConfiguration(s.path, data); err != nil {
		writeAdminError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeAdminJSON(w, http.StatusOK, describeConfiguration(s.path, data))
}
