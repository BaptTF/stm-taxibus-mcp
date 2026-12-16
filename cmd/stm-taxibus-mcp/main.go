package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BaptTF/stm-taxibus-mcp/internal/config"
	"github.com/BaptTF/stm-taxibus-mcp/internal/mcpserver"
	"github.com/BaptTF/stm-taxibus-mcp/internal/stm"
)

func main() {
	httpAddr := flag.String("http", "", "Listen address for Streamable HTTP mode (e.g. :8080). Defaults to :<PORT> when PORT is set, otherwise stdio.")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("invalid configuration", "error", err)
		os.Exit(1)
	}

	client, err := stm.NewClient(cfg)
	if err != nil {
		logger.Error("failed to initialize STM client", "error", err)
		os.Exit(1)
	}

	srv := mcpserver.New(cfg, client)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	listenAddr := *httpAddr
	if listenAddr == "" && cfg.Port != "" {
		listenAddr = ":" + cfg.Port
	}

	if listenAddr == "" {
		logger.Info("starting STM Taxibus MCP server on stdio", "timezone", cfg.Timezone, "cutoff", cfg.MorningCutoff)
		if err := srv.Run(ctx, &mcp.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
			logger.Error("stdio server exited with error", "error", err)
			os.Exit(1)
		}
		return
	}

	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return srv
	}, &mcp.StreamableHTTPOptions{
		Stateless: true,
		Logger:    logger,
	})

	mux := http.NewServeMux()
	mux.Handle("/mcp", mcpHandler)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})

	httpServer := &http.Server{
		Addr:              listenAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			logger.Error("graceful shutdown failed", "error", err)
		}
	}()

	logger.Info("starting STM Taxibus MCP server on HTTP",
		"addr", listenAddr,
		"endpoint", "/mcp",
		"timezone", cfg.Timezone,
		"cutoff", cfg.MorningCutoff,
	)

	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("HTTP server failed", "error", err)
		os.Exit(1)
	}
}
