package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"

	"forkdesk/internal/cmdline"
	"forkdesk/internal/procflags"
)

// Host supplies the agent's file operations, confined to the workspace.
// Line numbers are 1-based, as required by ACP fs/read_text_file.
type Host interface {
	ReadText(path string, line, limit *uint32) (content string, err error)
	WriteText(path, content string) error
}

// Handlers receives asynchronous notifications and requests from the agent.
type Handlers struct {
	OnUpdate      func(sessionID string, update json.RawMessage)
	OnPermission  func(PermissionRequest) (string, error)
	OnElicitation func(ElicitationRequest) (ElicitationResult, error)
	OnDisconnect  func(error)
}

type pendingCall struct {
	ch chan rpcResult
}

// stderrLimit keeps diagnostics from a chatty agent from growing without
// bound over a long-running session. Only the newest output is retained.
const stderrLimit = 64 << 10

type stderrBuffer struct {
	mu   sync.Mutex
	data []byte
}

func (b *stderrBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, p...)
	if len(b.data) > stderrLimit {
		b.data = append(b.data[:0], b.data[len(b.data)-stderrLimit:]...)
	}
	return len(p), nil
}

func (b *stderrBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.data)
}

type rpcResult struct {
	result json.RawMessage
	err    error
}

// Client owns one ACP server process and its JSON-RPC connection.
type Client struct {
	command  string
	cwd      string
	host     Host
	handlers Handlers
	env      []string

	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	stderr *stderrBuffer

	mu      sync.Mutex
	nextID  int64
	pending map[int64]*pendingCall
	closed  bool
	init    InitializeResult
}

// New creates a client; call Start to launch the server.
func New(command, cwd string, host Host, handlers Handlers) *Client {
	return &Client{
		command: command, cwd: cwd, host: host, handlers: handlers,
		pending: map[int64]*pendingCall{}, stderr: &stderrBuffer{},
	}
}

// SetEnv adds environment variables to the server process.
func (c *Client) SetEnv(env []string) *Client { c.env = env; return c }

// Start launches the server and performs the initialize handshake.
func (c *Client) Start(ctx context.Context, name, version string) (*InitializeResult, error) {
	parts := cmdline.Split(c.command)
	if len(parts) == 0 {
		return nil, errors.New("empty ACP agent command")
	}
	c.cmd = exec.Command(parts[0], parts[1:]...)
	c.cmd.Dir = c.cwd
	c.cmd.Stderr = c.stderr
	if len(c.env) > 0 {
		c.cmd.Env = append(os.Environ(), c.env...)
	}
	stdin, err := c.cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := c.cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return nil, err
	}
	c.stdin, c.stdout = stdin, bufio.NewReader(stdout)
	procflags.HideWindow(c.cmd)
	if err := c.cmd.Start(); err != nil {
		return nil, err
	}
	go c.readLoop()

	params := map[string]any{
		"protocolVersion": 1,
		"clientInfo":      map[string]any{"name": name, "version": version},
		"clientCapabilities": map[string]any{
			"fs":          map[string]any{"readTextFile": true, "writeTextFile": true},
			"elicitation": map[string]any{"form": map[string]any{}},
		},
	}
	var init InitializeResult
	if err := c.call(ctx, "initialize", params, &init); err != nil {
		c.Close()
		return nil, err
	}
	c.setInit(init)
	return &init, nil
}

func (c *Client) send(m Message) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.stdin == nil {
		return errors.New("ACP connection is closed")
	}
	_, err = c.stdin.Write(data)
	return err
}

func (c *Client) call(ctx context.Context, method string, params any, out any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errors.New("ACP connection is closed")
	}
	c.nextID++
	id := c.nextID
	ch := make(chan rpcResult, 1)
	c.pending[id] = &pendingCall{ch: ch}
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()

	if err := c.send(Message{
		JSONRPC: "2.0", ID: json.RawMessage(strconv.FormatInt(id, 10)),
		Method: method, Params: raw,
	}); err != nil {
		return err
	}
	select {
	case res := <-ch:
		if res.err != nil {
			return res.err
		}
		if out != nil && len(res.result) > 0 {
			return json.Unmarshal(res.result, out)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) notify(method string, params any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return c.send(Message{JSONRPC: "2.0", Method: method, Params: raw})
}

func (c *Client) respond(id json.RawMessage, result any, err error) {
	m := Message{JSONRPC: "2.0", ID: id}
	if err != nil {
		code := -32000
		m.Error = &RPCError{Code: code, Message: err.Error()}
	} else {
		data, marshalErr := json.Marshal(result)
		if marshalErr != nil {
			m.Error = &RPCError{Code: -32603, Message: marshalErr.Error()}
		} else {
			m.Result = data
		}
	}
	_ = c.send(m)
}

// NewSession opens a session rooted at cwd.
func (c *Client) NewSession(ctx context.Context, cwd string) (NewSessionResult, error) {
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return NewSessionResult{}, err
	}
	var out NewSessionResult
	err = c.call(ctx, "session/new", map[string]any{"cwd": abs, "mcpServers": []any{}}, &out)
	return out, err
}

// LoadSession resumes a session previously created on this server.
func (c *Client) LoadSession(ctx context.Context, sessionID, cwd string) (LoadSessionResult, error) {
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return LoadSessionResult{}, err
	}
	var out LoadSessionResult
	err = c.call(ctx, "session/load", map[string]any{
		"sessionId": sessionID, "cwd": abs, "mcpServers": []any{},
	}, &out)
	return out, err
}

// SetConfigOption changes a session setting and returns the refreshed options.
func (c *Client) SetConfigOption(ctx context.Context, sessionID, configID, value string) (SetConfigOptionResult, error) {
	var out SetConfigOptionResult
	err := c.call(ctx, "session/set_config_option", map[string]any{
		"sessionId": sessionID, "configId": configID, "value": value,
	}, &out)
	return out, err
}

// Prompt sends one user message and waits for the agent's stop reason.
// Updates arrive through Handlers.OnUpdate while it runs.
func (c *Client) Prompt(ctx context.Context, sessionID, text string) (string, error) {
	var out PromptResult
	err := c.call(ctx, "session/prompt", map[string]any{
		"sessionId": sessionID,
		"prompt":    []any{map[string]any{"type": "text", "text": text}},
	}, &out)
	return out.StopReason, err
}

// Cancel asks the agent to stop the current prompt.
func (c *Client) Cancel(sessionID string) error {
	return c.notify("session/cancel", map[string]any{"sessionId": sessionID})
}

// Capabilities returns the negotiated initialize result.
func (c *Client) Capabilities() InitializeResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.init
}

func (c *Client) setInit(init InitializeResult) {
	c.mu.Lock()
	c.init = init
	c.mu.Unlock()
}

func (c *Client) readLoop() {
	for {
		line, err := c.stdout.ReadBytes('\n')
		if len(line) > 0 {
			var m Message
			if json.Unmarshal(line, &m) == nil {
				c.dispatch(m)
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				c.failAll(err)
			}
			return
		}
	}
}

func (c *Client) dispatch(m Message) {
	if len(m.ID) > 0 && m.Method != "" {
		go c.handleRequest(m)
		return
	}
	if len(m.ID) > 0 {
		var id int64
		if json.Unmarshal(m.ID, &id) != nil {
			return
		}
		c.mu.Lock()
		p := c.pending[id]
		c.mu.Unlock()
		if p == nil {
			return
		}
		res := rpcResult{result: m.Result}
		if m.Error != nil {
			res.err = m.Error
		}
		p.ch <- res
		return
	}
	if m.Method == "session/update" {
		var p struct {
			SessionID string          `json:"sessionId"`
			Update    json.RawMessage `json:"update"`
		}
		if json.Unmarshal(m.Params, &p) == nil && c.handlers.OnUpdate != nil {
			c.handlers.OnUpdate(p.SessionID, p.Update)
		}
	}
}

func (c *Client) handleRequest(m Message) {
	switch m.Method {
	case "session/request_permission":
		var req PermissionRequest
		if json.Unmarshal(m.Params, &req) != nil {
			c.respond(m.ID, nil, errors.New("invalid permission request"))
			return
		}
		option := ""
		var err error
		if c.handlers.OnPermission != nil {
			option, err = c.handlers.OnPermission(req)
		}
		if err != nil {
			c.respond(m.ID, nil, err)
			return
		}
		// ACP v1: the response is an outcome object, not a bare optionId.
		if option == "" {
			c.respond(m.ID, map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil)
			return
		}
		c.respond(m.ID, map[string]any{
			"outcome": map[string]any{"outcome": "selected", "optionId": option},
		}, nil)
	case "elicitation/create":
		var req ElicitationRequest
		if json.Unmarshal(m.Params, &req) != nil {
			c.respond(m.ID, nil, errors.New("invalid elicitation request"))
			return
		}
		if req.Mode != "form" {
			// We only advertised form mode; agents must not ask for others.
			c.respond(m.ID, nil, &RPCError{Code: -32602, Message: "unsupported elicitation mode"})
			return
		}
		var result ElicitationResult
		var err error
		if c.handlers.OnElicitation != nil {
			result, err = c.handlers.OnElicitation(req)
		} else {
			result, err = ElicitationResult{Action: "cancel"}, errors.New("elicitation unavailable")
		}
		if err != nil {
			c.respond(m.ID, nil, err)
			return
		}
		if result.Action == "" {
			result.Action = "cancel"
		}
		c.respond(m.ID, result, nil)
	case "fs/read_text_file":
		var p struct {
			Path  string  `json:"path"`
			Line  *uint32 `json:"line"`
			Limit *uint32 `json:"limit"`
		}
		if json.Unmarshal(m.Params, &p) != nil || c.host == nil {
			c.respond(m.ID, nil, errors.New("file read unavailable"))
			return
		}
		content, err := c.host.ReadText(p.Path, p.Line, p.Limit)
		if err != nil {
			c.respond(m.ID, nil, err)
			return
		}
		c.respond(m.ID, map[string]any{"content": content}, nil)
	case "fs/write_text_file":
		var p struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if json.Unmarshal(m.Params, &p) != nil || c.host == nil {
			c.respond(m.ID, nil, errors.New("file write unavailable"))
			return
		}
		c.respond(m.ID, map[string]any{}, c.host.WriteText(p.Path, p.Content))
	default:
		c.respond(m.ID, nil, fmt.Errorf("method %s not supported", m.Method))
	}
}

func (c *Client) failAll(err error) {
	c.mu.Lock()
	pending := make([]*pendingCall, 0, len(c.pending))
	for _, p := range c.pending {
		pending = append(pending, p)
	}
	c.mu.Unlock()
	for _, p := range pending {
		select {
		case p.ch <- rpcResult{err: err}:
		default:
		}
	}
	if c.handlers.OnDisconnect != nil {
		c.handlers.OnDisconnect(err)
	}
}

// Close terminates the server and releases pending calls.
func (c *Client) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	if c.stdin != nil {
		c.stdin.Close()
	}
	c.mu.Unlock()
	c.failAll(errors.New("ACP agent stopped"))
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
		_, _ = c.cmd.Process.Wait()
	}
}

// Stderr returns diagnostic text from the server process.
func (c *Client) Stderr() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stderr == nil {
		return ""
	}
	return c.stderr.String()
}
