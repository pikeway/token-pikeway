package ark

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

// tasks.go reads Ark task requests and receipts and builds their addresses.
// Task bodies belong to the client and pass through unchanged apart from the
// model. Only fields that admission, moderation or billing needs are read here,
// so new Ark parameters work without a gateway release.

// Task operations and the path they share.
const (
	Create Operation = "create" // submit a new task
	Status Operation = "status" // read one task
	Delete Operation = "delete" // cancel a queued task or remove its record

	// tasksPath is the task collection below an Ark API version root.
	tasksPath = "/contents/generations/tasks"
)

// Operation names one Ark task request.
type Operation string

// TaskRequest carries the creation fields that the gateway reads.
type TaskRequest struct {
	Model     string   // requested model or inference endpoint
	Prompt    string   // text parts joined by newlines
	ImageURLs []string // reference images in request order
}

// TaskStatus carries the task fields used by diagnostics and billing.
type TaskStatus struct {
	Model string // model reported by Ark
	State string // running, completed, failed, canceled, or empty when unknown
	// OutputTokens is the billable quantity of a completed video. Ark reports it
	// as completion_tokens and charges no input tokens.
	OutputTokens int
	// UsageState separates a missing counter from an invalid one.
	UsageState protocol.UsageState
}

// Method returns the HTTP method of the operation.
func (o Operation) Method() string {
	switch o {
	case Create:
		return http.MethodPost
	case Delete:
		return http.MethodDelete
	default:
		return http.MethodGet
	}
}

// ParseTaskRequest validates the fields that the gateway depends on. A callback
// would deliver the finished video without a status read, which is where usage
// is observed, so callback_url is refused instead of serving unbilled output.
func ParseTaskRequest(body []byte) (TaskRequest, error) {
	var out TaskRequest
	root := gjson.ParseBytes(body)
	if !gjson.ValidBytes(body) || !root.IsObject() {
		return out, errors.New("request body must be a JSON object")
	}
	// Decoders disagree on repeated keys. Reject them so that the checked model
	// and callback are the ones Ark sees.
	seen := map[string]bool{}
	duplicate := false
	root.ForEach(func(key, _ gjson.Result) bool {
		duplicate = seen[key.String()]
		seen[key.String()] = true
		return !duplicate
	})
	if duplicate {
		return out, errors.New("request body contains a repeated field")
	}
	model := root.Get("model")
	out.Model = strings.TrimSpace(model.String())
	if model.Type != gjson.String || out.Model == "" {
		return out, errors.New("model is required")
	}
	if callback := root.Get("callback_url"); callback.Exists() && callback.Type != gjson.Null && callback.String() != "" {
		return out, errors.New("callback_url is not supported; read the task status instead")
	}
	content := root.Get("content")
	if !content.IsArray() || len(content.Array()) == 0 {
		return out, errors.New("content must be a non-empty array")
	}
	var texts []string
	for _, item := range content.Array() {
		switch item.Get("type").String() {
		case "text":
			if text := strings.TrimSpace(item.Get("text").String()); text != "" {
				texts = append(texts, text)
			}
		case "image_url":
			if image := strings.TrimSpace(item.Get("image_url.url").String()); image != "" {
				out.ImageURLs = append(out.ImageURLs, image)
			}
		}
	}
	out.Prompt = strings.Join(texts, "\n")
	return out, nil
}

// ModerationBody returns the prompt and reference images in the Images request
// shape, or nil when the task has neither.
func (r TaskRequest) ModerationBody() []byte {
	payload := map[string]any{}
	if r.Prompt != "" {
		payload["prompt"] = r.Prompt
	}
	if len(r.ImageURLs) > 0 {
		images := make([]map[string]string, len(r.ImageURLs))
		for i, image := range r.ImageURLs {
			images[i] = map[string]string{"image_url": image}
		}
		payload["images"] = images
	}
	if len(payload) == 0 {
		return nil
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	return body
}

// TaskURL joins a validated base address with the task path. The base may be an
// origin, a relay prefix, or a root that already ends in /v3.
func TaskURL(base string, operation Operation, taskID string) (string, error) {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return "", errors.New("ark base URL is required")
	}
	if !strings.HasSuffix(base, "/v3") {
		base += "/api/v3"
	}
	if operation == Create {
		return base + tasksPath, nil
	}
	taskID = strings.TrimSpace(taskID)
	if err := upstream.ValidateUpstreamPathSegment("Ark task ID", taskID); err != nil {
		return "", err
	}
	return base + tasksPath + "/" + url.PathEscape(taskID), nil
}

// CreatedTaskID returns the task identifier of a creation reply. An identifier
// that later requests could not address counts as missing.
func CreatedTaskID(body []byte) string {
	if !gjson.ValidBytes(body) {
		return ""
	}
	id := gjson.GetBytes(body, "id")
	if id.Type != gjson.String || !upstream.IsSafeUpstreamPathSegment(id.String()) {
		return ""
	}
	return id.String()
}

// ParseTaskStatus reads a status reply. Usage counts only once Ark reports
// success; earlier or failed states never produce a billable quantity.
func ParseTaskStatus(body []byte) TaskStatus {
	var out TaskStatus
	if !gjson.ValidBytes(body) {
		return out
	}
	root := gjson.ParseBytes(body)
	out.Model = strings.TrimSpace(root.Get("model").String())
	switch strings.ToLower(strings.TrimSpace(root.Get("status").String())) {
	case "succeeded":
		out.State = "completed"
	case "failed", "expired":
		out.State = "failed"
	case "cancelled", "canceled":
		out.State = "canceled"
	case "queued", "running":
		out.State = "running"
	}
	if out.State != "completed" {
		return out
	}
	usage := root.Get("usage")
	out.UsageState = protocol.InspectUsage(usage)
	if out.UsageState == protocol.UsageValid {
		out.OutputTokens = int(usage.Get("completion_tokens").Int())
	}
	return out
}

// TaskKey namespaces an Ark identifier for ownership and billing, so that a task
// of another video platform can never resolve to it.
func TaskKey(id string) string {
	if id = strings.TrimSpace(id); id == "" {
		return ""
	}
	return "ark:" + id
}
