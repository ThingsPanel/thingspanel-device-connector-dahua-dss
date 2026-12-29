package main

import (
	"context"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

func main() {
	info := sdk.FromEnv()
	if info.ServiceIdentifier != "dahua-dss" || info.InstanceID == "" {
		slog.Error("dahua-dss service and instance identity required")
		os.Exit(1)
	}
	pool, e := newProviderPool()
	if e != nil {
		slog.Error("DSS TLS configuration invalid")
		os.Exit(1)
	}
	h := newHandler(info)
	h.core.factory = pool.factory
	server := sdk.NewServer(info, h)
	h.resolveScope = managedScope(server.Platform())
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	path := os.Getenv("DSS_STATE_DIR")
	if path == "" {
		path = "/var/lib/dahua-dss"
	}
	d, e := openDedup(path, 24*time.Hour, 10000)
	if e != nil {
		slog.Error("dedup state unavailable")
		os.Exit(1)
	}
	defer d.Close()
	pub := newMQTTPublisher(info, h.core)
	defer pub.close()
	h.afterSnapshot = func(ctx context.Context) {
		pub.prune()
		out, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		pool.prune(out, h.core.Snapshot())
	}
	var workers sync.WaitGroup
	workers.Add(3)
	go func() { defer workers.Done(); startReconciliation(ctx, server.Platform(), h) }()
	go func() { defer workers.Done(); h.pollStatuses(ctx, pub) }()
	go func() {
		defer workers.Done()
		if e := h.core.RunSubscriptions(ctx, d, pub.sendAlarm, subscriptionOptions{}); e != nil && ctx.Err() == nil {
			slog.Warn("subscription supervisor stopped")
		}
	}()
	// Serve SDK routes through our authenticated local preview wrapper. Heartbeat
	// remains the existing SDK contract, without mounting or changing platform code.
	go func() {
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				_ = server.Platform().Heartbeat(ctx)
			}
		}
	}()
	addr := info.ListenAddr
	if addr == "" {
		addr = ":9001"
	}
	httpServer := &http.Server{Addr: addr, Handler: runtimeHTTP(server, h), ReadHeaderTimeout: 10 * time.Second}
	done := make(chan struct{})
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdown)
		close(done)
	}()
	slog.Info("DSS OSS experimental profile enabled; real device acceptance unverified")
	if e = httpServer.ListenAndServe(); e != nil && e != http.ErrServerClosed {
		stop()
		slog.Error("connector HTTP stopped")
		os.Exit(1)
	}
	stop()
	<-done
	workers.Wait()
	logout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pool.prune(logout, nil)
}
