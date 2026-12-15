package agentapi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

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

// Leave message content, tool arguments and usage untouched.
func publicReply(data []byte, model string) []byte {
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || fields == nil {
		return nil
	}
	if _, ok := fields["model"]; !ok {
		return data
	}
	fields["model"], _ = json.Marshal(model)
	out, _ := json.Marshal(fields)
	return out
}

// Chat Completions sends one JSON value per data line. Bound each frame,
// forward keepalives and flush completed events before the next read.
func streamReply(w http.ResponseWriter, body io.Reader, model string, alive func()) {
	scan := bufio.NewScanner(body)
	scan.Buffer(make([]byte, 8192), 1<<20)
	ctrl := http.NewResponseController(w)
	for scan.Scan() {
		alive()
		line := scan.Bytes()
		if raw, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			raw = bytes.TrimSpace(raw)
			if len(raw) > 0 && !bytes.Equal(raw, []byte("[DONE]")) {
				out := publicReply(raw, model)
				if out == nil {
					panic(http.ErrAbortHandler)
				}
				line = append([]byte("data: "), out...)
			}
		}
		if _, e := w.Write(append(line, '\n')); e != nil {
			return
		}
		if len(line) == 0 && ctrl.Flush() != nil {
			return
		}
	}
	if scan.Err() != nil {
		panic(http.ErrAbortHandler)
	}
}
