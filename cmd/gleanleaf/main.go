package main

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/progamesigner/gleanleaf/internal/engine"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: gleanleaf serve|api|scheduler|worker|migrate|openapi")
	}
	if err := run(os.Args[1]); err != nil {
		log.Fatal(err)
	}
}

func run(mode string) error {
	switch mode {
	case "openapi":
		return engine.OpenAPI(os.Stdout)
	case "api", "serve":
		if os.Getenv("GLEANLEAF_PASSWORD") == "" {
			return errors.New("請設定 GLEANLEAF_PASSWORD")
		}
	case "migrate", "scheduler", "worker":
	default:
		return errors.New("unknown command")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	path := os.Getenv("GLEANLEAF_DB")
	if path == "" {
		if err := os.MkdirAll("instance", 0700); err != nil {
			return err
		}
		path = "instance/gleanleaf.sqlite3"
	}
	db, err := engine.Open(ctx, path)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return errors.New("無法開啟或更新資料庫，請檢查 GLEANLEAF_DB 與權限")
	}
	defer db.Close()
	switch mode {
	case "migrate":
		return nil
	case "scheduler", "worker":
		db.Run(ctx, mode == "scheduler")
		return nil
	}
	var wg sync.WaitGroup
	defer func() { stop(); wg.Wait() }()
	if mode == "serve" {
		wg.Go(func() { db.Run(ctx, true) })
		wg.Go(func() { db.Run(ctx, false) })
	}
	files := http.FileServerFS(assets)
	spa := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if file, err := fs.Stat(assets, name); err != nil || file.IsDir() {
			if _, err = fs.Stat(assets, "index.html"); err != nil {
				http.NotFound(w, r)
				return
			}
			r.URL.Path = "/"
		}
		files.ServeHTTP(w, r)
	})
	srv := &http.Server{Addr: env("GLEANLEAF_ADDR", "127.0.0.1:8080"),
		Handler:           db.Handler(os.Getenv("GLEANLEAF_PASSWORD"), os.Getenv("GLEANLEAF_ORIGIN"), spa),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 90 * time.Second}
	wg.Go(func() {
		<-ctx.Done()
		timeout, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if srv.Shutdown(timeout) != nil {
			srv.Close()
		}
	})
	log.Printf("拾頁 Gleanleaf · %s", srv.Addr)
	err = srv.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
