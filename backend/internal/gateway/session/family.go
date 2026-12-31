package session

import "slices"

// family.go names the hints that link a session to its parent. A session leaves
// its provider under its own names, and a child it spawns looks for them under
// the parent and root it declares.

// Family returns affinity hints for the names of this session and for its
// ancestors, nearest first. They need a tenant, and the own names must be
// declared: nobody can refer to an identifier the gateway inferred.
func (s SessionInfo) Family() (own, ancestors []string) {
	hint := func(id string) (string, bool) {
		return SessionInfo{ClientSessionID: id, CallerScope: s.CallerScope}.ForPurpose(AffinityHint)
	}
	if s.IsExplicit {
		for _, id := range []string{s.ClientSessionID, s.Metadata[MetadataThreadID], s.Metadata[MetadataTaskID]} {
			if key, ok := hint(id); ok && !slices.Contains(own, key) {
				own = append(own, key)
			}
		}
	}
	for _, id := range []string{s.ParentSessionID, s.RootSessionID} {
		if key, ok := hint(id); ok && !slices.Contains(own, key) && !slices.Contains(ancestors, key) {
			ancestors = append(ancestors, key)
		}
	}
	return own, ancestors
}
