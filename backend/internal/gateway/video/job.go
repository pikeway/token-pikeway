package video

import (
	"context"
	"fmt"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/gateway/completion"
	"github.com/TokenFlux/TokenRouter/internal/gateway/execution"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry"
)

// job.go binds creation to its owner and turns status or content receipts into
// a single claim. Task identity persists across HTTP requests and deployments.

// Submission captures request identities before a job can outlive its caller.
type Submission struct {
	GroupID                         *int64
	UserID, KeyID, ProviderID       int64
	Model, OriginalModel, StartedAt string
}

// TaskKey scopes an upstream identifier to the authenticated requester.
type TaskKey struct {
	ID            string
	UserID, KeyID int64
}

// Submit stores creation evidence without submitting a charge. The snapshot's
// creation time covers the original admission and any preceding attempts.
func (s *VideoTasks) Submit(ctx context.Context, in Submission, result *execution.Observation, observer VideoObserver) {
	pending := GrokVideoPendingBilling{
		Model: in.Model, OriginalModel: in.OriginalModel, BillingModel: firstNonEmpty(result.BillingModel, in.Model),
		UpstreamModel: result.UpstreamModel, VideoResolution: result.VideoResolution,
		VideoDurationSeconds: result.VideoDurationSeconds, CreatedAt: in.StartedAt,
	}
	s.TrackCreated(ctx, in.GroupID, result.ResponseID, in.UserID, in.KeyID, in.ProviderID, pending, observer)
}

// RecordState records even unbillable polls, before attempting to claim work.
// The diagnostic identity is scoped by Key. The financial alias is task-stable.
func (key TaskKey) RecordState(ctx context.Context, state string) {
	billingKey := completion.StableVideoRequestID(key.ID)
	telemetry.RecordRelatedRequest(ctx, telemetry.RequestRecord{
		RequestID: telemetry.StableRequestID(fmt.Sprintf("%d/%s", key.KeyID, billingKey)),
		State:     firstNonEmpty(state, "running"),
		Aliases:   []telemetry.RequestAlias{{Kind: "task", Value: key.ID}, {Kind: "billing", Value: billingKey}},
	})
}

// ClaimObservation joins the accepted status with the saved creation details.
// The status and content endpoints share the same claim. Only fields owned by
// settlement are replaced and the response observed by delivery stays intact.
func (s *VideoTasks) ClaimObservation(ctx context.Context, key TaskKey, observed *execution.Observation, observer VideoObserver) *execution.Observation {
	if observed == nil {
		return nil
	}
	value := s.PrepareCompletion(ctx, key.UserID, key.KeyID, key.ID, &VideoCompletion{
		RequestID: observed.RequestID, ResponseID: observed.ResponseID,
		Model: observed.Model, BillingModel: observed.BillingModel, UpstreamModel: observed.UpstreamModel,
		ImageCount: observed.ImageCount, VideoCount: observed.VideoCount,
		VideoResolution: observed.VideoResolution, VideoDurationSeconds: observed.VideoDurationSeconds, Duration: observed.Duration,
	}, time.Now, observer)
	if value == nil {
		return nil
	}
	merged := *observed
	merged.RequestID = value.RequestID
	merged.ResponseID = value.ResponseID
	merged.Model = value.Model
	merged.BillingModel = value.BillingModel
	merged.UpstreamModel = value.UpstreamModel
	merged.ImageCount = value.ImageCount
	merged.VideoCount = value.VideoCount
	merged.VideoResolution = value.VideoResolution
	merged.VideoDurationSeconds = value.VideoDurationSeconds
	merged.Duration = value.Duration
	return &merged
}

// ClaimTokens settles a completed job that the upstream measures in tokens. The
// model names come from the creation snapshot, because the status reply names the
// provider's model. Without a snapshot the reported model is the only identity
// left. A job without a valid positive token count keeps its claim for a later
// read. Video units stay zero, so the token price applies instead of seconds.
func (s *VideoTasks) ClaimTokens(ctx context.Context, key TaskKey, observed *execution.Observation, observer VideoObserver) *execution.Observation {
	if observed == nil || observed.VideoState != "completed" || observed.Usage.OutputTokens <= 0 {
		return nil
	}
	pending, err := s.LoadGrokVideoPendingBilling(ctx, key.ID, key.UserID, key.KeyID)
	if err != nil {
		videoNotice(observer, VideoNotice{Kind: "load_failed", TaskID: key.ID, Err: err})
		return nil
	}
	if pending == nil {
		videoNotice(observer, VideoNotice{Kind: "without_pending", TaskID: key.ID})
		pending = &GrokVideoPendingBilling{Model: observed.UpstreamResponseModel}
	}
	claimed, err := s.ClaimGrokVideoBilling(ctx, key.ID, key.UserID, key.KeyID)
	if err != nil {
		videoNotice(observer, VideoNotice{Kind: "claim_failed", TaskID: key.ID, Err: err})
		return nil
	}
	if !claimed {
		videoNotice(observer, VideoNotice{Kind: "already_claimed", TaskID: key.ID})
		return nil
	}
	merged := *observed
	merged.Model = pending.Model
	merged.BillingModel = firstNonEmpty(pending.BillingModel, pending.Model)
	merged.UpstreamModel = firstNonEmpty(pending.UpstreamModel, observed.UpstreamResponseModel)
	merged.ResponseID = key.ID
	merged.RequestID = completion.StableVideoRequestID(key.ID)
	if elapsed := GrokVideoE2EDuration(pending.CreatedAt, time.Now()); elapsed > 0 {
		merged.Duration = elapsed
	}
	return &merged
}
