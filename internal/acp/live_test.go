package acp

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// TestLiveOpenCode is opt-in: FORKDESK_LIVE_ACP=1 go test ./internal/acp -run TestLiveOpenCode
func TestLiveOpenCode(t *testing.T) {
	if os.Getenv("FORKDESK_LIVE_ACP") != "1" {
		t.Skip("set FORKDESK_LIVE_ACP=1 to run against real opencode")
	}
	chunks := make(chan string, 128)
	h := Handlers{OnUpdate: func(_ string, raw json.RawMessage) {
		var p struct {
			Update  string `json:"sessionUpdate"`
			Content struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(raw, &p) == nil && p.Content.Text != "" {
			chunks <- p.Content.Text
		}
	}}
	c := New("opencode acp", ".", nil, h)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	defer c.Close()
	init, err := c.Start(ctx, "forkdesk-live", "v0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("agent: %s %s, loadSession=%v", init.AgentInfo.Name, init.AgentInfo.Version, init.Capabilities.LoadSession)
	sess, err := c.NewSession(ctx, ".")
	if err != nil {
		t.Fatal(err)
	}
	reason, err := c.Prompt(ctx, sess.SessionID, "只回复 OK 两个字母，不要其它内容。")
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for {
		select {
		case s := <-chunks:
			out.WriteString(s)
		default:
			t.Logf("reply: %q stop=%s", out.String(), reason)
			if out.Len() == 0 {
				t.Fatal("no reply from agent")
			}
			return
		}
	}
}
