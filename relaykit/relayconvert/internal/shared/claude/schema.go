package claude

import (
	"encoding/json"
	"math/big"
	"slices"

	"github.com/MoeForge/moego/ojson"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
)

// topLevelUnionKeys are the schema combinators Claude rejects at the top level
// of input_schema ("input_schema does not support oneOf, allOf, or anyOf at the
// top level").
var topLevelUnionKeys = []string{"oneOf", "anyOf", "allOf"}

// FunctionParametersToInputSchema returns function parameters as a Claude
// input_schema, adding type and properties when they are missing or null.
// A top-level oneOf, anyOf or allOf is flattened into one object schema (see
// flattenTopLevelUnion) and its keywords are returned in flattened, so the
// caller can report the loss. Otherwise the client's bytes are kept, so the
// properties keep their order. ok is false when parameters are not a JSON
// object; the result is then an empty object schema.
func FunctionParametersToInputSchema(parameters json.RawMessage) (schema json.RawMessage, flattened []string, ok bool) {
	empty := json.RawMessage(`{"type":"object","properties":{}}`)
	switch kitutil.GetJsonType(parameters) {
	case "unknown", "null":
		return empty, nil, true
	case "object":
	default:
		return empty, nil, false
	}
	var fields struct {
		Type       json.RawMessage `json:"type"`
		Properties json.RawMessage `json:"properties"`
	}
	if err := kitutil.Unmarshal(parameters, &fields); err != nil {
		return empty, nil, false
	}
	schema = parameters
	var err error
	if schema, flattened, err = flattenTopLevelUnion(schema); err != nil {
		return empty, nil, false
	}
	if len(flattened) > 0 {
		fields.Type = json.RawMessage(`"object"`)
		fields.Properties = json.RawMessage(`{}`)
	}
	if len(fields.Type) == 0 || kitutil.GetJsonType(fields.Type) == "null" {
		if schema, err = ojson.SetRawBytes(schema, "type", []byte(`"object"`)); err != nil {
			return empty, nil, false
		}
	}
	if len(fields.Properties) == 0 || kitutil.GetJsonType(fields.Properties) == "null" {
		if schema, err = ojson.SetRawBytes(schema, "properties", []byte(`{}`)); err != nil {
			return empty, nil, false
		}
	}
	return schema, flattened, true
}

// flattenTopLevelUnion rewrites a schema whose top level is a oneOf, anyOf or
// allOf into a single object schema Claude accepts:
//
//   - properties of the top level and of every branch are merged in document
//     order; a name whose schemas differ becomes a nested anyOf of the
//     distinct schemas;
//   - required is the top level's required plus, per keyword, the
//     intersection of the branches' required for oneOf/anyOf and the union
//     for allOf;
//   - the union keywords are removed and type is set to "object"; every other
//     top-level keyword (description, additionalProperties, ...) is kept.
//
// The schema is returned unchanged, with flattened nil, when no union keyword
// is present at the top level.
func flattenTopLevelUnion(schema json.RawMessage) (json.RawMessage, []string, error) {
	root := ojson.ParseBytes(schema)
	var flattened []string
	for _, key := range topLevelUnionKeys {
		if root.Get(key).Exists() {
			flattened = append(flattened, key)
		}
	}
	if len(flattened) == 0 {
		return schema, nil, nil
	}

	var names []string
	variants := map[string][]ojson.Result{}
	addProperties := func(object ojson.Result) {
		object.Get("properties").ForEach(func(name, value ojson.Result) bool {
			key := name.String()
			existing, seen := variants[key]
			if !seen {
				names = append(names, key)
			}
			if !slices.ContainsFunc(existing, func(other ojson.Result) bool {
				return equivalentSchemaValues(other, value)
			}) {
				variants[key] = append(existing, value)
			}
			return true
		})
	}
	required := stringArray(root.Get("required"))
	addProperties(root)
	for _, key := range flattened {
		var branchRequired []string
		first := true
		for _, branch := range root.Get(key).Array() {
			addProperties(branch)
			branchNames := stringArray(branch.Get("required"))
			switch {
			case key == "allOf":
				branchRequired = appendMissing(branchRequired, branchNames...)
			case first:
				branchRequired = branchNames
			default:
				branchRequired = slices.DeleteFunc(branchRequired, func(name string) bool { return !slices.Contains(branchNames, name) })
			}
			first = false
		}
		required = appendMissing(required, branchRequired...)
	}

	properties := []byte{'{'}
	for i, name := range names {
		if i > 0 {
			properties = append(properties, ',')
		}
		properties = ojson.AppendJSONString(properties, name)
		properties = append(properties, ':')
		if schemas := variants[name]; len(schemas) == 1 {
			properties = append(properties, schemas[0].Raw...)
		} else {
			properties = append(properties, `{"anyOf":[`...)
			for i, variant := range schemas {
				if i > 0 {
					properties = append(properties, ',')
				}
				properties = append(properties, variant.Raw...)
			}
			properties = append(properties, ']', '}')
		}
	}
	properties = append(properties, '}')

	doc := ojson.NewDoc(schema)
	for _, key := range flattened {
		if err := doc.Delete(key); err != nil {
			return nil, nil, err
		}
	}
	if err := doc.Set("type", "object"); err != nil {
		return nil, nil, err
	}
	if err := doc.SetRawBytes("properties", properties); err != nil {
		return nil, nil, err
	}
	if len(required) == 0 {
		if err := doc.Delete("required"); err != nil {
			return nil, nil, err
		}
	} else {
		if err := doc.Set("required", required); err != nil {
			return nil, nil, err
		}
	}
	return doc.Bytes(), flattened, nil
}

// equivalentSchemaValues ignores object member order, whitespace and equivalent
// JSON spellings, but never rounds numbers through float64. The first equivalent
// schema retains its original bytes in the flattened properties.
func equivalentSchemaValues(left, right ojson.Result) bool {
	if left.Raw == right.Raw {
		return true
	}
	if left.Type != right.Type {
		return false
	}
	switch left.Type {
	case ojson.String:
		return left.Str == right.Str
	case ojson.Number:
		var a, b big.Rat
		if _, ok := a.SetString(left.Raw); !ok {
			return false
		}
		if _, ok := b.SetString(right.Raw); !ok {
			return false
		}
		return a.Cmp(&b) == 0
	case ojson.JSON:
		if left.IsObject() != right.IsObject() {
			return false
		}
		if left.IsObject() {
			a, b := left.Map(), right.Map()
			if len(a) != len(b) {
				return false
			}
			for name, value := range a {
				other, ok := b[name]
				if !ok || !equivalentSchemaValues(value, other) {
					return false
				}
			}
			return true
		}
		a, b := left.Array(), right.Array()
		return slices.EqualFunc(a, b, equivalentSchemaValues)
	default:
		return true
	}
}

func stringArray(value ojson.Result) []string {
	var values []string
	for _, item := range value.Array() {
		if item.Type == ojson.String {
			values = appendMissing(values, item.String())
		}
	}
	return values
}

func appendMissing(values []string, items ...string) []string {
	for _, item := range items {
		if !slices.Contains(values, item) {
			values = append(values, item)
		}
	}
	return values
}
