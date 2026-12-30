package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// pikeway_grok_catalog.go scopes advisory catalog observations to their source
// and publishes them with credential and previous-snapshot compare-and-swap.

// PikewayGrokCatalogMetadata extends legacy observations without discarding history.
type PikewayGrokCatalogMetadata struct {
	Scope            string                     `json:"scope,omitempty"`
	SuccessStartedAt string                     `json:"success_started_at,omitempty"`
	LastAttempt      *PikewayGrokCatalogAttempt `json:"last_attempt,omitempty"`
}

// PikewayGrokCatalogAttempt records a completed attempt without making old models fresh.
type PikewayGrokCatalogAttempt struct {
	StartedAt  string `json:"started_at"`
	FinishedAt string `json:"finished_at"`
	Status     string `json:"status"`
	Scope      string `json:"scope"`
}

// PikewayGrokCatalogStore compares the captured credentials and catalog atomically.
type PikewayGrokCatalogStore interface {
	GetByID(context.Context, int64) (*Record, error)
	SavePikewayGrokCatalog(context.Context, UsageObservationVersion, any, *GrokObservedModelsSnapshot) (bool, error)
}

// PikewayGrokCatalogObserver owns observation persistence for both sync entry points.
type PikewayGrokCatalogObserver struct {
	Store   PikewayGrokCatalogStore
	BaseURL func(context.Context, *Record) string
}

// Query fetches using a frozen destination. Token rotation is accepted only when
// a stable account subject and every other source field still match. Unsaved
// previews never write a provider. Failed or empty attempts retain prior models.
func (o *PikewayGrokCatalogObserver) Query(ctx context.Context, value *Record, fetch func(context.Context, *Record) ([]string, error), force bool) ([]string, error) {
	if value == nil {
		return nil, nil
	}
	value = CloneRecord(value)
	base := o.BaseURL(ctx, value)
	scope := pikewayGrokCatalogScope(value, base)
	if scope == "" {
		return nil, errors.New("invalid Grok catalog source")
	}
	if !force && pikewayGrokCatalogFresh(ParseGrokObservedModels(value.Extra), scope, time.Now()) {
		return nil, nil
	}
	started := time.Now().UTC()
	if value.Credentials == nil {
		value.Credentials = map[string]any{}
	}
	value.Credentials["base_url"] = base
	models, fetchErr := fetch(ctx, value)
	finished := time.Now().UTC()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if value.ID <= 0 || o.Store == nil {
		return models, fetchErr
	}
	// Reread permits harmless same-account token rotation while retaining a full
	// credential CAS at the actual write. A changed destination or subject drops
	// this result, including a failed attempt from the replaced source.
	for range 3 {
		current, err := o.Store.GetByID(ctx, value.ID)
		if err != nil {
			return models, errors.Join(fetchErr, err)
		}
		if current == nil || pikewayGrokCatalogScope(current, o.BaseURL(ctx, current)) != scope {
			return models, ErrUsageObservationChanged
		}
		previous := ParseGrokObservedModels(current.Extra)
		next := &GrokObservedModelsSnapshot{}
		if previous != nil {
			*next = *previous
			next.Models = slices.Clone(previous.Models)
		}
		stamp := started.Format(time.RFC3339Nano)
		replaceAttempt := true
		if next.LastAttempt != nil {
			last, err := time.Parse(time.RFC3339Nano, next.LastAttempt.StartedAt)
			replaceAttempt = err != nil || last.After(finished) || started.After(last)
		}
		status := "success"
		if fetchErr != nil || len(models) == 0 {
			status = "failed"
		}
		if replaceAttempt {
			next.LastAttempt = &PikewayGrokCatalogAttempt{StartedAt: stamp, FinishedAt: finished.Format(time.RFC3339Nano), Status: status, Scope: scope}
		}
		previousSuccess, successTimeErr := time.Parse(time.RFC3339Nano, next.SuccessStartedAt)
		replaceSuccess := status == "success" && (successTimeErr != nil || previousSuccess.After(finished) || started.After(previousSuccess))
		if !replaceAttempt && !replaceSuccess {
			return models, fetchErr
		}
		if replaceSuccess {
			next.Models = slices.Clone(models)
			next.FetchedAt = finished.Format(time.RFC3339Nano)
			next.Source, next.Scope, next.SuccessStartedAt = "upstream_v1_models", scope, stamp
		}
		applied, err := o.Store.SavePikewayGrokCatalog(ctx, ObserveUsageVersion(current), current.Extra, next)
		if err != nil {
			return models, errors.Join(fetchErr, err)
		}
		if applied {
			return models, fetchErr
		}
	}
	return models, errors.Join(fetchErr, ErrUsageObservationChanged)
}

func syncPikewayGrokObservedModels(ctx context.Context, options GrokModelsOptions, value *Record) error {
	_, err := options.Observer.Query(ctx, value, func(ctx context.Context, value *Record) ([]string, error) {
		token := strings.TrimSpace(value.GetGrokAccessToken())
		if token == "" && options.Token != nil {
			var err error
			token, err = options.Token(ctx, value)
			if err != nil {
				return nil, err
			}
		}
		if strings.TrimSpace(token) == "" {
			return nil, errors.New("Grok model token unavailable")
		}
		return options.Fetch(ctx, value, token)
	}, false)
	return err
}

func pikewayGrokCatalogFresh(snapshot *GrokObservedModelsSnapshot, scope string, now time.Time) bool {
	if snapshot == nil || snapshot.Scope != scope || len(snapshot.Models) == 0 {
		return false
	}
	fetched, err := time.Parse(time.RFC3339Nano, snapshot.FetchedAt)
	return err == nil && !fetched.After(now) && now.Sub(fetched) < GrokObservedModelsTTL
}

// Only a stable subject permits rotating tokens without changing catalog scope.
// A token-only OAuth row falls back to its exact authentication identity.
func pikewayGrokCatalogScope(value *Record, base string) string {
	credentials := CloneValues(value.Credentials)
	if value.Type == "oauth" && strings.TrimSpace(value.GetCredential("sub")) != "" {
		for _, key := range []string{"access_token", "refresh_token", "expires_at", "token_type"} {
			delete(credentials, key)
		}
	}
	delete(credentials, "base_url")
	source := map[string]any{"id": value.ID, "platform": value.Platform, "type": value.Type, "status": value.Status, "base": strings.TrimRight(strings.TrimSpace(base), "/"), "credentials": credentials, "proxy_id": value.ProxyID}
	for _, key := range []string{"header_overrides", "enable_tls_fingerprint", "tls_fingerprint_profile_id", "tls_fingerprint_router_id"} {
		source[key] = value.Extra[key]
	}
	encoded, err := json.Marshal(source)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}
