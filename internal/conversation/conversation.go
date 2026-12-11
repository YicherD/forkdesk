// Package conversation is the client-side transcript, independent of any ACP
// server so a session can be resumed or moved to another agent.
package conversation

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type Role string

const (
	User   Role = "user"
	Agent  Role = "agent"
	Tool   Role = "tool"
	System Role = "system"
)

type Message struct {
	ID         string    `json:"id"`
	Role       Role      `json:"role"`
	Text       string    `json:"text"`
	ToolCallID string    `json:"tool_call_id,omitempty"`
	Tool       string    `json:"tool,omitempty"`
	Status     string    `json:"status,omitempty"`
	At         time.Time `json:"at"`
}

type Conversation struct {
	Messages []Message `json:"messages"`
	seq      int
}

func (c *Conversation) nextID() string {
	c.seq++
	return fmt.Sprintf("%d-%d", time.Now().UnixNano(), c.seq)
}

// Add appends a complete message.
func (c *Conversation) Add(role Role, text string) *Message {
	m := Message{ID: c.nextID(), Role: role, Text: text, At: time.Now()}
	c.Messages = append(c.Messages, m)
	return &c.Messages[len(c.Messages)-1]
}

// AddTool appends a tool-call card. id is the protocol toolCallId, used by
// UpdateTool to refresh the same card as the call progresses.
func (c *Conversation) AddTool(id, title, status string) *Message {
	m := Message{ID: c.nextID(), Role: Tool, ToolCallID: id, Tool: title, Status: status, At: time.Now()}
	c.Messages = append(c.Messages, m)
	return &c.Messages[len(c.Messages)-1]
}

// UpdateTool refreshes an existing tool card by protocol call ID. ACP sends
// one tool_call followed by many tool_call_update notifications; keeping a
// single message per call prevents long sessions from growing without bound.
func (c *Conversation) UpdateTool(id, title, status string) *Message {
	if id == "" {
		return nil
	}
	for i := range c.Messages {
		m := &c.Messages[i]
		if m.Role == Tool && m.ToolCallID == id {
			if title != "" {
				m.Tool = title
			}
			m.Status = status
			return m
		}
	}
	return nil
}

// AppendAgentChunk streams text into the last agent message, creating one if
// the agent has not started speaking yet.
func (c *Conversation) AppendAgentChunk(chunk string) *Message {
	if len(c.Messages) == 0 || c.Messages[len(c.Messages)-1].Role != Agent {
		c.Add(Agent, "")
	}
	m := &c.Messages[len(c.Messages)-1]
	m.Text += chunk
	return m
}

// UserPrompts returns prior user messages for rebuilding context on a new
// agent server that cannot resume a session.
func (c *Conversation) UserPrompts() []string {
	var out []string
	for _, m := range c.Messages {
		if m.Role == User && strings.TrimSpace(m.Text) != "" {
			out = append(out, m.Text)
		}
	}
	return out
}

func (c *Conversation) Marshal() (json.RawMessage, error) {
	if c == nil {
		return nil, nil
	}
	return json.Marshal(c)
}

// Parse reads a saved transcript, returning an empty one on bad data.
func Parse(raw json.RawMessage) *Conversation {
	c := &Conversation{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, c)
	}
	if c.Messages == nil {
		c.Messages = []Message{}
	}
	return c
}
