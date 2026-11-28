package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	mcpsrv "github.com/nlink-jp/mcp/server"

	"github.com/nlink-jp/bigquery-mcp/internal/toolerr"
)

// ContentBlock is one block in the tools/call result.content array.
//
// Text content uses Type="text" + Text.
// Image content uses Type="image" + Data (base64) + MimeType.
type ContentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

// RawResult is a sentinel a tool handler can return to bypass the default
// "JSON-marshal into a single text block" path. Use this when a tool needs
// to return its content blocks as they are — get_usage returns the manual as
// plain text this way rather than as a JSON string.
type RawResult struct {
	Content []ContentBlock
	IsError bool
}

type toolsCallResult struct {
	Content []ContentBlock `json:"content"`
	IsError bool           `json:"isError,omitempty"`
}

// call runs one tool handler and turns what it returned into the protocol's
// result: a RawResult's blocks verbatim, any other value JSON-marshalled into
// one text block, and an error into an isError result (toolError). A handler
// never makes this return a Go error unless the result cannot be encoded at
// all; the protocol layer answers that -32603.
func call(ctx context.Context, h ToolHandler, _ string, args json.RawMessage) (*mcpsrv.Result, error) {
	out, err := h(ctx, args)
	if err != nil {
		return result(toolError(err))
	}
	if raw, ok := out.(RawResult); ok {
		return result(toolsCallResult(raw))
	}
	body, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("marshal tool result: %w", err)
	}
	return result(toolsCallResult{Content: []ContentBlock{{Type: "text", Text: string(body)}}})
}

// result copies a tools/call payload into the protocol's shape.
func result(r toolsCallResult) (*mcpsrv.Result, error) {
	out := &mcpsrv.Result{IsError: r.IsError}
	for _, b := range r.Content {
		raw, err := json.Marshal(b)
		if err != nil {
			return nil, err
		}
		out.Content = append(out.Content, raw)
	}
	return out, nil
}

// toolError is a tool error per MCP convention: a result with
// isError=true and a single text content block. If err is (or wraps) a
// *toolerr.Error, the content carries the structured
// {code, message, retryable, details} JSON so LLM clients can branch on
// the code. Otherwise the plain Error() string is used.
func toolError(err error) toolsCallResult {
	var te *toolerr.Error
	if errors.As(err, &te) {
		if body, marshalErr := json.Marshal(te); marshalErr == nil {
			return toolsCallResult{IsError: true, Content: []ContentBlock{{Type: "text", Text: string(body)}}}
		}
		// Fall through to plain text on marshal failure.
	}
	return toolsCallResult{IsError: true, Content: []ContentBlock{{Type: "text", Text: err.Error()}}}
}
