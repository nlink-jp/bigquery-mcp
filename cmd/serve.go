package cmd

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"

	"github.com/nlink-jp/bigquery-mcp/internal/bq"
	"github.com/nlink-jp/bigquery-mcp/internal/config"
	"github.com/nlink-jp/bigquery-mcp/internal/logging"
	"github.com/nlink-jp/bigquery-mcp/internal/tools"
	"github.com/nlink-jp/mcptool"
	"github.com/nlink-jp/mcptool/serve"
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

// serveStdin and serveStdout are the process's streams; tests stand in for
// them (and for the signal, through serve.NotifyContext).
var (
	serveStdin  io.Reader = os.Stdin
	serveStdout io.Writer = os.Stdout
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

	client, err := bq.New(context.Background(), cfg, logger, Version)
	if err != nil {
		return err
	}

	// stdout is the JSON-RPC channel: nothing else may write to it.
	ms, err := newServer(logger, client, cfg)
	if err != nil {
		return err
	}

	logger.Info("bigquery-mcp serving", "project", cfg.ProjectID, "version", Version)
	// serve.Run cancels the server's ctx on SIGINT and SIGTERM (a test stands
	// in for the signal through serve.NotifyContext) and returns nil for EOF
	// and for a signal's cancellation.
	return serve.Run(context.Background(), ms, serve.Options{Stdin: serveStdin, Stdout: serveStdout})
}

// newServer builds the MCP server that serve runs. It is the only place in
// this package that constructs one, so a test that drives it sees what the
// binary answers.
func newServer(logger *slog.Logger, client *bq.Client, cfg *config.Config) (*mcptool.Server, error) {
	ms, err := mcptool.New(mcptool.Info{Name: "bigquery-mcp", Version: Version}, mcptool.Options{Logger: logger})
	if err != nil {
		return nil, err
	}
	if err := tools.Register(ms, client, cfg, logger); err != nil {
		return nil, err
	}
	return ms, nil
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
