// Package acp implements the Agent Client Protocol over stdio JSON-RPC.
package acp

import (
	"bytes"
	"encoding/json"
	"strconv"
)

// Message is one JSON-RPC 2.0 envelope. ACP uses newline-delimited JSON.
type Message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// RPCError is a JSON-RPC error object.
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string { return e.Message }

// PermissionOption is one choice offered by the agent for an approval.
type PermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

// PermissionRequest is session/request_permission from the agent.
type PermissionRequest struct {
	SessionID string `json:"sessionId"`
	ToolCall  struct {
		ToolCallID string          `json:"toolCallId"`
		Title      string          `json:"title"`
		Kind       string          `json:"kind"`
		Status     string          `json:"status"`
		RawInput   json.RawMessage `json:"rawInput"`
	} `json:"toolCall"`
	Options []PermissionOption `json:"options"`
}

// AgentInfo is the identity reported by initialize.
type AgentInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// AgentCapabilities is the subset of capabilities Forkdesk uses.
type AgentCapabilities struct {
	LoadSession        bool `json:"loadSession"`
	PromptCapabilities struct {
		Image           bool `json:"image"`
		EmbeddedContext bool `json:"embeddedContext"`
	} `json:"promptCapabilities"`
}

// InitializeResult is the initialize response.
type InitializeResult struct {
	ProtocolVersion int               `json:"protocolVersion"`
	AgentInfo       AgentInfo         `json:"agentInfo"`
	Capabilities    AgentCapabilities `json:"agentCapabilities"`
}

// ConfigOptionValue is one selectable value of a session config option.
type ConfigOptionValue struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// ConfigOption is a session setting offered by the agent, e.g. model, mode or
// thought level.
type ConfigOption struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Category     string              `json:"category"`
	Type         string              `json:"type"`
	CurrentValue string              `json:"currentValue"`
	Options      []ConfigOptionValue `json:"options,omitempty"`
}

// UnmarshalJSON accepts both ACP config option shapes:
//   - select:   currentValue is a string, options is present
//   - boolean:  currentValue is a bool, options is absent
//
// Some agents include boolean toggles alongside select menus; a plain string
// field would reject the whole session/new response.
func (o *ConfigOption) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID           string              `json:"id"`
		Name         string              `json:"name"`
		Category     string              `json:"category"`
		Type         string              `json:"type"`
		CurrentValue json.RawMessage     `json:"currentValue"`
		Options      []ConfigOptionValue `json:"options,omitempty"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	o.ID, o.Name, o.Category, o.Type = raw.ID, raw.Name, raw.Category, raw.Type
	o.Options = raw.Options
	o.CurrentValue = ""
	if len(raw.CurrentValue) == 0 || string(raw.CurrentValue) == "null" {
		return nil
	}
	var s string
	if json.Unmarshal(raw.CurrentValue, &s) == nil {
		o.CurrentValue = s
		return nil
	}
	var b bool
	if json.Unmarshal(raw.CurrentValue, &b) == nil {
		o.CurrentValue = strconv.FormatBool(b)
		return nil
	}
	var n json.Number
	if json.Unmarshal(raw.CurrentValue, &n) == nil {
		o.CurrentValue = n.String()
	}
	return nil
}

// ParseConfigOptions decodes a configOptions array from an ACP response.
func ParseConfigOptions(raw json.RawMessage) []ConfigOption {
	var out []ConfigOption
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

// NewSessionResult is the session/new response.
type NewSessionResult struct {
	SessionID     string         `json:"sessionId"`
	ConfigOptions []ConfigOption `json:"configOptions,omitempty"`
}

// LoadSessionResult is the session/load response.
type LoadSessionResult struct {
	ConfigOptions []ConfigOption `json:"configOptions,omitempty"`
}

// SetConfigOptionResult is the session/set_config_option response.
type SetConfigOptionResult struct {
	ConfigOptions []ConfigOption `json:"configOptions,omitempty"`
}

// PromptResult is the session/prompt response.
type PromptResult struct {
	StopReason string `json:"stopReason"`
}

// ElicitationRequest is an elicitation/create request from the agent. OpenCode
// uses form-mode elicitation for its question tool.
type ElicitationRequest struct {
	Mode            string          `json:"mode"`
	SessionID       string          `json:"sessionId"`
	ToolCallID      string          `json:"toolCallId"`
	Message         string          `json:"message"`
	RequestedSchema json.RawMessage `json:"requestedSchema"`
}

// ElicitationProperty is one field of a flat form schema. Agents use either
// "enum" or a JSON-Schema "oneOf" of {const,title} entries for choices.
type ElicitationProperty struct {
	Name        string              `json:"-"`
	Type        string              `json:"type"`
	Title       string              `json:"title"`
	Description string              `json:"description"`
	Enum        []string            `json:"enum"`
	EnumNames   []string            `json:"enumNames"`
	OneOf       []ElicitationChoice `json:"oneOf"`
	Default     json.RawMessage     `json:"default"`
}

type ElicitationChoice struct {
	Const string `json:"const"`
	Title string `json:"title"`
}

// Options returns the selectable values in declaration order.
func (p ElicitationProperty) Options() []ElicitationChoice {
	if len(p.OneOf) > 0 {
		return p.OneOf
	}
	out := make([]ElicitationChoice, 0, len(p.Enum))
	for i, v := range p.Enum {
		title := v
		if i < len(p.EnumNames) && p.EnumNames[i] != "" {
			title = p.EnumNames[i]
		}
		out = append(out, ElicitationChoice{Const: v, Title: title})
	}
	return out
}

// ElicitationSchema is a flat object schema. Properties keep declaration order
// so the form can be rendered in the order the agent asked for.
type ElicitationSchema struct {
	Type       string                `json:"type"`
	Properties []ElicitationProperty `json:"-"`
	Required   []string              `json:"required"`
}

func (s *ElicitationSchema) UnmarshalJSON(data []byte) error {
	var raw struct {
		Type       string          `json:"type"`
		Properties json.RawMessage `json:"properties"`
		Required   []string        `json:"required"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.Type, s.Required = raw.Type, raw.Required
	s.Properties = nil
	if len(raw.Properties) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw.Properties))
	open, err := dec.Token()
	if err != nil || open != json.Delim('{') {
		return nil
	}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		name, _ := t.(string)
		var p ElicitationProperty
		if err := dec.Decode(&p); err != nil {
			return err
		}
		p.Name = name
		s.Properties = append(s.Properties, p)
	}
	_, _ = dec.Token()
	return nil
}

// ElicitationResult is the client's answer to an elicitation request.
type ElicitationResult struct {
	Action  string         `json:"action"`
	Content map[string]any `json:"content,omitempty"`
}

// ParseElicitationSchema decodes requestedSchema from an elicitation request.
func ParseElicitationSchema(raw json.RawMessage) ElicitationSchema {
	var s ElicitationSchema
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}
