package provider

import (
	"context"
	"errors"
)

// refresh_import.go refreshes imported credentials under shared locks and
// conditional persistence checks.
// Imported credentials can retain an explicitly disabled or errored provider
// status and supplied token-version metadata. The import entry point therefore
// uses its selected persisted identity, shared refresh locks and shutdown
// tracking while leaving eligibility choices to the import flow.
//
// Under the lock it rereads ID, status and authentication identity before one
// exchange, then snapshots the attempted record for conditional persistence.
// Returned credentials are saved even when the caller was cancelled meanwhile. A
// comparison miss rereads the row: unrelated edits are kept and the credentials
// are saved on top, while newer credentials win without another exchange. The
// returned map is copied through CloneValues and saved with its metadata as
// supplied.

// RefreshImported exchanges once for an imported persisted identity and
// conditionally saves the returned credentials. Nil record or
// nil exchange is a successful skip; reached registration needs a nonnil context
// and consistent refresh lock key.
//
// The selected record stays stable through the locked reread and identity
// comparison. Credential values need to be JSON-encodable for that pre-exchange
// hash comparison to identify them: two encoding failures both produce empty
// digests that compare equal. Production conditional storage rejects
// unencodable expected credentials before persistence. The caller decides status
// eligibility, and returned metadata is saved as supplied rather than receiving
// a new coordinator token version.
// Cancellation after a successful exchange does not prevent persistence. A
// conflict with newer credentials returns nil and discards that exchange
// result. Supported credential containers are
// copied; unsupported mutable values retain CloneValues sharing and need caller
// stability.
func (api *OAuthRefreshAPI) RefreshImported(ctx context.Context, value *Record, key string, exchange func(context.Context, *Record) map[string]any) error {
	if value == nil || exchange == nil {
		return nil
	}
	if api == nil || api.providerRepo == nil {
		return errors.New("oauth refresh provider repository is not configured")
	}
	ctx, finish, err := api.beginRefresh(ctx)
	if err != nil {
		return err
	}
	defer finish()
	release, held, err := api.acquireRefreshLock(ctx, value.ID, key)
	if err != nil {
		return err
	}
	if held {
		return nil
	}
	defer release()
	if recovered, err := api.pikewaySaveUnsaved(ctx, value.ID, key); err != nil || recovered { // Pikeway
		return err
	}
	// Reread under the shared lock before exchange so imported source identity
	// can be compared against administrator updates that occurred after
	// selection.
	current, err := api.providerRepo.GetByID(ctx, value.ID)
	if err != nil {
		return err
	}
	// Digest equality can also accept two encoding failures, so JSON-encodable
	// credential observations are a caller requirement for this pre-exchange gate.
	if current == nil || current.ID != value.ID || current.Status != value.Status || RefreshCredentialIdentity(current) != RefreshCredentialIdentity(value) {
		return ErrRefreshProviderStateChanged
	}
	attempted := snapshotRefreshRecord(current)
	if err := ctx.Err(); err != nil {
		return err
	}
	credentials := exchange(ctx, current)
	if credentials == nil {
		return ctx.Err()
	}
	if api.activity.stopFailed() {
		// The store may be closed after an unfinished shutdown.
		return context.Canceled
	}
	// The exchange already happened upstream, so its result is saved even when
	// the caller has gone. Newer credentials in the row still win.
	_, _, err = api.pikewayPersist(ctx, key, attempted, CloneValues(credentials))
	return err
}
