package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/zhenyueyue/Blaco/internal/config"
	"github.com/zhenyueyue/Blaco/internal/server"
	"github.com/zhenyueyue/Blaco/internal/store"
	"github.com/zhenyueyue/Blaco/web"
)

var version = "0.1.0-dev"

func main() {
	addrFlag := flag.String("addr", "", "HTTP listen address (default :8788 or BLACO_ADDR)")
	dataFlag := flag.String("data", "", "Data directory for SQLite & encryption key (default ./data or BLACO_DATA_DIR)")
	openFlag := flag.Bool("open", false, "Automatically open Blaco in the default local browser")
	showVer := flag.Bool("version", false, "Print Blaco version and exit")
	flag.Parse()

	if *showVer {
		fmt.Printf("blaco %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		return
	}

	cfg, err := config.Load(*addrFlag, *dataFlag, *openFlag)
	if err != nil {
		log.Fatalf("[blaco] config error: %v", err)
	}

	st, err := store.Open(cfg.DataDir)
	if err != nil {
		log.Fatalf("[blaco] store error: %v", err)
	}
	defer st.Close()

	webFS, err := web.DistFS()
	if err != nil {
		log.Fatalf("[blaco] embedded frontend error: %v", err)
	}

	srv := server.New(cfg, st, webFS)
	bgCtx, bgCancel := context.WithCancel(context.Background())
	defer bgCancel()
	srv.StartBackground(bgCtx)

	httpServer := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	displayURL := formatDisplayURL(cfg.Addr)
	log.Printf("Blaco %s listening on %s (data: %s)", version, displayURL, cfg.DataDir)

	if cfg.OpenBrowser {
		go openBrowser(displayURL)
	}

	go func() {
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("[blaco] server error: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
	log.Println("[blaco] shutting down gracefully...")
	bgCancel()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)
}

func formatDisplayURL(addr string) string {
	if strings.HasPrefix(addr, ":") {
		return "http://127.0.0.1" + addr
	}
	if strings.HasPrefix(addr, "0.0.0.0:") {
		return "http://127.0.0.1:" + strings.TrimPrefix(addr, "0.0.0.0:")
	}
	return "http://" + addr
}

func openBrowser(u string) {
	time.Sleep(400 * time.Millisecond)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	_ = cmd.Start()
}
