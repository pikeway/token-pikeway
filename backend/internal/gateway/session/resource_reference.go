package session

import (
	"bytes"
	"context"
	"net/url"
	"strings"
	"unicode"

	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// resource_reference.go checks the upstream resources that a request names:
// files, containers, vector stores, skills, stored prompts and generated audio.
// An upstream resolves them for every caller of the account, like the stored
// history in history_reference.go, so they follow the same ownership records.
//
// The whole JSON tree is searched, because tool definitions, tool outputs and
// message parts nest these fields in many ways and new ones keep appearing. Only
// values that users define freely, such as JSON Schemas and tool arguments, are
// left out.
//
// Answers describe resources too, and clients replay those descriptions with the
// conversation. An unowned resource is removed from them instead of ending the
// conversation, because the upstream does not need it to read the text.
// @project-doc docs/architecture/gateway_request_lifecycle.md#upstream_resource_ownership

const (
	// singleResource is a field that holds one identifier.
	singleResource resourceShape = iota + 1
	// resourceList is a field that holds an array of identifiers.
	resourceList
	// resourceObject is an object with the identifier in id. A plain string means
	// something else, such as the text of a prompt.
	resourceObject
	// resourceOrObject is either an identifier or an object with one.
	resourceOrObject

	// sharedResourcesWildcard shares every resource with the whole group.
	sharedResourcesWildcard = "*"

	// unavailableContainer replaces a container that the caller does not own in a
	// replayed tool call, where the field is required. It matches no container.
	unavailableContainer = "cntr_unavailable"

	// longestResourceKey bounds the field names worth normalizing.
	longestResourceKey = 32
)

var (
	// resourceFields lists the fields that name upstream resources, by the
	// spelling resourceKey returns.
	resourceFields = map[string]resourceField{
		"fileid":               {singleResource, "file_id"},
		"containerid":          {singleResource, "container_id"},
		"skillid":              {singleResource, "skill_id"},
		"fileids":              {resourceList, "file_ids"},
		"vectorstoreids":       {resourceList, "vector_store_ids"},
		"collectionids":        {resourceList, "collection_ids"},
		"filesearchstorenames": {resourceList, "fileSearchStoreNames"},
		"prompt":               {resourceObject, "prompt"},
		"audio":                {resourceObject, "audio"},
		"voice":                {resourceObject, "voice"},
		"container":            {resourceOrObject, "container"},
	}

	// freeFormFields lists values whose keys belong to the user, by the spelling
	// resourceKey returns. An upstream reads no identifiers from them.
	freeFormFields = map[string]bool{
		"parameters": true, "parametersjsonschema": true,
		"schema": true, "inputschema": true, "outputschema": true, "jsonschema": true,
		"responseschema": true, "responsejsonschema": true,
		"arguments": true, "args": true, "inputexamples": true,
		"metadata": true, "clientmetadata": true, "labels": true,
	}
)

// resourceShape tells how a field carries identifiers.
type resourceShape uint8

// resourceField describes one field that names upstream resources.
type resourceField struct {
	shape resourceShape
	label string // name shown to the client
}

// resourceCheck authorizes the resources of one request.
type resourceCheck struct {
	ctx      context.Context
	owners   *HistoryOwners
	caller   HistoryCaller
	verified map[string]bool // lookups already made
	cause    error           // last failed lookup
}

// AuthorizeResources checks every upstream resource that body names. It returns
// the body to forward, or the denial to present. Entries that speak a history
// protocol use Authorize, which includes this check.
func (o *HistoryOwners) AuthorizeResources(ctx context.Context, caller HistoryCaller, body []byte) ([]byte, *HistoryDenial) {
	if !namesResource(body) {
		return body, nil
	}
	check := &resourceCheck{ctx: ctx, owners: o, caller: caller, verified: make(map[string]bool)}
	forwarded, unowned := check.object("", wirejson.ParseView(body), false)
	if unowned != "" {
		return nil, &HistoryDenial{
			Reason: "resource_owner_mismatch", Code: historyStateCode, Cause: check.cause,
			Message: unowned + " is not available for this user",
		}
	}
	return []byte(forwarded), nil
}

// object checks the members of obj, which is stored under key. It returns the
// JSON to forward, or the label of a field whose resource the caller does not
// own. replayed marks the content of a tool call from an earlier answer.
func (r *resourceCheck) object(key string, obj gjson.Result, replayed bool) (forward, unowned string) {
	kind := strings.ToLower(strings.TrimSpace(obj.Get("type").String()))
	replayed = replayed || strings.HasSuffix(kind, "_call")
	edits := make(map[int]string) // replacement values by position; empty removes
	position := -1
	obj.ForEach(func(name, value gjson.Result) bool {
		position++
		field := resourceKey(name.Str)
		switch {
		case freeForm(key, kind, field):
			return true
		case field == "skillid" && builtInSkill(kind, value.String()):
			return true
		}
		if label := r.field(field, value); label != "" {
			switch {
			case key == "results":
				// A file search result remains readable without its file.
				edits[position] = ""
			case replayed && field == "containerid":
				edits[position] = `"` + unavailableContainer + `"`
			default:
				unowned = label
				return false
			}
			return true
		}
		var raw string
		if raw, unowned = r.value(field, value, replayed); unowned != "" {
			return false
		}
		if raw != value.Raw {
			edits[position] = raw
		}
		return true
	})
	if unowned != "" || len(edits) == 0 {
		return obj.Raw, unowned
	}
	return replaceMembers(obj, edits), ""
}

// value checks the objects in value, which is stored under key.
func (r *resourceCheck) value(key string, value gjson.Result, replayed bool) (forward, unowned string) {
	switch {
	case value.IsObject():
		return r.object(key, value, replayed)
	case !value.IsArray():
		return value.Raw, ""
	}
	edits := make(map[int]string)
	position := -1
	value.ForEach(func(_, element gjson.Result) bool {
		position++
		var raw string
		if raw, unowned = r.value(key, element, replayed); unowned != "" {
			if !describesResource(key, element) {
				return false
			}
			raw, unowned = "", ""
		}
		if raw != element.Raw {
			edits[position] = raw
		}
		return true
	})
	if unowned != "" || len(edits) == 0 {
		return value.Raw, unowned
	}
	return replaceMembers(value, edits), ""
}

// field checks the identifiers that value holds directly. It returns the label
// of the field when one of them is not available.
func (r *resourceCheck) field(name string, value gjson.Result) string {
	field, listed := resourceFields[name]
	if !listed {
		if namesFile(name) && !r.filesOwned(value) {
			return "file URI"
		}
		return ""
	}
	if value.IsObject() && field.shape >= resourceObject {
		value = value.Get("id")
	} else if field.shape == resourceObject {
		return ""
	}
	identifiers := []gjson.Result{value}
	if field.shape == resourceList && value.IsArray() {
		identifiers = value.Array()
	}
	for _, identifier := range identifiers {
		// A malformed value is unowned, because it cannot be looked up.
		if filledReference(identifier) && !r.owned(strings.TrimSpace(identifier.String())) {
			return field.label
		}
	}
	return ""
}

// filesOwned checks a URL, or a list of them, for files stored at the upstream.
func (r *resourceCheck) filesOwned(value gjson.Result) bool {
	if value.IsArray() {
		for _, element := range value.Array() {
			if !element.IsObject() && !r.filesOwned(element) {
				return false
			}
		}
		return true
	}
	id := storedFile(value.Str)
	return id == "" || r.owned(id)
}

// owned reports whether the caller may use the resource.
func (r *resourceCheck) owned(id string) bool {
	if owned, known := r.verified[id]; known {
		return owned
	}
	owned := r.caller.shares(id)
	if !owned {
		var err error
		if owned, err = r.owners.ownsItem(r.ctx, r.caller, id); err != nil {
			r.cause = err
		}
	}
	r.verified[id] = owned
	return owned
}

// shares reports a resource that the group's administrator gave to all its users.
func (c HistoryCaller) shares(id string) bool {
	for _, shared := range c.Shared {
		if shared == sharedResourcesWildcard || shared == id || storedFile(shared) == id {
			return true
		}
	}
	return false
}

// namesResource reports whether body may name an upstream resource. It reads the
// body once and skips long strings quickly, so that ordinary requests with large
// images are not parsed again.
func namesResource(body []byte) bool {
	for {
		start := bytes.IndexByte(body, '"')
		if start < 0 {
			return false
		}
		body = body[start+1:]
		end := closingQuote(body)
		if end < 0 {
			return false
		}
		text, rest := body[:end], body[end+1:]
		body = rest
		if next := bytes.TrimLeft(rest, " \t\r\n"); len(next) > 0 && next[0] == ':' {
			if bytes.IndexByte(text, '\\') >= 0 {
				return true // an escaped name is rare enough to read in full
			}
			if _, listed := resourceFields[resourceKey(string(text))]; listed {
				return true
			}
			continue
		}
		if mayLocateFile(text) {
			return true
		}
	}
}

// mayLocateFile reports whether a raw JSON string names a stored file.
func mayLocateFile(text []byte) bool {
	text = bytes.TrimLeft(text, " ")
	if len(text) == 0 || bytes.IndexByte([]byte("hHfFmM\\"), text[0]) < 0 {
		return false
	}
	location := string(text)
	if bytes.IndexByte(text, '\\') >= 0 {
		location = gjson.Parse(`"` + location + `"`).Str
	}
	return storedFile(location) != ""
}

// closingQuote returns the position of the quote that ends a JSON string.
func closingQuote(text []byte) int {
	for from := 0; ; {
		at := bytes.IndexByte(text[from:], '"')
		if at < 0 {
			return -1
		}
		at += from
		escapes := 0
		for escapes < at && text[at-1-escapes] == '\\' {
			escapes++
		}
		if escapes%2 == 0 {
			return at
		}
		from = at + 1
	}
}

// resourceKey returns name without underscores and in lower case, so that the
// snake and camel case spellings of a field are equal. Decoders that fold case
// accept every other spelling as well.
func resourceKey(name string) string {
	if len(name) > longestResourceKey {
		return ""
	}
	return strings.Map(func(c rune) rune {
		if c == '_' {
			return -1
		}
		return unicode.ToLower(unicode.ToUpper(c))
	}, name)
}

// freeForm reports a member whose content the user defines. parent and kind are
// the field and the type of the object that holds it.
func freeForm(parent, kind, field string) bool {
	switch field {
	case "input":
		// The parent matters: a request may not call its own input a tool argument.
		return parent == "content" && strings.HasSuffix(kind, "tool_use")
	case "response":
		return parent == "functionresponse" || parent == "functiondeclarations"
	}
	return freeFormFields[field]
}

// builtInSkill reports a skill that the vendor offers to every account.
func builtInSkill(kind, id string) bool {
	return kind == "anthropic" || strings.HasPrefix(id, "openai-")
}

// describesResource reports an array element that only tells which resource an
// earlier answer used. The answer remains complete without it.
func describesResource(array string, element gjson.Result) bool {
	return array == "annotations" || array == "citations" ||
		strings.HasSuffix(element.Get("type").String(), "code_execution_output")
}

// namesFile reports a field whose string is the location of a file.
func namesFile(field string) bool {
	switch field {
	case "image", "images", "mask", "markup", "data", "filedata":
		return true
	}
	field = strings.TrimSuffix(field, "s")
	return strings.HasSuffix(field, "url") || strings.HasSuffix(field, "uri")
}

// storedFile returns the identifier of a file that location names in an account's
// own storage, or empty for a public address and for inline data.
func storedFile(location string) string {
	location = strings.TrimSpace(location)
	scheme, _, _ := strings.Cut(location, "/")
	switch strings.ToLower(scheme) {
	case "ms:", "files":
		return location
	case "http:", "https:":
	default:
		return ""
	}
	// Only the Gemini API resolves its addresses with the account's credentials.
	if !strings.Contains(strings.ToLower(location), "generativelanguage.") {
		return ""
	}
	if parsed, err := url.Parse(location); err == nil {
		if _, name, found := strings.Cut(parsed.Path, "/files/"); found {
			return "files/" + name
		}
	}
	return location
}

// replaceMembers writes an object or array with edits applied by position. An
// empty edit removes the member.
func replaceMembers(value gjson.Result, edits map[int]string) string {
	brackets := "[]"
	if value.IsObject() {
		brackets = "{}"
	}
	var out strings.Builder
	out.Grow(len(value.Raw))
	out.WriteByte(brackets[0])
	position := -1
	value.ForEach(func(name, member gjson.Result) bool {
		position++
		raw := member.Raw
		if edit, edited := edits[position]; edited {
			raw = edit
		}
		if raw == "" {
			return true
		}
		if out.Len() > 1 {
			out.WriteByte(',')
		}
		if value.IsObject() {
			out.WriteString(name.Raw)
			out.WriteByte(':')
		}
		out.WriteString(raw)
		return true
	})
	out.WriteByte(brackets[1])
	return out.String()
}
