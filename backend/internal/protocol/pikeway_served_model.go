package protocol

import (
	"bytes"
	"strings"

	"github.com/tidwall/gjson"
)

// pikeway_served_model.go reads which model ChatGPT really ran a turn on. Its
// backend can move a turn to another model, for example for a flagged account,
// while the reply's model field keeps naming the requested one. The real model is
// named in an openai-model or x-openai-model header: on the HTTP response, and
// inside stream events. The idea comes from Magpie's gateway/served_check.go.

// pikewayServedHeaders are the headers that name the model that ran a turn.
var pikewayServedHeaders = [...]string{"openai-model", "x-openai-model"}

// PikewayServedModel returns the model named by response headers, or empty. The
// argument reads one header by its name.
func PikewayServedModel(header func(name string) string) string {
	for _, name := range pikewayServedHeaders {
		if model := NormalizeResponseModel(header(name)); model != "" {
			return model
		}
	}
	return ""
}

// PikewayOtherModel reports whether served names another model than declared. A
// dated snapshot of the same model is not another model.
func PikewayOtherModel(declared, served string) bool {
	declared, served = strings.ToLower(strings.TrimSpace(declared)), strings.ToLower(strings.TrimSpace(served))
	if declared == "" || served == "" {
		return false
	}
	return pikewayUndatedModel(declared) != pikewayUndatedModel(served)
}

// pikewayUndatedModel removes a trailing -YYYY-MM-DD.
func pikewayUndatedModel(model string) string {
	const date = len("-2006-01-02")
	if len(model) <= date {
		return model
	}
	suffix := model[len(model)-date:]
	for i := range len(suffix) {
		if i == 0 || i == 5 || i == 8 {
			if suffix[i] != '-' {
				return model
			}
		} else if suffix[i] < '0' || suffix[i] > '9' {
			return model
		}
	}
	return model[:len(model)-date]
}

// PikewayObserveServed keeps the model that a stream event's headers name.
// Model returns it in place of the declared model when the two differ.
func (o *ResponseModelObserver) PikewayObserveServed(payload []byte) {
	// Almost no event has headers. An escaped quotation in model text cannot match.
	if o == nil || !bytes.Contains(payload, []byte(`"headers"`)) || !gjson.ValidBytes(payload) {
		return
	}
	for _, path := range [...]string{"response.headers", "headers"} {
		found := false
		gjson.GetBytes(payload, path).ForEach(func(key, value gjson.Result) bool {
			for _, name := range pikewayServedHeaders {
				if value.Type == gjson.String && strings.EqualFold(key.Str, name) {
					if model := NormalizeResponseModel(value.Str); model != "" {
						o.pikewayServed, found = model, true
					}
				}
			}
			return !found
		})
		if found {
			return
		}
	}
}
