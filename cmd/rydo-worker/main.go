package main

import (
	"context"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgxpool"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"rydo-backend/internal/linebot"
	"sync/atomic"
	"syscall"
	"time"
)

func run(ctx context.Context, logger *slog.Logger) int {
	c, e := linebot.FromEnv()
	if e != nil {
		logger.Error("invalid LINE configuration")
		return 1
	}
	opt, e := asynq.ParseRedisURI(os.Getenv("REDIS_URL"))
	if e != nil {
		logger.Error("invalid Redis configuration")
		return 1
	}
	timeout, e := linebot.DurationEnv("SHUTDOWN_TIMEOUT", 20*time.Second)
	if e != nil {
		logger.Error("invalid shutdown configuration")
		return 1
	}
	interval, e := linebot.DurationEnv("LINE_RELAY_INTERVAL", time.Second)
	if e != nil {
		logger.Error("invalid relay configuration")
		return 1
	}
	pool, e := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if e != nil {
		logger.Error("invalid database configuration")
		return 1
	}
	defer pool.Close()
	s, e := linebot.New(pool, c)
	if e != nil {
		return 1
	}
	client := asynq.NewClient(opt)
	defer client.Close()
	worker := asynq.NewServer(opt, asynq.Config{Concurrency: 4, ShutdownTimeout: timeout, Logger: queueLogger{logger}})
	if e = worker.Start(s.Handler()); e != nil {
		logger.Error("worker start failed")
		return 1
	}
	defer worker.Shutdown()
	var stopping atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health/live", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	mux.HandleFunc("GET /health/ready", func(w http.ResponseWriter, r *http.Request) {
		check, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		var ready bool
		if stopping.Load() {
			w.WriteHeader(503)
			return
		}
		if e := pool.QueryRow(check, "SELECT version>=4 AND NOT dirty FROM schema_migrations").Scan(&ready); e != nil || !ready {
			w.WriteHeader(503)
			return
		}
		// Ping is bounded by the Redis client's configured timeout.
		if e := client.Ping(); e != nil {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(200)
	})
	addr := os.Getenv("WORKER_HEALTH_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8081"
	}
	server := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	stopped := make(chan error, 1)
	go func() { stopped <- server.ListenAndServe() }()
	tick := time.NewTicker(interval)
	defer tick.Stop()
	maintenance := time.NewTicker(time.Minute)
	defer maintenance.Stop()
	for {
		select {
		case <-ctx.Done():
			stopping.Store(true)
			worker.Stop()
			shutdown, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			if e = server.Shutdown(shutdown); e != nil {
				logger.Error("health shutdown failed")
				return 1
			}
			return 0
		case <-stopped:
			logger.Error("worker health listener stopped")
			return 1
		case <-tick.C:
			work, cancel := context.WithTimeout(ctx, 5*time.Second)
			e = s.Relay(work, client)
			cancel()
			if e != nil {
				logger.Error("inbox relay unavailable")
			}
		case <-maintenance.C:
			work, cancel := context.WithTimeout(ctx, 5*time.Second)
			if e = s.Cleanup(work); e != nil {
				logger.Error("retention unavailable")
			}
			if counts, e := s.Counts(work); e == nil {
				logger.Info("inbox counts", "states", counts)
			} else {
				logger.Error("inbox metrics unavailable")
			}
			cancel()
		}
	}
}

// Asynq error strings can contain task context. Emit only fixed operational messages.
type queueLogger struct{ l *slog.Logger }

func (q queueLogger) Debug(...interface{}) {}
func (q queueLogger) Info(...interface{})  { q.l.Info("queue lifecycle") }
func (q queueLogger) Warn(...interface{})  { q.l.Warn("queue warning") }
func (q queueLogger) Error(...interface{}) { q.l.Error("queue unavailable") }
func (q queueLogger) Fatal(...interface{}) { q.l.Error("queue fatal error") }
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	stop()
	os.Exit(code)
}
