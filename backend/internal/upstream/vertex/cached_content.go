package vertex

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol/google"
)

// cached_content.go builds explicit cache addresses on Vertex, where a cache
// lives in one project and location and can serve only requests sent there.

var vertexCachedContentName = regexp.MustCompile(`^projects/[A-Za-z0-9_.:-]+/locations/([a-z0-9-]+)/cachedContents/[A-Za-z0-9_-]+$`)

// CachedContentCollection returns the URL that creates caches and the model
// resource name such a request must carry.
func CachedContentCollection(projectID, location, model string) (target, resource string, err error) {
	projectID, location = strings.TrimSpace(projectID), strings.TrimSpace(location)
	if projectID == "" {
		return "", "", errors.New("vertex project_id is required")
	}
	if location == "" {
		location = google.VertexDefaultLocation
	}
	if !vertexLocationPattern.MatchString(location) {
		return "", "", fmt.Errorf("invalid vertex location: %s", location)
	}
	target = fmt.Sprintf("https://%s/v1/projects/%s/locations/%s/cachedContents", google.VertexAPIHost(location), url.PathEscape(projectID), url.PathEscape(location))
	return target, fmt.Sprintf("projects/%s/locations/%s/publishers/google/models/%s", projectID, location, model), nil
}

// CachedContentURL returns the URL of a stored cache from its resource name.
func CachedContentURL(name string) (string, error) {
	match := vertexCachedContentName.FindStringSubmatch(name)
	if match == nil {
		return "", errors.New("invalid vertex cached content name")
	}
	return fmt.Sprintf("https://%s/v1/%s", google.VertexAPIHost(match[1]), name), nil
}
