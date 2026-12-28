package ws

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// message_limit.go remembers the largest WebSocket message each provider
// accepts, as announced in its handshake response.

// MaxMessageBytesHeader is the handshake response header that announces the
// largest accepted message. Codex clients read it to choose the transport.
const MaxMessageBytesHeader = "X-Codex-Websocket-Max-Message-Bytes"

const (
	messageLimitTTL          = 24 * time.Hour // age after which a limit needs a new handshake
	messageLimitMargin       = 1 << 20        // room for fields the gateway adds
	messageLimitMax    int64 = 1 << 30        // larger announcements are not credible
)

// messageLimits holds announced limits by provider ID. The zero value is ready.
type messageLimits struct{ byProvider sync.Map }

type messageLimit struct {
	bytes int64
	seen  time.Time
}

// RecordMessageLimit stores the limit from a successful handshake. A handshake
// without a valid limit removes the stored one.
func (p *WSConnPool) RecordMessageLimit(providerID int64, handshake http.Header) {
	if p == nil {
		return
	}
	value, err := strconv.ParseInt(strings.TrimSpace(handshake.Get(MaxMessageBytesHeader)), 10, 64)
	if err != nil || value <= messageLimitMargin || value > messageLimitMax {
		p.messageLimits.byProvider.Delete(providerID)
		return
	}
	p.messageLimits.byProvider.Store(providerID, messageLimit{bytes: value, seen: time.Now()})
}

// MessageLimit returns the largest client message to forward to this provider,
// or zero while no recent limit is known.
func (p *WSConnPool) MessageLimit(providerID int64) int64 {
	if p == nil {
		return 0
	}
	value, ok := p.messageLimits.byProvider.Load(providerID)
	if !ok {
		return 0
	}
	limit := value.(messageLimit)
	if time.Since(limit.seen) > messageLimitTTL {
		return 0
	}
	return limit.bytes - messageLimitMargin
}
