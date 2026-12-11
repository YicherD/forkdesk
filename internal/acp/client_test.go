package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"forkdesk/internal/cmdline"
)

func writeLine(t *testing.T, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	fmt.Fprintln(os.Stdout, string(data))
}

func TestStderrBufferIsBounded(t *testing.T) {
	var b stderrBuffer
	chunk := []byte("0123456789")
	for i := 0; i < stderrLimit/len(chunk)+2; i++ {
		if _, err := b.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(b.String()); got != stderrLimit {
		t.Fatalf("stderr length = %d, want %d", got, stderrLimit)
	}
}

// TestACPHelper is launched as a fake agent server by TestClientPrompt.
func TestACPHelper(t *testing.T) {
	if os.Getenv("FORKDESK_ACP_HELPER") != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var m Message
		if json.Unmarshal(scanner.Bytes(), &m) != nil {
			continue
		}
		switch m.Method {
		case "initialize":
			writeLine(t, Message{JSONRPC: "2.0", ID: m.ID, Result: json.RawMessage(`{"protocolVersion":1,"agentInfo":{"name":"Fake","version":"1"},"agentCapabilities":{"loadSession":true}}`)})
		case "session/new":
			writeLine(t, Message{JSONRPC: "2.0", ID: m.ID, Result: json.RawMessage(`{"sessionId":"test-session"}`)})
		case "session/set_config_option":
			var p struct {
				ConfigID string `json:"configId"`
				Value    string `json:"value"`
			}
			_ = json.Unmarshal(m.Params, &p)
			result := fmt.Sprintf(`{"configOptions":[{"id":%q,"category":"model","type":"select","currentValue":%q,"options":[{"value":%q,"name":"Hy4"}]}]}`, p.ConfigID, p.Value, p.Value)
			writeLine(t, Message{JSONRPC: "2.0", ID: m.ID, Result: json.RawMessage(result)})
		case "session/prompt":
			writeLine(t, Message{JSONRPC: "2.0", Method: "session/update", Params: json.RawMessage(`{"sessionId":"test-session","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello from agent"}}}`)})
			writeLine(t, Message{JSONRPC: "2.0", ID: json.RawMessage("99"), Method: "session/request_permission", Params: json.RawMessage(`{"sessionId":"test-session","toolCall":{"toolCallId":"t1","title":"读取文件","kind":"read"},"options":[{"optionId":"allow","name":"允许","kind":"allow_once"}]}`)})
			writeLine(t, Message{JSONRPC: "2.0", ID: json.RawMessage("100"), Method: "elicitation/create", Params: json.RawMessage(`{"mode":"form","sessionId":"test-session","toolCallId":"q1","message":"选择方案","requestedSchema":{"type":"object","properties":{"plan":{"type":"string","oneOf":[{"const":"a","title":"方案 A"},{"const":"b","title":"方案 B"}]}},"required":["plan"]}}`)})
			writeLine(t, Message{JSONRPC: "2.0", ID: m.ID, Result: json.RawMessage(`{"stopReason":"end_turn"}`)})
		}
	}
}

func TestClientPrompt(t *testing.T) {
	command := cmdline.Quote(os.Args[0]) + " -test.run=TestACPHelper"
	updates := make(chan string, 4)
	perms := make(chan PermissionRequest, 1)
	elicits := make(chan ElicitationRequest, 1)
	h := Handlers{
		OnUpdate: func(_ string, raw json.RawMessage) {
			var p struct {
				Update  string `json:"sessionUpdate"`
				Content struct {
					Text string `json:"text"`
				} `json:"content"`
			}
			if json.Unmarshal(raw, &p) == nil && p.Content.Text != "" {
				updates <- p.Content.Text
			}
		},
		OnPermission: func(req PermissionRequest) (string, error) {
			perms <- req
			if len(req.Options) > 0 {
				return req.Options[0].OptionID, nil
			}
			return "", nil
		},
		OnElicitation: func(req ElicitationRequest) (ElicitationResult, error) {
			elicits <- req
			return ElicitationResult{Action: "accept", Content: map[string]any{"plan": "a"}}, nil
		},
	}
	c := New(command, t.TempDir(), nil, h).SetEnv([]string{"FORKDESK_ACP_HELPER=1"})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	defer c.Close()

	init, err := c.Start(ctx, "forkdesk", "v0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if init.ProtocolVersion != 1 || !init.Capabilities.LoadSession {
		t.Fatalf("initialize: %+v", init)
	}
	sess, err := c.NewSession(ctx, t.TempDir())
	if err != nil || sess.SessionID != "test-session" {
		t.Fatalf("session/new: %+v, %v", sess, err)
	}
	reason, err := c.Prompt(ctx, sess.SessionID, "你好")
	if err != nil || reason != "end_turn" {
		t.Fatalf("prompt: %q, %v", reason, err)
	}
	select {
	case got := <-updates:
		if got != "hello from agent" {
			t.Fatalf("update: %q", got)
		}
	case <-ctx.Done():
		t.Fatal("no update received")
	}
	select {
	case req := <-perms:
		if req.ToolCall.Title != "读取文件" || len(req.Options) != 1 {
			t.Fatalf("permission: %+v", req)
		}
	case <-ctx.Done():
		t.Fatal("no permission request received")
	}
	select {
	case req := <-elicits:
		if req.Mode != "form" || req.Message != "选择方案" || req.ToolCallID != "q1" {
			t.Fatalf("elicitation: %+v", req)
		}
	case <-ctx.Done():
		t.Fatal("no elicitation request received")
	}
	res, err := c.SetConfigOption(ctx, sess.SessionID, "model", "opencode/hy4-flash-free")
	if err != nil || len(res.ConfigOptions) != 1 || res.ConfigOptions[0].CurrentValue != "opencode/hy4-flash-free" {
		t.Fatalf("set config: %+v, %v", res, err)
	}
}
