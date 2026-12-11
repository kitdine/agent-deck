package session

import (
	"bytes"
	"encoding/json"
	"strings"
)

// repairProjection retains only the fields used to repair metadata. Its
// tokenizer can resume within a JSON string without retaining the string.
type repairProjection struct {
	Frames           []projectionFrame          `json:"frames,omitempty"`
	Values           map[string]json.RawMessage `json:"values,omitempty"`
	Token            []byte                     `json:"token,omitempty"`
	String, Escape   bool
	Overflow, Scalar bool
	Started, Invalid bool
}

type projectionFrame struct {
	Open  byte
	State uint8
	Path  string
	Key   string
}

const (
	projectionStart uint8 = iota
	projectionKey
	projectionColon
	projectionValue
	projectionNext
)

var projectionObjects = map[string]bool{
	"message": true, "payload": true, "payload.source": true,
	"payload.source.subagent": true, "payload.source.subagent.thread_spawn": true,
}

const (
	projectionValueLimit = 4 << 10
	projectionDepthLimit = 10000 // encoding/json's nesting limit
)

var projectionFields = map[string]bool{
	"timestamp": true, "type": true, "cwd": true, "project": true, "model": true,
	"sessionId": true, "session_id": true, "entrypoint": true, "subtype": true,
	"isMeta": true, "customTitle": true, "aiTitle": true,
	"message.model": true, "message.content": true,
	"payload.id": true, "payload.session_id": true, "payload.timestamp": true,
	"payload.cwd": true, "payload.project": true, "payload.model": true,
	"payload.thread_source": true, "payload.parent_thread_id": true, "payload.forked_from_id": true,
	"payload.source.subagent": true, "payload.source.subagent.other": true, "payload.source.subagent.thread_spawn.parent_thread_id": true,
}

func (p *repairProjection) feed(chunk []byte) {
	for len(chunk) != 0 && !p.Invalid {
		if p.String && p.Overflow && !p.Escape {
			at := bytes.IndexAny(chunk, "\"\\")
			if at < 0 {
				return
			}
			chunk = chunk[at:]
		}
		c := chunk[0]
		chunk = chunk[1:]
		if p.String {
			p.append(c)
			switch {
			case p.Escape:
				p.Escape = false
			case c == '\\':
				p.Escape = true
			case c == '"':
				p.String = false
				p.finishToken()
			}
			continue
		}
		if p.Scalar {
			if strings.IndexByte(" \t\r\n,]}", c) < 0 {
				p.append(c)
				continue
			}
			p.Scalar = false
			p.finishToken()
		}
		p.structural(c)
	}
}

func (p *repairProjection) structural(c byte) {
	if strings.IndexByte(" \t\r\n", c) >= 0 {
		return
	}
	if !p.Started {
		p.Started = true
		p.Invalid = c != '{'
		if !p.Invalid {
			p.Frames = append(p.Frames, projectionFrame{Open: '{'})
		}
		return
	}
	if len(p.Frames) == 0 {
		p.Invalid = true
		return
	}
	frame := &p.Frames[len(p.Frames)-1]
	switch c {
	case '}', ']':
		p.Invalid = (c == '}') != (frame.Open == '{') || (frame.State != projectionStart && frame.State != projectionNext)
		p.Frames = p.Frames[:len(p.Frames)-1]
	case ',':
		p.Invalid = frame.State != projectionNext
		frame.State = projectionValue
		if frame.Open == '{' {
			frame.State = projectionKey
		}
	case ':':
		p.Invalid = frame.State != projectionColon
		frame.State = projectionValue
	case '"':
		p.Invalid = !frame.acceptsValue() && !(frame.Open == '{' && (frame.State == projectionStart || frame.State == projectionKey))
		p.String = true
		p.Overflow = frame.Path == "-" || frame.acceptsValue() && !projectionFields[fieldPath(*frame)]
		p.append(c)
	case '{', '[':
		// An array never sets a key, so its children have no named path.
		path := fieldPath(*frame)
		p.Invalid = !frame.acceptsValue() || len(p.Frames) >= projectionDepthLimit
		frame.State = projectionNext
		if !p.Invalid {
			p.Frames = append(p.Frames, projectionFrame{Open: c, Path: path})
		}
	default:
		p.Invalid = !frame.acceptsValue()
		p.Scalar = true
		p.Overflow = !projectionFields[fieldPath(*frame)]
		p.append(c)
	}
}

func (f projectionFrame) acceptsValue() bool {
	return f.State == projectionValue || (f.Open == '[' && f.State == projectionStart)
}

func fieldPath(frame projectionFrame) string {
	if frame.Key == "" || frame.Key == "-" || frame.Path == "-" {
		return "-"
	}
	if frame.Path == "" {
		return frame.Key
	}
	return frame.Path + "." + frame.Key
}

func (p *repairProjection) append(c byte) {
	if p.Overflow {
		return
	}
	// The quotes are kept for JSON decoding and are outside the value limit.
	if len(p.Token) < projectionValueLimit+2 {
		p.Token = append(p.Token, c)
	} else {
		p.Overflow, p.Token = true, p.Token[:0]
	}
}

func (p *repairProjection) finishToken() {
	frame := &p.Frames[len(p.Frames)-1]
	if frame.Open == '{' && (frame.State == projectionStart || frame.State == projectionKey) {
		frame.State = projectionColon
		// Only these static keys can contribute values or relevant objects.
		var key string
		frame.Key = "-"
		if !p.Overflow && json.Unmarshal(p.Token, &key) == nil && !strings.Contains(key, ".") {
			frame.Key = key
			path := fieldPath(*frame)
			if !projectionFields[path] && !projectionObjects[path] {
				frame.Key = "-"
			} else {
				// A duplicate key replaces the entire previous value.
				delete(p.Values, path)
				if projectionObjects[path] {
					for field := range p.Values {
						if strings.HasPrefix(field, path+".") {
							delete(p.Values, field)
						}
					}
				}
			}
		}
	} else {
		frame.State = projectionNext
		if !p.Overflow && !json.Valid(p.Token) {
			p.Invalid = true
		}
		path := fieldPath(*frame)
		if projectionFields[path] {
			if p.Values == nil {
				p.Values = make(map[string]json.RawMessage)
			}
			if !p.Overflow && !p.Invalid {
				if path == "message.content" {
					p.Values[path] = commandMarker(p.Token)
				} else {
					p.Values[path] = bytes.Clone(p.Token)
				}
			} else {
				delete(p.Values, path)
			}
		}
		frame.Key = ""
	}
	p.Token, p.Overflow = p.Token[:0], false
}

var commandMarkers = []string{
	"<local-command-stdout>", "<local-command-stderr>", "<local-command-caveat>",
	"<command-name>", "<command-message>",
}

// Repair only needs to distinguish a local command from a user prompt.
func commandMarker(raw []byte) json.RawMessage {
	var content string
	if json.Unmarshal(raw, &content) == nil {
		content = strings.TrimSpace(content)
		for _, marker := range commandMarkers {
			if strings.HasPrefix(content, marker) {
				encoded, _ := json.Marshal(marker)
				return encoded
			}
		}
	}
	return json.RawMessage(`"prompt"`)
}

// Keep a key in memory until it closes or exceeds the token limit. A
// checkpoint never needs to serialize an arbitrary key or decode half an escape.
func (p *repairProjection) pendingKey() bool {
	if !p.String || p.Overflow || len(p.Frames) == 0 {
		return false
	}
	frame := p.Frames[len(p.Frames)-1]
	return frame.Open == '{' && !frame.acceptsValue()
}

func (p *repairProjection) prepareCheckpoint() {
	if !p.String || p.Overflow || len(p.Frames) == 0 {
		return
	}
	frame := p.Frames[len(p.Frames)-1]
	if !frame.acceptsValue() || fieldPath(frame) == "message.content" {
		p.Overflow, p.Token = true, nil
	}
}

func (p *repairProjection) record() map[string]any {
	if !p.Started || p.Invalid || len(p.Frames) != 0 || p.String || p.Scalar {
		return nil
	}
	record := make(map[string]any)
	for path, raw := range p.Values {
		var value any
		if json.Unmarshal(raw, &value) != nil {
			continue
		}
		if text, ok := value.(string); ok && len(text) > projectionValueLimit {
			continue
		}
		item := record
		parts := strings.Split(path, ".")
		for _, key := range parts[:len(parts)-1] {
			nested, ok := item[key].(map[string]any)
			if !ok {
				nested = make(map[string]any)
				item[key] = nested
			}
			item = nested
		}
		item[parts[len(parts)-1]] = value
	}
	return record
}
