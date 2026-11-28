package tools

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/nlink-jp/mcp"
	"github.com/nlink-jp/mcp/client"

	"github.com/nlink-jp/bigquery-mcp/internal/mcpserver"
	"github.com/nlink-jp/bigquery-mcp/internal/transport"
)

// openServer serves the server build returns over pipes and opens it with
// nlink-jp/mcp's client, the way a dual-era MCP client does
// (server-migration §6): nothing here writes the handshake by hand. The
// server must return from Serve once the client closes.
func openServer(t *testing.T, build func(*transport.StdioTransport) *mcpserver.Server) *client.Client {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	srv := build(transport.NewStdioTransport(inR, outW))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- srv.Serve(ctx)
		_ = outW.Close()
	}()
	kill := func() { _ = inW.Close(); _ = outR.Close() }
	conn, err := client.NewLineConn(outR, inW, kill, client.LineOptions{})
	if err != nil {
		t.Fatal(err)
	}
	octx, ocancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer ocancel()
	cl, err := client.Open(octx, conn, client.Options{Client: mcp.Implementation{Name: "test", Version: "0"}})
	if err != nil {
		kill()
		cancel()
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		_ = cl.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Serve: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("Serve did not return after the client closed")
		}
		cancel()
		kill()
	})
	return cl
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
