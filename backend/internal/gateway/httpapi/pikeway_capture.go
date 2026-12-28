package httpapi

import (
	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/moderation"
)

// pikeway_capture.go is a Pikeway addition: content moderation is the one place
// every gateway handler passes with the decoded body, so the conversation log
// reads the request there.

const pikewayCaptureKey = "pikeway.capture"

// SetPikewayCapture registers fn for this request.
func SetPikewayCapture(c *gin.Context, fn func(*gin.Context, moderation.ContentModerationCheckInput)) {
	c.Set(pikewayCaptureKey, fn)
}

func pikewayCapture(c *gin.Context, input moderation.ContentModerationCheckInput) {
	v, _ := c.Get(pikewayCaptureKey)
	if fn, ok := v.(func(*gin.Context, moderation.ContentModerationCheckInput)); ok {
		fn(c, input)
	}
}
