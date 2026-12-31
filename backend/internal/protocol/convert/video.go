package convert

import (
	"slices"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// video.go refuses video input that an upstream protocol cannot carry. Dropping it
// would let the model answer without the video and hide the loss from the client.

// carriesVideo reports whether the upstream protocol has a video part. Responses
// has none of its own; vendor extensions pass only between Responses endpoints.
func carriesVideo(route Route) bool {
	switch route.Upstream {
	case protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolGeminiGenerateContent:
		return true
	default:
		return route.Upstream == route.Client
	}
}

// hasVideoInput reports a video in any message or tool result.
func hasVideoInput(req *ir.Request) bool {
	return slices.ContainsFunc(req.Messages, func(message ir.Message) bool {
		return slices.ContainsFunc(message.Parts, isVideoPart)
	})
}

func isVideoPart(part ir.Part) bool {
	if part.Result != nil {
		return slices.ContainsFunc(part.Result.Content, isVideoPart)
	}
	return part.Media != nil && part.Media.Type == ir.MediaVideo
}
