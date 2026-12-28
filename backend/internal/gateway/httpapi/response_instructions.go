package httpapi

import (
	"bytes"
	"encoding/json"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// response_instructions.go reports the client's own instructions in Responses.
// The gateway may add, replace or move instructions on the way upstream, and the
// upstream echoes what it received.

// clientInstructionsKey holds the instructions of the client request as compact
// JSON, or null when the request had none.
const clientInstructionsKey = "responses_client_instructions"

// RememberClientInstructions keeps the instructions of a Responses request for
// its response.
func RememberClientInstructions(c *gin.Context, body []byte) {
	raw := []byte("null")
	if value := gjson.GetBytes(body, "instructions"); value.Exists() {
		var compact bytes.Buffer
		if json.Compact(&compact, []byte(value.Raw)) == nil {
			raw = compact.Bytes()
		}
	}
	c.Set(clientInstructionsKey, raw)
}

// RestoreClientInstructions replaces echoed instructions in a Response or a
// stream event. Payloads without an echo, and those of other endpoints, stay
// unchanged.
func RestoreClientInstructions(c *gin.Context, payload []byte) []byte {
	if c == nil || !bytes.Contains(payload, []byte(`"instructions"`)) {
		return payload
	}
	stored, _ := c.Get(clientInstructionsKey)
	client, ok := stored.([]byte)
	if !ok {
		return payload
	}
	path := "instructions"
	if gjson.GetBytes(payload, "response").IsObject() {
		path = "response.instructions"
	}
	echo := gjson.GetBytes(payload, path)
	want := gjson.ParseBytes(client)
	if !echo.Exists() || echo.Raw == want.Raw || echo.Type == gjson.String && want.Type == gjson.String && echo.Str == want.Str {
		return payload
	}
	if restored, err := sjson.SetRawBytes(payload, path, client); err == nil {
		return restored
	}
	return payload
}
