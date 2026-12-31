//go:build !goexperiment.jsonv2

package service

func decodeOpenAIForwardJSON(body []byte, dst *map[string]any) error {
	return decodeOpenAIJSONUseNumber(body, dst)
}

func marshalOpenAIForwardJSON(body map[string]any, _ int) ([]byte, error) {
	return marshalOpenAIUpstreamJSON(body)
}
