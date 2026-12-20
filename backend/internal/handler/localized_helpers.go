package handler

import "github.com/GeWuYou/mergerail/internal/api/generated"

func localizedParamsPtr(params map[string]string) *generated.LocalizedParams {
	if len(params) == 0 {
		return nil
	}
	out := make(generated.LocalizedParams, len(params))
	for k, v := range params {
		out[k] = v
	}
	return &out
}
