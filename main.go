package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	sdk "github.com/thingspanel/device-connector-sdk-go"
)

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "bridge" || os.Args[1] == "replay") {
		var err error
		if os.Args[1] == "bridge" {
			err = runBridge(os.Args[2:])
		} else {
			err = runReplay(os.Args[2:])
		}
		if err != nil {
			slog.Error("OCPP command failed", "error", err)
			os.Exit(1)
		}
		return
	}
	info := sdk.FromEnv()
	if info.ServiceIdentifier != "ocpp" || info.InstanceID == "" || info.RuntimeToken == "" || info.BackendURL == "" {
		slog.Error("OCPP managed runtime identity and backend are required")
		os.Exit(1)
	}
	owner, err := loadOwner(os.Getenv)
	if err != nil {
		slog.Error("OCPP explicit owner configuration required")
		os.Exit(1)
	}
	h := newHandler(info, owner)
	server := sdk.NewServer(info, h)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	platform := sdk.NewPlatformClient(info, &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{Proxy: nil}})
	go startReconciliation(ctx, platform, h)
	if err := server.Run(ctx); err != nil {
		slog.Error("connector stopped", "error", err)
		os.Exit(1)
	}
}
