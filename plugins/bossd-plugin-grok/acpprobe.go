package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

// Grok answers questions about the account and its models over the Agent Client
// Protocol: newline-delimited JSON-RPC on `grok agent stdio`. The probes here
// start no session and spend no tokens.

type acpMessage struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	} `json:"error"`
}

const (
	acpInitializeID = 1
	acpExtensionID  = 2
	acpMaxLineBytes = 8 << 20
)

// probeACP initializes grok's ACP server and returns that response's result.
// With a method, it then calls that method and returns its result instead.
func (r *Runner) probeACP(ctx context.Context, extraEnv map[string]string, method string) (json.RawMessage, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := r.grokCommand(ctx, os.TempDir(), []string{"agent", "stdio"}, extraEnv)
	cmd.WaitDelay = oneShotWaitDelay
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("open grok agent stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("open grok agent stdout: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start grok agent: %w", err)
	}
	result, err := exchangeACP(stdin, stdout, method)
	cancel()
	_ = cmd.Wait()
	if err != nil {
		return nil, fmt.Errorf("probe grok agent: %w", err)
	}
	return result, nil
}

func exchangeACP(in io.Writer, out io.Reader, method string) (json.RawMessage, error) {
	const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{},"terminal":false}}}`
	if _, err := io.WriteString(in, initialize+"\n"); err != nil {
		return nil, err
	}
	scanner := bufio.NewScanner(out)
	scanner.Buffer(make([]byte, 0, 64<<10), acpMaxLineBytes)
	for scanner.Scan() {
		var msg acpMessage
		if json.Unmarshal(scanner.Bytes(), &msg) != nil || msg.Method != "" {
			continue
		}
		if msg.Error != nil {
			return nil, fmt.Errorf("%s %s", msg.Error.Message, msg.Error.Data)
		}
		if msg.ID == acpExtensionID || (msg.ID == acpInitializeID && method == "") {
			return msg.Result, nil
		}
		if msg.ID == acpInitializeID {
			if _, err := fmt.Fprintf(in, `{"jsonrpc":"2.0","id":%d,"method":%q,"params":{}}`+"\n", acpExtensionID, method); err != nil {
				return nil, err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return nil, errors.New("grok agent closed before answering")
}
