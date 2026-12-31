package gemini

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// cached_content.go reads and writes the cachedContents wire format.
// Clients see gateway-owned cache names. Only the expiration, model, and display
// name are interpreted; the cached contents themselves reach Google unchanged.

const (
	// CachedContentPrefix starts every cache resource name outside Vertex.
	CachedContentPrefix = "cachedContents/"

	cachedContentDefaultTTL      = time.Hour
	cachedContentMaxDisplayRunes = 128
)

var (
	errCachedContentTTL    = errors.New(`ttl must be a duration string such as "3600s"`)
	errCachedContentExpire = errors.New("expireTime must be an RFC 3339 timestamp")
	errCachedContentObject = errors.New("request body must be a JSON object")

	// cachedContentAliases lists the snake_case spelling Google also accepts for
	// each interpreted metadata field.
	cachedContentAliases = map[string]string{
		"display_name":   "displayName",
		"expire_time":    "expireTime",
		"create_time":    "createTime",
		"update_time":    "updateTime",
		"usage_metadata": "usageMetadata",
	}
)

// CachedContentCreate is a validated creation request.
type CachedContentCreate struct {
	Model       string // client model without the models/ prefix
	DisplayName string
	TTL         time.Duration // whole seconds
	fields      map[string]json.RawMessage
}

// CachedContentResource is the metadata Google returns for a stored cache.
type CachedContentResource struct {
	Name       string
	Tokens     int
	ExpireTime time.Time // zero when absent
}

// CachedContentReference locates the cache named by a generation or count request.
type CachedContentReference struct {
	Name  string
	paths []string
}

// ParseCachedContentCreate validates a creation body. A request without an
// expiration gets Google's default of one hour, and none may exceed limit.
func ParseCachedContentCreate(body []byte, now time.Time, limit time.Duration) (*CachedContentCreate, error) {
	fields, err := cachedContentFields(body)
	if err != nil {
		return nil, err
	}
	out := &CachedContentCreate{fields: fields}
	var model string
	if err := cachedContentString(fields, "model", &model); err != nil {
		return nil, err
	}
	out.Model = strings.TrimPrefix(strings.TrimSpace(model), "models/")
	if out.Model == "" {
		return nil, errors.New("model is required")
	}
	if err := cachedContentString(fields, "displayName", &out.DisplayName); err != nil {
		return nil, err
	}
	if utf8.RuneCountInString(out.DisplayName) > cachedContentMaxDisplayRunes {
		return nil, fmt.Errorf("displayName must be at most %d characters", cachedContentMaxDisplayRunes)
	}
	if out.TTL, err = cachedContentTTL(fields, now, limit); err != nil {
		return nil, err
	}
	if out.TTL == 0 {
		out.TTL = min(cachedContentDefaultTTL, limit)
	}
	for _, key := range []string{"name", "model", "displayName", "ttl", "expireTime", "createTime", "updateTime", "usageMetadata"} {
		delete(fields, key)
	}
	return out, nil
}

// UpstreamBody encodes the request for Google under the selected model resource.
func (r *CachedContentCreate) UpstreamBody(model, displayName string) ([]byte, error) {
	out := make(map[string]any, len(r.fields)+3)
	for key, value := range r.fields {
		out[key] = value
	}
	out["model"], out["displayName"], out["ttl"] = model, displayName, CachedContentTTL(r.TTL)
	return json.Marshal(out)
}

// ParseCachedContentPatch returns the new lifetime counted from now. Google
// allows no other field of a stored cache to change.
func ParseCachedContentPatch(body []byte, updateMask string, now time.Time, limit time.Duration) (time.Duration, error) {
	fields, err := cachedContentFields(body)
	if err != nil {
		return 0, err
	}
	names := strings.Split(updateMask, ",")
	for key := range fields {
		if key != "name" {
			names = append(names, key)
		}
	}
	for _, name := range names {
		switch strings.TrimSpace(name) {
		case "", "ttl", "expireTime", "expire_time":
		default:
			return 0, errors.New("only ttl or expireTime can be updated")
		}
	}
	ttl, err := cachedContentTTL(fields, now, limit)
	if err == nil && ttl == 0 {
		err = errors.New("ttl or expireTime is required")
	}
	return ttl, err
}

// CachedContentTTL formats a lifetime as the whole seconds Google expects.
func CachedContentTTL(ttl time.Duration) string {
	return strconv.FormatInt(int64(ttl/time.Second), 10) + "s"
}

// ParseCachedContentResource reads the metadata of a stored cache.
func ParseCachedContentResource(body []byte) CachedContentResource {
	out := CachedContentResource{
		Name:   strings.TrimSpace(gjson.GetBytes(body, "name").String()),
		Tokens: int(gjson.GetBytes(body, "usageMetadata.totalTokenCount").Int()),
	}
	// An unreadable timestamp leaves the zero time, and callers then keep the
	// expiration they asked for.
	out.ExpireTime, _ = time.Parse(time.RFC3339Nano, gjson.GetBytes(body, "expireTime").String())
	return out
}

// FindCachedContent returns the cache a generation or count body names, or nil.
// Spellings the gateway would not rewrite are refused, because Google would
// otherwise resolve them under whichever provider was selected.
func FindCachedContent(body []byte) (*CachedContentReference, error) {
	// An escaped member name matches too, so escapes cannot skip the lookup.
	if !bytes.Contains(body, []byte("cached")) && !bytes.Contains(body, []byte(`\u`)) {
		return nil, nil
	}
	for _, path := range []string{"cached_content", "generateContentRequest.cached_content", "generate_content_request.cached_content", "generate_content_request.cachedContent"} {
		if gjson.GetBytes(body, path).Exists() {
			return nil, errors.New("cached content must be referenced as cachedContent")
		}
	}
	var out *CachedContentReference
	for _, path := range []string{"cachedContent", "generateContentRequest.cachedContent"} {
		value := gjson.GetBytes(body, path)
		if value.Type == gjson.Null {
			continue
		}
		if value.Type != gjson.String {
			return nil, errors.New("cachedContent must be a string")
		}
		name := strings.TrimSpace(value.Str)
		if name == "" {
			continue
		}
		if out == nil {
			out = &CachedContentReference{Name: name}
		} else if out.Name != name {
			return nil, errors.New("conflicting cachedContent references")
		}
		out.paths = append(out.paths, path)
	}
	return out, nil
}

// Rewrite returns body with the reference replaced by an upstream name.
func (r *CachedContentReference) Rewrite(body []byte, name string) ([]byte, error) {
	for _, path := range r.paths {
		var err error
		if body, err = sjson.SetBytes(body, path, name); err != nil {
			return nil, err
		}
	}
	return body, nil
}

// cachedContentFields decodes one object while keeping every value verbatim.
func cachedContentFields(body []byte) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil || fields == nil {
		return nil, errCachedContentObject
	}
	for alias, name := range cachedContentAliases {
		value, ok := fields[alias]
		if !ok {
			continue
		}
		if _, both := fields[name]; both {
			return nil, fmt.Errorf("only one of %s or %s may be set", name, alias)
		}
		delete(fields, alias)
		fields[name] = value
	}
	return fields, nil
}

func cachedContentString(fields map[string]json.RawMessage, name string, out *string) error {
	if raw, ok := fields[name]; ok && json.Unmarshal(raw, out) != nil {
		return fmt.Errorf("%s must be a string", name)
	}
	return nil
}

// cachedContentTTL reads ttl or expireTime, rounded up to whole seconds.
// Zero means that the request sets neither.
func cachedContentTTL(fields map[string]json.RawMessage, now time.Time, limit time.Duration) (time.Duration, error) {
	var ttl, expire string
	if cachedContentString(fields, "ttl", &ttl) != nil {
		return 0, errCachedContentTTL
	}
	if cachedContentString(fields, "expireTime", &expire) != nil {
		return 0, errCachedContentExpire
	}
	var seconds float64
	switch {
	case ttl != "" && expire != "":
		return 0, errors.New("only one of ttl or expireTime may be set")
	case ttl != "":
		value, found := strings.CutSuffix(strings.TrimSpace(ttl), "s")
		var err error
		if seconds, err = strconv.ParseFloat(value, 64); err != nil || !found || math.IsNaN(seconds) {
			return 0, errCachedContentTTL
		}
	case expire != "":
		at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(expire))
		if err != nil {
			return 0, errCachedContentExpire
		}
		seconds = at.Sub(now).Seconds()
	default:
		return 0, nil
	}
	seconds = math.Ceil(seconds)
	if seconds <= 0 {
		return 0, errors.New("the expiration must be in the future")
	}
	if seconds > limit.Seconds() {
		return 0, fmt.Errorf("ttl exceeds the maximum allowed %ds", int64(limit.Seconds()))
	}
	return time.Duration(seconds) * time.Second, nil
}
