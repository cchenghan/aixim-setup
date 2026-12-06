package main

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"runtime"
	"time"

	"aixim.local/setup/internal/clientconfig"
)

//go:embed ui/*
var bundled embed.FS

func init() { runtime.LockOSThread() }

func main() {
	if err := run(); err != nil {
		displayError(err.Error())
		os.Exit(1)
	}
}

func run() error {
	store, err := clientconfig.New()
	if err != nil {
		return fmt.Errorf("无法打开当前用户的配置目录。%w", err)
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return errors.New("无法初始化本机配置会话。")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return errors.New("无法打开本机窗口连接。")
	}
	defer listener.Close()
	assets, err := fs.Sub(bundled, "ui")
	if err != nil {
		return err
	}
	app := &application{host: listener.Addr().String(), session: hex.EncodeToString(random[:]), assets: assets, store: store, catalog: productionCatalog()}
	server := &http.Server{Handler: app, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 12 * time.Second, IdleTimeout: 45 * time.Second, MaxHeaderBytes: 16 << 10}
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()
	windowErr := showWindow("http://" + app.host + "/?launch=" + app.session)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = server.Shutdown(ctx)
	if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return errors.New("本机配置窗口连接已中断。")
	}
	return windowErr
}
