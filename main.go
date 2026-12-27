package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
	"techo5.dev/home/internal/addon"
	"techo5.dev/home/internal/backend"
	"techo5.dev/home/internal/matter"
	"techo5.dev/home/internal/storage"
	"techo5.dev/home/internal/ui"
)

// version is stamped by the release build (-ldflags "-X main.version=...").
var version = "dev"

func main() {
	socket := flag.String("matter-socket", "", "private local Matter.js Unix socket (required)")
	metadata := flag.String("metadata-dir", "", "private application metadata directory (defaults to add-on state/metadata)")
	managed := flag.Bool("managed-backend", false, "supervise bundled local Matter service")
	waitRouting := flag.Bool("wait-thread-routing", true, "wait up to 90 seconds for operator-configured Thread routing before starting the managed backend")
	runtimeRoot := flag.String("runtime-root", "", "bundled runtime root (defaults to add-on bin/matter)")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := launch(ctx, *socket, *metadata, *managed, *runtimeRoot, *waitRouting); err != nil {
		log.Print("TECHO5 Home stopped: configuration, state or native API unavailable")
		os.Exit(1)
	}
}
func launch(ctx context.Context, socket, metadata string, managed bool, runtimeRoot string, waitRouting bool) error {
	if !managed {
		return run(ctx, socket, metadata)
	}
	state := os.Getenv("TECHO5_ADDON_STATE")
	if !filepath.IsAbs(state) {
		return errors.New("add-on state unavailable")
	}
	if socket == "" {
		socket = filepath.Join(state, "matter.sock")
	}
	if runtimeRoot == "" {
		bin := os.Getenv("TECHO5_ADDON_BIN")
		if !filepath.IsAbs(bin) {
			return errors.New("add-on runtime unavailable")
		}
		runtimeRoot = filepath.Join(bin, "matter")
	}
	return backend.Run(ctx, backend.Config{Root: runtimeRoot, State: state, Socket: socket, WaitThreadRouting: waitRouting}, func(child context.Context) error { return run(child, socket, metadata) })
}

func run(ctx context.Context, socket, metadata string) error {
	backend, err := matter.New(socket)
	if err != nil {
		return err
	}
	if metadata == "" {
		state := os.Getenv("TECHO5_ADDON_STATE")
		if !filepath.IsAbs(state) {
			return errors.New("add-on state unavailable")
		}
		metadata = filepath.Join(state, "metadata")
	}
	store, data, err := storage.Open(metadata)
	if err != nil {
		return err
	}
	request, stop := context.WithTimeout(ctx, 2*time.Second)
	client, err := addonapi.Dial(request, "")
	stop()
	if err != nil {
		return err
	}
	defer client.Close()
	hello := client.Welcome()
	screen := false
	for _, c := range hello.Capabilities {
		if c == "screen" {
			screen = true
		}
	}
	if hello.API != 1 || !screen || hello.Device.Width <= 0 || hello.Device.Height <= 0 {
		return errors.New("native screen unavailable")
	}
	log.Printf("TECHO5 Home %s ready; open its Add-ons tile", version)
	return addon.Run(ctx, client, backend, store, ui.New(hello.Device.Width, hello.Device.Height, data))
}
