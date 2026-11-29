package tools

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nlink-jp/mcp/client"
	"github.com/nlink-jp/mcptool"
	"github.com/nlink-jp/mcptool/tooltest"
)

// openServer serves the server build returns over a pipe and opens it with
// nlink-jp/mcp's client, the way a dual-era MCP client does (mcptool's
// tooltest): nothing here writes the handshake by hand.
func openServer(t *testing.T, build func(testing.TB) *mcptool.Server) *client.Client {
	t.Helper()
	return tooltest.Open(t, build)
}

// listTools returns the tools/list entries as the server sent them.
func listTools(t *testing.T, cl *client.Client) []json.RawMessage {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := cl.ListTools(ctx)
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	out := make([]json.RawMessage, 0, len(list.Tools))
	for _, tool := range list.Tools {
		out = append(out, tool.Raw)
	}
	return out
}

// callText calls one tool with arguments given as JSON text and returns the
// text of its first content block and isError. A protocol error fails the
// test.
func callText(t *testing.T, cl *client.Client, tool, args string) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := cl.CallTool(ctx, tool, json.RawMessage(args), nil)
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	var block struct {
		Text string `json:"text"`
	}
	if len(res.Content) == 0 || json.Unmarshal(res.Content[0], &block) != nil {
		t.Fatalf("%s: content = %s", tool, res.Content)
	}
	return block.Text, res.IsError
}
