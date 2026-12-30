package site

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
)

// pikeway_frontend_urls.go validates administrator-approved reset link bases and
// selects one only for an exact serialized browser Origin. Paths belong to the
// approved base, never to request input. Failed reads use the fixed default.

const PikewayFrontendURLAllowlistKey = "frontend_url_allowlist"

// PikewayFrontendURLSettings is private to administrator settings responses.
type PikewayFrontendURLSettings struct {
	FrontendURLAllowlist []string `json:"frontend_url_allowlist"` // approved password-reset bases
}

// PikewayValidateFrontendURLs rejects ambiguous origins and competing bases.
func PikewayValidateFrontendURLs(values []string) ([]string, error) {
	if len(values) > 32 {
		return nil, fmt.Errorf("frontend URL allowlist exceeds 32 entries")
	}
	out := make([]string, 0, len(values))
	seen := map[string]string{}
	for _, raw := range values {
		base := strings.TrimSpace(raw)
		u, err := pikewayFrontendBase(base)
		if err != nil {
			return nil, err
		}
		origin := u.Scheme + "://" + u.Host
		if previous, exists := seen[origin]; exists {
			if previous != base {
				return nil, fmt.Errorf("frontend URL allowlist has multiple bases for one origin")
			}
			continue
		}
		seen[origin] = base
		out = append(out, base)
	}
	return out, nil
}

func pikewayFrontendBase(base string) (*url.URL, error) {
	u, err := url.Parse(base)
	if err != nil || len(base) > 2048 || strings.ContainsAny(base, "\\\r\n\t #?") || u == nil ||
		(u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Opaque != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" {
		return nil, fmt.Errorf("frontend URL allowlist requires absolute http(s) bases without credentials, queries or fragments")
	}
	return u, nil
}

// PikewayPasswordResetFrontendURL never returns any part of an unapproved Origin.
func (s *DisplaySettings) PikewayPasswordResetFrontendURL(ctx context.Context, origin string) string {
	fallback := s.GetFrontendURL(ctx)
	raw, err := s.store.GetValue(ctx, PikewayFrontendURLAllowlistKey)
	if err != nil {
		return fallback
	}
	var values []string
	if json.Unmarshal([]byte(raw), &values) != nil {
		return fallback
	}
	values, err = PikewayValidateFrontendURLs(values)
	if err != nil {
		return fallback
	}
	for _, base := range values {
		u, _ := pikewayFrontendBase(base)
		if origin == u.Scheme+"://"+u.Host {
			return base
		}
	}
	return fallback
}

func pikewayPrepareFrontendURLs(updates map[string]string, value *AdminSettings) error {
	values, err := PikewayValidateFrontendURLs(value.FrontendURLAllowlist)
	if err != nil {
		return apperror.BadRequest("INVALID_FRONTEND_URL_ALLOWLIST", err.Error())
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return err
	}
	updates[PikewayFrontendURLAllowlistKey] = string(raw)
	return nil
}

func pikewayReadFrontendURLs(values map[string]string, value *AdminSettings) {
	_ = json.Unmarshal([]byte(values[PikewayFrontendURLAllowlistKey]), &value.FrontendURLAllowlist)
	if value.FrontendURLAllowlist == nil {
		value.FrontendURLAllowlist = []string{}
	}
}
