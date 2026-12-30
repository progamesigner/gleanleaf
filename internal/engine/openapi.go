package engine

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
)

type object map[string]any

func schema(t reflect.Type) object {
	switch t.Kind() {
	case reflect.Pointer:
		return schema(t.Elem())
	case reflect.Slice:
		return object{"type": "array", "items": schema(t.Elem())}
	case reflect.Int, reflect.Int64:
		return object{"type": "integer", "format": "int64"}
	case reflect.Bool:
		return object{"type": "boolean"}
	case reflect.String:
		return object{"type": "string"}
	case reflect.Interface:
		return object{"oneOf": []object{schema(reflect.TypeFor[Feed]()), schema(reflect.TypeFor[Article]())}}
	default:
		return object{"$ref": "#/components/schemas/" + t.Name()}
	}
}

func definition(t reflect.Type) object {
	props := object{}
	var required []string
	for _, f := range reflect.VisibleFields(t) {
		if f.Anonymous {
			continue
		}
		name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		props[name] = schema(f.Type)
		if name == "kind" {
			props[name] = object{"type": "string", "enum": []string{"rss", "web", "newsletter"}}
		}
		if name == "interval" {
			props[name] = object{"type": "integer", "minimum": 5, "maximum": 525600}
		}
		if name == "entity" {
			props[name] = object{"type": "string", "enum": []string{"feed", "article"}}
		}
		if opts != "omitempty" && f.Type.Kind() != reflect.Pointer && t != reflect.TypeFor[Settings]() {
			required = append(required, name)
		}
	}
	d := object{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		d["required"] = required
	}
	if t == reflect.TypeFor[Flags]() {
		d["minProperties"] = 1
	}
	return d
}

func parameters(rt route) []object {
	params := []object{}
	add := func(in, name string, field object) {
		params = append(params, object{"name": name, "in": in, "required": in != "query", "schema": field})
	}
	if strings.Contains(rt.path, "{id}") {
		add("path", "id", object{"type": "integer", "minimum": 1})
	}
	if rt.method != "GET" {
		add("header", "X-Reader", object{"type": "string", "enum": []string{"1"}})
	}
	switch rt.path {
	case "/articles":
		add("query", "feed", object{"type": "integer", "minimum": 1})
		add("query", "folder", object{"type": "string"})
		for _, name := range []string{"unread", "starred"} {
			add("query", name, object{"type": "integer", "enum": []int{0, 1}})
		}
		add("query", "before_id", object{"type": "integer", "minimum": 1})
		add("query", "offset", object{"type": "integer", "minimum": 0, "default": 0})
		add("query", "limit", object{"type": "integer", "minimum": 1, "maximum": 500, "default": 50})
	case "/sync":
		add("query", "cursor", object{"type": "integer", "minimum": 0, "default": 0})
		add("query", "limit", object{"type": "integer", "minimum": 1, "maximum": 500, "default": 500})
	}
	return params
}

// OpenAPI uses the same route table and JSON field tags as the native handler.
func OpenAPI(w io.Writer) error {
	paths := map[string]object{}
	models := object{}
	register := func(v any) object {
		t := reflect.TypeOf(v)
		base := t
		if base.Kind() == reflect.Slice {
			base = base.Elem()
		}
		models[base.Name()] = definition(base)
		return schema(t)
	}
	register(Change{})
	content := func(media string, d object) object { return object{media: object{"schema": d}} }
	failureResponse := object{"description": "Error", "content": content("application/json", register(failure{}))}
	for _, rt := range (&Store{}).routes() {
		path := prefix + rt.path
		if paths[path] == nil {
			paths[path] = object{}
		}
		var response object
		if _, xml := rt.output.([]byte); xml {
			response = content("application/xml", object{"type": "string"})
		} else {
			response = content("application/json", register(rt.output))
		}
		op := object{"parameters": parameters(rt), "responses": object{
			strconv.Itoa(rt.status): object{"description": http.StatusText(rt.status), "content": response},
			"default":               failureResponse,
		}}
		if strings.HasPrefix(rt.path, "/devices") {
			op["security"] = []object{{"basic": []string{}}}
		}
		if rt.input != nil {
			var body object
			if _, file := rt.input.(uploadBody); file {
				body = content("multipart/form-data", object{"type": "object", "required": []string{"file"}, "properties": object{"file": object{"type": "string", "format": "binary"}}})
			} else {
				body = content("application/json", register(rt.input))
			}
			op["requestBody"] = object{"required": rt.path != "/refresh", "content": body}
		}
		paths[path][strings.ToLower(rt.method)] = op
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(object{"openapi": "3.0.3", "info": object{"title": "Gleanleaf 拾頁", "version": "1.0.0"},
		"paths": paths, "security": []object{{"basic": []string{}}, {"device": []string{}}},
		"components": object{"schemas": models, "securitySchemes": object{
			"basic": object{"type": "http", "scheme": "basic"}, "device": object{"type": "http", "scheme": "bearer"},
		}}})
}
