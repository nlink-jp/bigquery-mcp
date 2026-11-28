package cmd

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/nlink-jp/bigquery-mcp/internal/bq"
	"github.com/nlink-jp/bigquery-mcp/internal/config"
	"github.com/nlink-jp/bigquery-mcp/internal/logging"
	"github.com/nlink-jp/bigquery-mcp/internal/mcpserver"
	"github.com/nlink-jp/bigquery-mcp/internal/tools"
	"github.com/nlink-jp/bigquery-mcp/internal/transport"
	"github.com/spf13/cobra"
)

// configPath is bound to a persistent flag on rootCmd so both
// `bigquery-mcp serve --config=…` and the bare `bigquery-mcp --config=…`
// pick it up.
var configPath string

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Start the MCP stdio server",
	Long:  "Read JSON-RPC messages from stdin and serve MCP tool calls. This is the default when no subcommand is given.",
	RunE:  runServe,
}

// notifyContext is signal.NotifyContext, and serveStdin and serveStdout the
// process's streams; tests stand in for them.
var (
	notifyContext           = signal.NotifyContext
	serveStdin    io.Reader = os.Stdin
	serveStdout   io.Writer = os.Stdout
)

func runServe(cmd *cobra.Command, args []string) error {
	cfg, err := resolveConfig(configPath)
	if err != nil {
		return err
	}
	if cfg.ProjectID == "" {
		return errors.New("no billing project configured: set [project] id in config.toml")
	}

	logger, logFile, err := logging.Setup(cfg.LogLevel, cfg.LogFile)
	if err != nil {
		return err
	}
	if logFile != nil {
		defer logFile.Close()
	}

	ctx, cancel := notifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	client, err := bq.New(ctx, cfg, logger, Version)
	if err != nil {
		return err
	}

	// stdout is the JSON-RPC channel: nothing else may write to it.
	srv := newServer(transport.NewStdioTransport(serveStdin, serveStdout), logger, client, cfg)

	logger.Info("bigquery-mcp serving", "project", cfg.ProjectID, "version", Version)
	// Serve returns nil for EOF and for a signal's cancellation.
	return srv.Serve(ctx)
}

// newServer builds the MCP server that serve runs. It is the only place in
// this package that constructs one, so a test that drives it sees what the
// binary answers.
func newServer(tr *transport.StdioTransport, logger *slog.Logger, client *bq.Client, cfg *config.Config) *mcpserver.Server {
	srv := mcpserver.New("bigquery-mcp", Version, tr, logger)
	tools.Register(srv, client, cfg, logger)
	return srv
}

// resolveConfig loads the explicit path if given, then $BIGQUERY_MCP_CONFIG,
// then the default path. A missing default file yields the defaults (and
// serve refuses to start without a project id).
func resolveConfig(explicit string) (*config.Config, error) {
	if explicit != "" {
		return config.Load(explicit)
	}
	if env := os.Getenv("BIGQUERY_MCP_CONFIG"); env != "" {
		return config.Load(env)
	}
	return config.LoadDefault()
}

func init() {
	rootCmd.AddCommand(serveCmd)
}
