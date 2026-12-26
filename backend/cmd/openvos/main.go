package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"openvos/internal/api"
	"openvos/internal/audit"
	"openvos/internal/billing"
	"openvos/internal/config"
	"openvos/internal/report"
	"openvos/internal/schema"
	"openvos/internal/telephony"
)

func main() {
	path := flag.String("config", "openvos.toml", "TOML 配置文件")
	reset := flag.Bool("reset_passwd", false, "交互式重置 admin 密码")
	flag.Parse()
	var banner sync.WaitGroup
	if !*reset {
		banner.Go(func() { showStartupBanner(os.Stdout) })
	}
	err := run(*path, *reset)
	banner.Wait() // 避免动画刷新覆盖启动错误。
	if err != nil {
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	handler, closeHandler := api.New(ctx, db, log, cfg)
	reportDone := make(chan struct{})
	go func() {
		defer close(reportDone)
		for ctx.Err() == nil {
			worker, err := cfg.ConnectReports()
			if err == nil {
				pool, _ := worker.DB()
				defer pool.Close()
				report.Run(ctx, worker, log)
				return
			}
			log.Error("报表数据库连接失败，一分钟后重试", zap.Error(err))
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Minute):
			}
		}
	}()
	archiveDone := make(chan struct{})
	go func() {
		defer close(archiveDone)
		telephony.RunCallArchive(ctx, db, log)
	}()
	retentionDone := make(chan struct{})
	go func() {
		defer close(retentionDone)
		audit.RunRetention(ctx, db, log)
	}()
	monthlyDone := make(chan struct{})
	go func() {
		defer close(monthlyDone)
		billing.RunMonthlyMinimums(ctx, db, log)
	}()
	defer func() {
		stop()
		closeHandler()
		<-archiveDone
		<-reportDone
		<-retentionDone
		<-monthlyDone
	}()
	srv := &http.Server{
		Addr:              cfg.AdminAddress(),
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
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
