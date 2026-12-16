package openai

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// ChatCustomToolToResponses lifts the Chat grammar object into format without
// round-tripping extension fields (including arbitrary numeric literals).
func ChatCustomToolToResponses(raw json.RawMessage) (json.RawMessage, error) {
	if !ojson.ParseBytes(raw).IsObject() {
		return nil, errors.New("custom tool must be an object")
	}
	doc := ojson.NewDoc(raw)
	if err := doc.Set("type", dto.CustomType); err != nil {
		return nil, err
	}
	name := doc.Get("name")
	if trimmed := strings.TrimSpace(name.Str); trimmed != name.Str {
		if err := doc.Set("name", trimmed); err != nil {
			return nil, err
		}
	}
	format := doc.Get("format")
	if strings.TrimSpace(format.Get("type").Str) == "grammar" {
		if grammar := format.Get("grammar"); grammar.IsObject() {
			flat, err := ojson.Set(grammar.Raw, "type", "grammar")
			if err != nil {
				return nil, err
			}
			if err := doc.SetRaw("format", flat); err != nil {
				return nil, err
			}
		}
	}
	return doc.Bytes(), nil
}
