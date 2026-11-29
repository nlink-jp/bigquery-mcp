// Package tools implements the six bigquery-mcp tools (RFP §2).
//
// Every tool is a mcptool.Tool descriptor plus a (*deps) handler,
// registered in Register, covered by tools_test.go against a fake
// BigQuery, and listed in get_usage. The execution path of query — dry
// run, gate, run, shape — is fixed here and cannot be reordered by a
// caller (ADR-0002, ADR-0003).
package tools

import (
	"log/slog"
	"strings"

	"github.com/nlink-jp/mcptool"

	"github.com/nlink-jp/bigquery-mcp/internal/bq"
	"github.com/nlink-jp/bigquery-mcp/internal/config"
	"github.com/nlink-jp/bigquery-mcp/internal/toolerr"
)

// deps carries the shared dependencies into the handlers.
type deps struct {
	client *bq.Client
	cfg    *config.Config
	logger *slog.Logger
}

// Register adds every tool to the MCP server, in the order tools/list shows
// them. mcptool checks each schema against its argument struct (closed, the
// same names) and decodes the arguments before the tool runs (ADR-0006).
func Register(ms *mcptool.Server, c *bq.Client, cfg *config.Config, logger *slog.Logger) error {
	d := &deps{client: c, cfg: cfg, logger: logger}
	for _, add := range []func() error{
		func() error { return mcptool.Add(ms, listDatasetsTool, d.listDatasets) },
		func() error { return mcptool.Add(ms, listTablesTool, d.listTables) },
		func() error { return mcptool.Add(ms, describeTableTool, d.describeTable) },
		func() error { return mcptool.Add(ms, dryRunTool, d.dryRun) },
		func() error { return mcptool.Add(ms, queryTool, d.query) },
		func() error { return mcptool.AddNoArgs(ms, getUsageTool, d.getUsage) },
	} {
		if err := add(); err != nil {
			return err
		}
	}
	return nil
}

// required refuses an empty (or whitespace-only) value as invalid_arguments
// naming the argument; one left out never gets here — mcptool answers
// missing_argument.
func required(name, value string) error {
	if strings.TrimSpace(value) == "" {
		return mcptool.Errorf(toolerr.CodeInvalidArguments, "%s is required", name).With("argument", name)
	}
	return nil
}

// optional refuses a value given as only whitespace; an empty one means "not
// given" (the configured default applies).
func optional(name, value string) error {
	if value != "" && strings.TrimSpace(value) == "" {
		return mcptool.Errorf(toolerr.CodeInvalidArguments, "%s is blank; omit it to use the configured default", name).With("argument", name)
	}
	return nil
}
