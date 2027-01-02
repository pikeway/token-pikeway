package httpapi

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/gateway/admission"
	"github.com/TokenFlux/TokenRouter/internal/routing"
)

// selection_error.go converts provider selection diagnoses into HTTP failures
// and refines existing responses with concrete attempt errors. Admission
// diagnosis distinguishes unavailable models, rate limits and exhausted
// capacity; the HTTP mapping assigns the corresponding status, category and
// client message.
//
// Refinement reconstructs the diagnostic kind from the existing ModelNotFound
// flag and asks admission to interpret the concrete failure. An unchanged kind
// returns the original response, retaining its customized status and message.
// A changed kind receives a newly mapped response. Callers can therefore
// retain a specific unavailable response while still allowing a concrete
// failure to change its classification.

// maxSelectionRetryAfter bounds the hint sent to clients. Account cooldowns can
// last hours, and a client that sleeps that long misses providers added or
// recovered in between.
const maxSelectionRetryAfter = 5 * time.Minute

// SelectionErrorResponse holds the status, category, and message for a selection failure.
type SelectionErrorResponse struct {
	Status int // client HTTP status code
	// ErrType names the protocol category; Message holds the client failure
	// description.
	ErrType, Message string
	ModelNotFound    bool // model-configuration failure classification
	// RetryAfter is the earliest known pool recovery; zero means unknown.
	RetryAfter time.Duration // recovery hint for temporary failures
}

// SetRetryAfter publishes a known recovery time as whole seconds, rounded up.
// Unknown recovery and a missing Gin context leave the response headers alone.
func (r SelectionErrorResponse) SetRetryAfter(c *gin.Context) {
	if c == nil || r.RetryAfter <= 0 {
		return
	}
	pikewayNoteWait(c, r.RetryAfter) // Pikeway
	wait := min(r.RetryAfter, maxSelectionRetryAfter)
	c.Header("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
}

// selectionErrorResponse maps admission problem kinds to client status and
// category. Missing models use 404, rate limiting uses 429 and remaining kinds
// use 503; the supplied problem message is retained in each result.
func selectionErrorResponse(problem admission.SelectionProblem) SelectionErrorResponse {
	switch problem.Kind {
	case admission.SelectionModelNotFound:
		return SelectionErrorResponse{Status: http.StatusNotFound, ErrType: "model_not_found", Message: problem.Message, ModelNotFound: true}
	case admission.SelectionRateLimited:
		return SelectionErrorResponse{Status: http.StatusTooManyRequests, ErrType: "rate_limit_error", Message: problem.Message, RetryAfter: problem.RetryAfter}
	default:
		return SelectionErrorResponse{Status: http.StatusServiceUnavailable, ErrType: "api_error", Message: problem.Message, RetryAfter: problem.RetryAfter}
	}
}

// ClassifySelectionError diagnoses provider availability for the requested
// group, route and display model. It maps the admission result to an HTTP
// response, leaving availability fallback and safe client-message selection
// with the admission implementation.
func ClassifySelectionError(ctx context.Context, diag routing.ModelAvailabilityDiagnoser, groupID *int64, routingModel, displayModel, platform string) SelectionErrorResponse {
	return selectionErrorResponse(admission.DiagnoseSelection(ctx, diag, groupID, routingModel, displayModel, platform))
}

// RefineSelectionError refines the diagnosed fallback using concrete selection
// failure evidence. If its problem kind stays unchanged, the complete supplied
// response wins, including its custom status and type; a changed kind receives
// the standard mapped response.
func RefineSelectionError(err error, fallback SelectionErrorResponse) SelectionErrorResponse {
	kind := admission.SelectionUnavailable
	if fallback.ModelNotFound {
		kind = admission.SelectionModelNotFound
	}
	problem := admission.RefineSelectionFailure(err, admission.SelectionProblem{Kind: kind, Message: fallback.Message, RetryAfter: fallback.RetryAfter})
	if problem.Kind == kind {
		return fallback
	}
	return selectionErrorResponse(problem)
}

// OpenAICompatibleSelectionErrorForLog rewrites provider labels for Grok
// diagnostic messages. Nil errors and other platforms pass through. A rewritten
// message becomes a new plain error, so callers use the result for logging
// rather than error-chain inspection.
func OpenAICompatibleSelectionErrorForLog(err error, platform string) error {
	if err == nil || platform != "grok" {
		return err
	}
	message := strings.ReplaceAll(err.Error(), "OpenAI providers", "Grok providers")
	if message == err.Error() {
		return err
	}
	// This replacement is diagnostic text for Grok callers. A fresh error
	// intentionally carries that message alone, so upstream chain
	// classification uses err instead.
	return fmt.Errorf("%s", message)
}
