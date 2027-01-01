package traffichook

import (
	"bytes"
	"encoding/json"

	"github.com/tidwall/gjson"
)

// event_frame.go reads and rebuilds server-sent event frames. Only frames that
// carry one JSON object reach an extension. Comments, heartbeats, and end
// markers such as [DONE] keep a connection alive or close it and pass through
// unread, as do error events and payloads that are not an object.

// heartbeatEvents only keep a connection open.
var heartbeatEvents = map[string]bool{"ping": true, "keepalive": true}

// NextFrame splits the first complete frame, including its blank line, from a
// buffer. It returns a nil frame while the buffer holds no complete frame.
func NextFrame(buffer []byte) (frame, rest []byte) {
	start := 0
	for start < len(buffer) {
		end := bytes.IndexByte(buffer[start:], '\n')
		if end < 0 {
			return nil, buffer
		}
		line := bytes.TrimSuffix(buffer[start:start+end], []byte("\r"))
		start += end + 1
		if len(line) == 0 {
			return buffer[:start], buffer[start:]
		}
	}
	return nil, buffer
}

// ReadFrame returns the event name and JSON object of one frame. A false
// result means that the frame must be delivered unchanged.
func ReadFrame(frame []byte) (name string, body []byte, ok bool) {
	lines := 0
	for line := range bytes.Lines(frame) {
		field, value := fieldOf(line)
		switch string(field) {
		case "event":
			name = string(value)
		case "data":
			if lines++; lines > 1 {
				body = append(append(bytes.Clone(body), '\n'), value...)
				continue
			}
			body = value
		}
	}
	if lines == 0 || heartbeatEvents[name] {
		return name, nil, false
	}
	if _, ok := ReadEvent(body); !ok {
		return name, nil, false
	}
	return name, body, true
}

// ReadEvent returns the event type of a payload and reports whether an
// extension may read it. Heartbeats, errors, and payloads that are not one
// JSON object stay with the gateway.
func ReadEvent(body []byte) (kind string, ok bool) {
	if !gjson.ValidBytes(body) {
		return "", false
	}
	root := gjson.ParseBytes(body)
	kind = eventType(root)
	return kind, root.IsObject() && !heartbeatEvents[kind] && !isError(root)
}

// WriteFrame returns the frame with its payload replaced. The payload becomes
// one line; names, identifiers, and line endings of other fields stay.
func WriteFrame(frame, body []byte) ([]byte, error) {
	var compact bytes.Buffer
	if err := json.Compact(&compact, body); err != nil {
		return nil, err
	}
	result := make([]byte, 0, len(frame)+compact.Len())
	written := false
	for line := range bytes.Lines(frame) {
		if field, _ := fieldOf(line); string(field) != "data" {
			result = append(result, line...)
			continue
		}
		if !written {
			result = append(append(append(result, "data: "...), compact.Bytes()...), '\n')
			written = true
		}
	}
	return result, nil
}

// fieldOf splits one line into its field name and value without the line end.
func fieldOf(line []byte) (field, value []byte) {
	line = bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))
	field, value, _ = bytes.Cut(line, []byte(":"))
	return field, bytes.TrimPrefix(value, []byte(" "))
}
