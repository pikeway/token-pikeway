package accessview

// shared_resources.go lists the upstream resources that an administrator lets
// every user of a group name in requests.

// SharedUpstreamResources returns the identifiers of files, containers, vector
// stores, prompts and similar resources that the group's users may use without
// having received them. "*" stands for all of them. Without the setting a user
// can name only what the gateway delivered to that user.
// @project-doc docs/domains/gateway_policy_controls.md#group_shared_upstream_resources
func (f GroupFeaturesConfig) SharedUpstreamResources() []string {
	switch listed := f["shared_upstream_resources"].(type) {
	case []string:
		return listed
	case []any:
		shared := make([]string, 0, len(listed))
		for _, value := range listed {
			if id, ok := value.(string); ok {
				shared = append(shared, id)
			}
		}
		return shared
	}
	return nil
}
