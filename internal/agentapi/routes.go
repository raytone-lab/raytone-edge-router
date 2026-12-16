package agentapi

import "strings"

// PublicID removes only the routing component. A model can itself be namespaced.
func PublicID(route string) string {
	if _, id, ok := strings.Cut(route, "/"); ok {
		return id
	}
	return route
}

// Routes never accepts a group name from the client. A collision requires
// the automatic group visible to this key, never an arbitrary first match.
func Routes(allow map[string]bool) map[string]string {
	routes := make(map[string]string, len(allow))
	for route, ok := range allow {
		if !ok {
			continue
		}
		id := PublicID(route)
		if _, seen := routes[id]; seen {
			routes[id] = "auto/" + id
		} else {
			routes[id] = route
		}
	}
	return routes
}
