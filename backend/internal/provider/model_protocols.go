package provider

import (
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// model_protocols.go describes platforms whose models do not all accept every
// enabled protocol. A platform either names each model, or groups models into
// families by name prefix.

// ModelProtocolTable holds the declared protocols of a platform's models. A nil
// table means that every model accepts every enabled protocol. Readers must not
// change a table.
type ModelProtocolTable struct {
	exact    map[string]protocol.ProtocolID
	families []modelFamilyProtocols
}

// modelFamilyProtocols binds a lowercase model-name prefix to its protocols.
type modelFamilyProtocols struct {
	prefix    string
	protocols []protocol.ProtocolID
}

// For returns the declared protocols of a final model. It returns nothing for a
// model that the platform does not declare. Family matching ignores case and a
// vendor qualifier such as "anthropic/".
func (t *ModelProtocolTable) For(model string) []protocol.ProtocolID {
	if t == nil {
		return nil
	}
	if target, ok := t.exact[model]; ok {
		return []protocol.ProtocolID{target}
	}
	name := strings.ToLower(strings.TrimSpace(model))
	if name == "" {
		return nil
	}
	name = name[strings.LastIndex(name, "/")+1:]
	for _, family := range t.families {
		if strings.HasPrefix(name, family.prefix) {
			return family.protocols
		}
	}
	return nil
}

// ModelProtocols returns the per-model protocol table of this record, or nil
// when the platform's protocol choice does not depend on the model.
func (r *Record) ModelProtocols() *ModelProtocolTable {
	switch {
	case r.IsOpenCode():
		return &ModelProtocolTable{exact: r.openCodeModelProtocols()}
	case r.IsCommandCode():
		return &ModelProtocolTable{families: commandCodeModelProtocols}
	default:
		return nil
	}
}
