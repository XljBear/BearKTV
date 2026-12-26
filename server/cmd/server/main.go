package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"homektv/internal/api"
	"homektv/internal/auth"
	"homektv/internal/config"
	"homektv/internal/db"
	"homektv/internal/media"
	"homektv/internal/queue"
	"homektv/internal/webhook"
	"homektv/internal/ws"
)

func main() {
	cfg := config.Load()
	if err := cfg.CheckWritable(); err != nil {
		fmt.Fprintln(os.Stderr, "启动失败:", err)
		os.Exit(1)
	}
	store, err := db.Open(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "数据库初始化失败:", err)
		os.Exit(1)
	}
	defer store.Close()

	// 读取后台配置的 ffmpeg 程序目录（为空则使用环境变量或 PATH）
	if saved := store.GetSetting("ffmpeg_path"); saved != "" {
		if _, err := cfg.SetFFmpegDir(saved); err != nil {
			fmt.Fprintf(os.Stderr, "警告: 已保存的 ffmpeg 目录不可用（%s），改用默认 ffmpeg: %v\n", saved, err)
		}
	}

	authMgr := auth.New(cfg.JWTSecret, cfg.AdminUser, cfg.AuthEnabled)
	hub := ws.NewHub()
	ctrl := queue.New(cfg, store, hub)
	hooks := webhook.New(store)
	ctrl.SetWebhook(hooks)
	scanner := media.NewScanner(cfg, store)
	// 修复历史数据中「A&B」被当成一个歌手或整串未关联的问题（幂等）
	if err := scanner.RepairAmpArtists(); err != nil {
		fmt.Fprintln(os.Stderr, "警告: 修复 & 合唱歌手失败:", err)
	}
	srv := api.New(cfg, store, authMgr, scanner, ctrl, hub)
	srv.SetWebhook(hooks)

	// 启动时清理上次运行遗留的媒体缓存
	ctrl.Manager().CleanupAll()
	ctrl.AdManager().CleanupAll()

	// 先转码开屏广告，至少成功一条后再对外提供 HTTP 服务，避免大屏刚接入时无广告可播
	adTimeout := 180 * time.Second
	if v := os.Getenv("AD_READY_TIMEOUT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			adTimeout = time.Duration(n) * time.Second
		}
	}
	ready, total, ok := ctrl.WaitAdsReady(adTimeout)
	if total > 0 && !ok {
		fmt.Printf("警告: 等待开屏广告转码超时（%v），%d 条广告尚未就绪，系统将继续启动并由 WatchAds 补建\n", adTimeout, total-ready)
	} else if total > 0 {
		fmt.Printf("开屏广告已就绪 %d/%d，启动服务\n", ready, total)
	}

	go ctrl.EnsurePrepared()
	go ctrl.Ticker().Start()
	go ctrl.WatchAds()
	ctrl.StartWebhookPlayTicker()

	httpSrv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Router(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		fmt.Printf("HomeKTV server listening on %s (data=%s, prepare=%s)\n",
			cfg.Addr, cfg.DataDir, cfg.PrepareDir)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}()

	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM)
	<-ch
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
}
