// Package main is the entry point of the GoShort HTTP server.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/anIcedAntFA/goshort/internal/admin"
	"github.com/anIcedAntFA/goshort/internal/api"
	"github.com/anIcedAntFA/goshort/internal/auth"
	"github.com/anIcedAntFA/goshort/internal/cache"
	"github.com/anIcedAntFA/goshort/internal/config"
	"github.com/anIcedAntFA/goshort/internal/encoder"
	mcpserver "github.com/anIcedAntFA/goshort/internal/mcp"
	"github.com/anIcedAntFA/goshort/internal/preview"
	"github.com/anIcedAntFA/goshort/internal/safebrowsing"
	"github.com/anIcedAntFA/goshort/internal/settings"
	"github.com/anIcedAntFA/goshort/internal/shortener"
	"github.com/anIcedAntFA/goshort/internal/storage"
)

var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "ошибка: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	configPath := flag.String("config", "", "путь к TOML-файлу конфигурации (по умолчанию env + встроенные значения)")
	listen := flag.String("listen", "", "локальный HTTP-адрес, например 127.0.0.1:18340")
	watchParent := flag.Bool("exit-on-stdin-close", false, "остановиться при закрытии stdin управляющим процессом")
	mcpMode := flag.Bool("mcp", false, "запустить MCP-сервер через stdio")
	mcpHTTP := flag.String("mcp-http", "", "запустить MCP-сервер по Streamable HTTP на этом адресе (например, :9090)")
	flag.Parse()
	if *listen != "" {
		host, _, err := net.SplitHostPort(*listen)
		if err != nil || !net.ParseIP(host).IsLoopback() {
			return fmt.Errorf("-listen: требуется loopback-адрес с портом")
		}
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return fmt.Errorf("загрузка конфигурации: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("некорректная конфигурация: %w", err)
	}

	config.SetupLogger(cfg.Logging)

	if err := os.MkdirAll(filepath.Dir(cfg.Storage.SQLitePath), 0o750); err != nil {
		return fmt.Errorf("создание каталога данных: %w", err)
	}

	store, err := storage.NewSQLiteStorage(context.Background(), cfg.Storage.SQLitePath)
	if err != nil {
		return fmt.Errorf("открытие хранилища: %w", err)
	}
	defer func() { _ = store.Close() }()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *watchParent {
		go func() { _, _ = io.Copy(io.Discard, os.Stdin); stop() }()
	}

	appSettings, err := settings.New(ctx, store, settingsDefaults(cfg))
	if err != nil {
		return fmt.Errorf("инициализация настроек: %w", err)
	}

	sessionTTL, _ := time.ParseDuration(cfg.Admin.SessionTTL)
	authSvc := auth.NewService(store, sessionTTL)
	created, usingDefault, err := authSvc.EnsureAdmin(ctx, cfg.Admin.Email, cfg.Admin.Password)
	if err != nil {
		return fmt.Errorf("инициализация администратора: %w", err)
	}
	if created {
		slog.Info("создан администратор", "email", cfg.Admin.Email)
	}
	if usingDefault {
		slog.Warn("используется пароль администратора по умолчанию — смените его в /admin/settings",
			"email", cfg.Admin.Email)
	}

	enc, err := encoder.NewSqidsEncoder(uint8(cfg.Shortener.CodeLength)) //nolint:gosec // Validate() ensures [1,255]
	if err != nil {
		return fmt.Errorf("создание кодировщика: %w", err)
	}

	if cfg.Auth.APIKey != "" {
		slog.Info("авторизация по API-ключу включена")
	} else {
		slog.Warn("авторизация по API-ключу отключена — все API-методы доступны без ключа")
	}

	var checker shortener.URLChecker
	if cfg.Security.SafeBrowsingAPIKey != "" {
		checker = safebrowsing.NewChecker(cfg.Security.SafeBrowsingAPIKey)
		slog.Info("Google Safe Browsing включён")
	} else {
		checker = shortener.NoopChecker{}
	}

	previewFetcher := preview.GatedFetcher{
		Enabled: appSettings.LinkPreviewsEnabled,
		Next:    preview.NewHTTPFetcher(),
	}
	svc := shortener.NewService(store, enc, previewFetcher, checker)
	svc.SetDefaults(appSettings.DefaultRedirectStatus, appSettings.DefaultExpiry)

	if *mcpMode || *mcpHTTP != "" {
		if err := runMCPMode(ctx, cfg, svc, *mcpHTTP); err != nil {
			slog.Error("ошибка MCP-сервера", "error", err)
		}
		return nil
	}

	go storage.StartCleanupJob(ctx, store)
	go startSessionCleanup(ctx, authSvc)

	c := cache.Build(cfg.Cache.Driver, cfg.Cache.RedisURL)
	if redisCache, ok := c.(*cache.RedisCache); ok {
		defer func() { _ = redisCache.Close() }()
	}

	adminHandler, err := admin.NewHandler(svc, c, authSvc, appSettings, slog.Default(), admin.Config{
		BaseURL:       cfg.Server.BaseURL,
		Version:       version,
		StorageDriver: cfg.Storage.Driver,
		CacheDriver:   cfg.Cache.Driver,
	})
	if err != nil {
		return fmt.Errorf("инициализация админ-панели: %w", err)
	}

	runHTTPServer(ctx, cfg, svc, c, adminHandler, *listen)

	slog.Info("сервер остановлен")
	return nil
}

func settingsDefaults(cfg *config.Config) settings.Values {
	values := settings.Defaults()
	values.RegistrationEnabled = cfg.Features.RegistrationEnabled
	values.LinkPreviewsEnabled = cfg.Features.LinkPreviewsEnabled
	values.DefaultRedirectStatus = cfg.Features.DefaultRedirectStatus
	values.DefaultExpiry = cfg.Features.DefaultExpiry
	values.Language = cfg.Features.Language
	values.SiteName = cfg.Features.SiteName
	if values.DefaultExpiry == "0" && cfg.Shortener.DefaultExpiry != "" {
		values.DefaultExpiry = cfg.Shortener.DefaultExpiry
	}
	return values
}

func startSessionCleanup(ctx context.Context, authSvc *auth.Service) {
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if n, err := authSvc.CleanupExpiredSessions(ctx); err != nil {
				slog.Warn("не удалось очистить сессии", "error", err)
			} else if n > 0 {
				slog.Info("удалены истёкшие сессии", "count", n)
			}
		}
	}
}

func runMCPMode(ctx context.Context, cfg *config.Config, svc shortener.Service, httpAddr string) error {
	baseURL := cfg.MCP.BaseURL
	if baseURL == "" {
		baseURL = cfg.Server.BaseURL
	}
	srv := mcpserver.NewServer(svc, baseURL)
	if httpAddr != "" {
		slog.Info("запуск MCP-сервера (HTTP)", "addr", httpAddr)
		return srv.RunHTTP(ctx, httpAddr, cfg.Auth.APIKey)
	}
	return srv.RunStdio(ctx)
}

func runHTTPServer(
	ctx context.Context,
	cfg *config.Config,
	svc shortener.Service,
	c shortener.Cache,
	adminHandler *admin.Handler,
	listen string,
) {
	h := api.NewHandler(svc, c, slog.Default(), cfg.Server.BaseURL)
	router := api.NewRouter(h, api.RouterConfig{
		APIKey:           cfg.Auth.APIKey,
		RateLimitEnabled: cfg.RateLimit.Enabled,
		RateLimitRPM:     cfg.RateLimit.RequestsPerMinute,
		AdminRoutes:      adminHandler.RegisterRoutes,
	})

	mcpBaseURL := cfg.MCP.BaseURL
	if mcpBaseURL == "" {
		mcpBaseURL = cfg.Server.BaseURL
	}
	mcpSrv := mcpserver.NewServer(svc, mcpBaseURL)
	router.Handle("/mcp", mcpSrv.HTTPHandler(cfg.Auth.APIKey))

	if listen == "" {
		listen = fmt.Sprintf(":%d", cfg.Server.Port)
	}
	srv := &http.Server{
		Addr:         listen,
		Handler:      router,
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	go func() {
		slog.Info("сервер запущен", "addr", srv.Addr, "base_url", cfg.Server.BaseURL)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("ошибка сервера", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	slog.Info("остановка сервера...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("ошибка остановки", "error", err)
	}
}
