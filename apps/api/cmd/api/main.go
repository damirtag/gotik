// Command api serves the public TikTok post API.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/damirtag/gotik/apps/api/internal/config"
	"github.com/damirtag/gotik/apps/api/internal/delivery"
	"github.com/damirtag/gotik/apps/api/internal/httpapi"
	"github.com/damirtag/gotik/apps/api/internal/tiktok"
)

func main() {
	if err := run(); err != nil {
		slog.Error("API stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel})))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if cfg.APIKey == "" {
		slog.Warn("API key authentication is disabled. Restrict access to loopback.")
	}
	streams := delivery.New(cfg)
	posts := tiktok.NewClient(cfg)
	server := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           httpapi.New(cfg, posts, streams),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      delivery.StreamTimeout + cfg.Timeout,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    32 << 10,
	}
	ended := make(chan error, 1)
	go func() { slog.Info("listening", "addr", server.Addr); ended <- server.ListenAndServe() }()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case err := <-ended:
			return err
		case now := <-ticker.C:
			streams.Prune(now)
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), cfg.Timeout+time.Second)
			defer cancel()
			if err := server.Shutdown(shutdown); err != nil {
				_ = server.Close()
				return err
			}
			if err := <-ended; !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		}
	}
}
