package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"openvos/internal/api"
	"openvos/internal/config"
	"openvos/internal/schema"
)

func main() {
	path := flag.String("config", "openvos.toml", "TOML 配置文件")
	reset := flag.Bool("reset_passwd", false, "交互式重置 admin 密码")
	flag.Parse()
	if err := run(*path, *reset); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(path string, reset bool) error {
	cfg, err := config.LoadOrCreate(path)
	if err != nil {
		return err
	}
	if reset {
		return resetAdminPassword(cfg)
	}
	log, closeLog, err := cfg.Logger()
	if err != nil {
		return err
	}
	defer closeLog()
	db, err := cfg.Connect()
	if err != nil {
		return err
	}
	pool, _ := db.DB()
	defer pool.Close()
	if err := schema.Ensure(db); err != nil {
		return fmt.Errorf("业务库启动检查失败，请核对部署权限及 docs/database.md，%w", err)
	}
	gin.SetMode(gin.ReleaseMode)
	srv := &http.Server{
		Addr:              cfg.AdminAddress(),
		Handler:           api.New(db, log, cfg),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	log.Info("管理端启动", zap.String("addr", srv.Addr))
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		timeout, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(timeout)
	}
}
