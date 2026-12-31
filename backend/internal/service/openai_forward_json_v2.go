//go:build goexperiment.jsonv2

package service

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
)

const openAIForwardLargeJSONBytes = 1 << 20

// DefaultOptionsV1 preserves duplicate-name and UTF-8 handling. Decoder.UseNumber
// is separate from those defaults, so keep the exact lexical form of numbers in
// map[string]any and []any instead of rounding through float64.
var openAIForwardNumberOption = jsonv2.WithUnmarshalers(jsonv2.UnmarshalFromFunc(
	func(dec *jsontext.Decoder, dst *any) error {
		if dec.PeekKind() != '0' {
			return errors.ErrUnsupported
		}
		raw, err := dec.ReadValue()
		if err != nil {
			return err
		}
		*dst = json.Number(raw)
		return nil
	},
))

func decodeOpenAIForwardJSON(body []byte, dst *map[string]any) error {
	if len(body) < openAIForwardLargeJSONBytes {
		return decodeOpenAIJSONUseNumber(body, dst)
	}
	// Unmarshal checks for a single complete value directly in the input slice.
	// NewDecoder would first grow another buffer to fit the entire history.
	return jsonv2.Unmarshal(body, dst, json.DefaultOptionsV1(), openAIForwardNumberOption)
}

func marshalOpenAIForwardJSON(body map[string]any, previousSize int) ([]byte, error) {
	if previousSize < openAIForwardLargeJSONBytes {
		return marshalOpenAIUpstreamJSON(body)
	}
	// MarshalWrite appends directly to a bytes.Buffer. Go 1.27 grows that
	// buffer when less than 25% of the written size remains available. Leave
	// that headroom plus room for gateway-added metadata.
	var buf bytes.Buffer
	buf.Grow(previousSize + previousSize/4 + (64 << 10))
	if err := jsonv2.MarshalWrite(&buf, body, json.DefaultOptionsV1(), jsontext.EscapeForHTML(false)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
