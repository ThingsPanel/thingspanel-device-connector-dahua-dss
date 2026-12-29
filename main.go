package main

import (
	"context"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	info := sdk.FromEnv()
	if info.ServiceIdentifier != "dahua-dss" || info.InstanceID == "" {
		slog.Error("dahua-dss service identifier and instance ID required")
		os.Exit(1)
	}
	h := newHandler(info)
	server := sdk.NewServer(info, h)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go startReconciliation(ctx, server.Platform(), h)
	slog.Warn("DSS wire adapter blocked: authorized API evidence missing")
	if e := server.Run(ctx); e != nil {
		slog.Error("connector stopped")
		os.Exit(1)
	}
}
