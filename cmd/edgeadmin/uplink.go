package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"syscall"
	"time"
	"unicode/utf8"
)

const relayDir = "/var/run/raytone-uplink/"

type relayChange struct {
	Action     string `json:"action"`
	Revision   string `json:"revision,omitempty"`
	ID         string `json:"id,omitempty"`
	Radio      string `json:"radio,omitempty"`
	SSID       string `json:"ssid,omitempty"`
	Channel    string `json:"channel,omitempty"`
	Encryption string `json:"encryption,omitempty"`
	Password   string `json:"password,omitempty"`
	Position   int    `json:"position,omitempty"`
	Enabled    *bool  `json:"enabled,omitempty"`
	Connect    bool   `json:"connect,omitempty"`
}

type relayItem struct {
	ID         string `json:"id,omitempty"`
	Radio      string `json:"radio,omitempty"`
	SSID       string `json:"ssid"`
	Channel    any    `json:"channel"`
	Encryption string `json:"encryption"`
	Signal     int    `json:"signal,omitempty"`
	Supported  bool   `json:"supported"`
	Active     bool   `json:"active"`
	Connected  bool   `json:"connected"`
}

// No wireless key or network identifiers from scan results other than SSID.
type relayReply struct {
	SSID     string      `json:"ssid,omitempty"`
	Active   bool        `json:"active,omitempty"`
	Error    string      `json:"error,omitempty"`
	Items    []relayItem `json:"items"`
	Networks []relayItem `json:"networks"`
	Revision string      `json:"revision,omitempty"`
	Enabled  bool        `json:"enabled"`
	Conflict bool        `json:"conflict"`
	Running  bool        `json:"running"`
	Reason   string      `json:"reason,omitempty"`
}

func relayOperationalState(reply relayReply, wired bool) (bool, string) {
	if !reply.Enabled {
		return false, "off"
	}
	if reply.Conflict {
		return false, "conflict"
	}
	active := false
	for _, item := range reply.Items {
		if item.Active {
			active = true
			break
		}
	}
	if !active {
		return false, "no-selection"
	}
	if wired {
		return false, "wired"
	}
	return true, ""
}

func (h *consoleHandler) uplinks(w http.ResponseWriter, r *http.Request, raw []byte) {
	var change relayChange
	invalid := func() { respond(w, 400, object{"error": "invalid"}) }
	switch r.Method {
	case "GET":
		change.Action = "list"
	case "POST":
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if len(raw) > 2048 || !utf8.Valid(raw) || d.Decode(&change) != nil || d.Decode(new(any)) != io.EOF {
			invalid()
			return
		}
		switch change.Action {
		case "scan":
			if change.Radio != "radio0" && change.Radio != "radio1" {
				invalid()
				return
			}
		case "save", "move", "auto", "connect", "disconnect", "remove":
			if len(change.Revision) != 64 {
				invalid()
				return
			}
		default:
			invalid()
			return
		}
	default:
		invalid()
		return
	}
	h.sendRelay(w, r, change)
}

func (h *consoleHandler) managementSettings(w http.ResponseWriter, r *http.Request, raw []byte) {
	change := relayChange{Action: "admin-info"}
	switch r.Method {
	case "GET":
	case "POST":
		var v struct {
			Enabled  *bool  `json:"enabled"`
			Revision string `json:"revision"`
		}
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if len(raw) > 128 || d.Decode(&v) != nil || d.Decode(new(any)) != io.EOF || v.Enabled == nil || len(v.Revision) != 64 {
			respond(w, 400, object{"error": "invalid"})
			return
		}
		change = relayChange{Action: "admin-toggle", Enabled: v.Enabled, Revision: v.Revision}
	default:
		respond(w, 405, object{"error": "invalid"})
		return
	}
	h.sendRelay(w, r, change)
}

func (h *consoleHandler) sendRelay(w http.ResponseWriter, r *http.Request, change relayChange) {
	if !h.relayMu.TryLock() {
		respond(w, 409, object{"error": "busy"})
		return
	}
	defer h.relayMu.Unlock()
	result, err := relayCall(r.Context(), relayDir, change)
	if err != nil {
		respond(w, 503, object{"error": "unavailable"})
		return
	}
	if result.Error != "" {
		respond(w, 409, object{"error": result.Error})
		return
	}
	if change.Action == "admin-info" || change.Action == "admin-toggle" {
		respond(w, 200, object{"ssid": result.SSID, "enabled": result.Enabled, "active": result.Active, "revision": result.Revision})
		return
	}
	if change.Action != "scan" {
		wired := wiredDefaultRoute
		if h.relayWired != nil {
			wired = h.relayWired
		}
		result.Running, result.Reason = relayOperationalState(result, wired())
	}
	respond(w, 200, result)
}

// The private FIFO is root-owned and lives in tmpfs. Never forward browser
// JSON directly. One write under PIPE_BUF keeps credentials out of argv.
func relayCall(ctx context.Context, dir string, op relayChange) (relayReply, error) {
	var empty relayReply
	nonce := token(16)
	raw, err := json.Marshal(struct {
		relayChange
		Nonce string `json:"nonce"`
		Until int64  `json:"until"`
	}{op, nonce, time.Now().Unix() + 10})
	if err != nil || len(raw) >= 4096 {
		return empty, errors.New("invalid")
	}
	fd, err := syscall.Open(dir+"request", syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK|syscall.O_WRONLY, 0)
	if err != nil {
		return empty, err
	}
	defer syscall.Close(fd)
	var info syscall.Stat_t
	if syscall.Fstat(fd, &info) != nil || info.Mode&syscall.S_IFMT != syscall.S_IFIFO || info.Uid != 0 {
		return empty, errors.New("unavailable")
	}
	n, err := syscall.Write(fd, append(raw, '\n'))
	if err != nil || n != len(raw)+1 {
		return empty, errors.New("unavailable")
	}
	maxWait := 15 * time.Second
	if op.Action == "scan" || op.Action == "connect" || op.Connect || op.Action == "disconnect" {
		maxWait = 70 * time.Second
	}
	ctx, stop := context.WithTimeout(ctx, maxWait)
	defer stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	var seen os.FileInfo
	for {
		select {
		case <-ctx.Done():
			return empty, ctx.Err()
		case <-ticker.C:
			st, err := os.Lstat(dir + "reply")
			if err != nil || !st.Mode().IsRegular() || st.Size() > 160<<10 || (seen != nil && os.SameFile(st, seen) && st.ModTime() == seen.ModTime()) {
				continue
			}
			seen = st
			reply, err := os.ReadFile(dir + "reply")
			var envelope struct {
				Nonce string
				Data  *relayReply
			}
			if err == nil && json.Unmarshal(reply, &envelope) == nil && envelope.Nonce == nonce && envelope.Data != nil {
				return *envelope.Data, nil
			}
		}
	}
}
