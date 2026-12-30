package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"math"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"hostshare/internal/api"
	"hostshare/internal/auth"
	"hostshare/internal/autostart"
	"hostshare/internal/catalog"
	"hostshare/internal/config"
	"hostshare/internal/media"
	"hostshare/internal/media/hwaccel"
	"hostshare/internal/store"
	"hostshare/internal/thumbs"
	"hostshare/internal/transport"
	"hostshare/internal/tray"
	"hostshare/internal/tunnel"
	"hostshare/web"
)

type multiFlag []string

func (m *multiFlag) String() string {
	return strings.Join(*m, ",")
}

func (m *multiFlag) Set(value string) error {
	*m = append(*m, value)
	return nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatalf("host: %v", err)
	}
}

func run(args []string) error {
	cfg := config.Default()

	fs := flag.NewFlagSet("host", flag.ContinueOnError)
	var shares multiFlag
	var proxies multiFlag
	var maxMBps float64

	fs.StringVar(&cfg.ListenAddr, "addr", cfg.ListenAddr, "External client HTTP listen address (host:port)")
	fs.StringVar(&cfg.AdminListenAddr, "admin-addr", cfg.AdminListenAddr, "Localhost-only Host Admin HTTP listen address (127.0.0.1:port)")
	fs.StringVar(&cfg.Domain, "domain", cfg.Domain, "Custom Host workspace domain name")
	fs.StringVar(&cfg.DataDir, "data-dir", cfg.DataDir, "Base directory for persistent HostShare data (or HOSTSHARING_DATA_DIR)")
	fs.StringVar(&cfg.DBPath, "db", cfg.DBPath, "Path to SQLite metadata database")
	fs.StringVar(&cfg.ThumbCacheDir, "thumbs-dir", cfg.ThumbCacheDir, "Directory for cached thumbnails")
	fs.StringVar(&cfg.FFmpegPath, "ffmpeg", cfg.FFmpegPath, "Optional path to ffmpeg binary")
	fs.StringVar(&cfg.TranscodeHWAccel, "transcode-hwaccel", cfg.TranscodeHWAccel, "Tier 3 HLS hardware acceleration mode: auto, cpu, nvenc, qsv, videotoolbox, or vaapi")
	fs.IntVar(&cfg.ThumbWorkers, "thumb-workers", cfg.ThumbWorkers, "Max concurrent thumbnail workers")
	fs.Float64Var(&maxMBps, "max-mbps", 0, "Global upload bandwidth cap in MB/s (0 = unlimited)")
	fs.IntVar(&cfg.MaxConcurrentStreams, "max-streams", cfg.MaxConcurrentStreams, "Max concurrent stream/download slots (0 = unlimited)")
	fs.DurationVar(&cfg.HeartbeatInterval, "heartbeat", cfg.HeartbeatInterval, "WebSocket host_status heartbeat interval")
	fs.BoolVar(&cfg.Headless, "headless", false, "Run without desktop system tray UI")
	fs.StringVar(&cfg.AuthMode, "auth-mode", cfg.AuthMode, "Client auth mode: open, static, or dynamic")
	fs.StringVar(&cfg.StaticPassword, "static-password", "", "Initial static password (Argon2id hashed at rest, never stored plaintext)")
	fs.DurationVar(&cfg.DynamicTTL, "dynamic-ttl", cfg.DynamicTTL, "Rotation TTL for dynamic domain access codes (e.g. 15m, 1h, 24h)")
	fs.StringVar(&cfg.TransportMode, "transport", cfg.TransportMode, "External client transport mode: direct or tsnet")
	fs.StringVar(&cfg.PublicURL, "public-url", cfg.PublicURL, "Optional public URL override for direct/reverse-proxy mode")
	fs.StringVar(&cfg.TSNetHostname, "tsnet-hostname", cfg.TSNetHostname, "Tailscale node hostname when transport=tsnet")
	fs.StringVar(&cfg.TSNetStateDir, "tsnet-dir", cfg.TSNetStateDir, "Directory for embedded Tailscale tsnet state")
	fs.BoolVar(&cfg.TSNetFunnel, "tsnet-funnel", cfg.TSNetFunnel, "Expose public HTTPS *.ts.net URL via Tailscale Funnel")
	fs.StringVar(&cfg.TSNetAuthKey, "tsnet-auth-key", "", "Optional Tailscale auth key (or TS_AUTHKEY env var)")
	fs.Var(&shares, "share", "Directory to index and share (repeatable)")
	fs.Var(&proxies, "trusted-proxy", "Trusted reverse-proxy IP or CIDR (repeatable; defaults to 127.0.0.1/32)")

	if err := fs.Parse(args); err != nil {
		return err
	}
	visited := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})

	cfg.ShareDirs = shares
	if visited["data-dir"] {
		resolved, err := config.ResolveStoragePaths(cfg.DataDir)
		if err != nil {
			return err
		}
		cfg.DataDir = resolved.DataDir
		if !visited["db"] {
			cfg.DBPath = resolved.DBPath
		}
		if !visited["tsnet-dir"] {
			cfg.TSNetStateDir = resolved.TSNetStateDir
		}
		if !visited["thumbs-dir"] {
			cfg.ThumbCacheDir = resolved.ThumbCacheDir
		}
	}
	if visited["trusted-proxy"] {
		cfg.TrustedProxies = proxies
	}
	if cfg.TSNetAuthKey == "" {
		cfg.TSNetAuthKey = strings.TrimSpace(os.Getenv("TS_AUTHKEY"))
	}
	if maxMBps < 0 {
		return fmt.Errorf("config: max-mbps must be >= 0")
	}
	if maxMBps > 0 {
		cfg.BandwidthLimitBPS = int64(math.Round(maxMBps * 1024 * 1024))
	}

	if err := cfg.Validate(); err != nil {
		return err
	}

	exePath, _ := os.Executable()
	var extraLegacyDirs []string
	if exePath != "" {
		extraLegacyDirs = append(extraLegacyDirs, filepath.Dir(exePath))
	}
	migrations, err := config.MigrateLegacyState(config.StoragePaths{
		DataDir:       cfg.DataDir,
		DBPath:        cfg.DBPath,
		TSNetStateDir: cfg.TSNetStateDir,
		ThumbCacheDir: cfg.ThumbCacheDir,
	}, extraLegacyDirs...)
	if err != nil {
		return fmt.Errorf("migrate legacy state: %w", err)
	}
	for _, msg := range migrations {
		log.Printf("host: %s", msg)
	}
	log.Printf("host: storage paths data_dir=%q db=%q tsnet_dir=%q thumbs_dir=%q",
		cfg.DataDir, cfg.DBPath, cfg.TSNetStateDir, cfg.ThumbCacheDir)

	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	st, err := store.Open(runCtx, cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer func() {
		if closeErr := st.Close(); closeErr != nil {
			log.Printf("host: close store error: %v", closeErr)
		}
	}()

	applyPersistedSettings(runCtx, st, &cfg, visited)

	trustedProxies, err := tunnel.ParseTrustedProxies(cfg.TrustedProxies)
	if err != nil {
		return err
	}

	authSvc, err := auth.NewService(runCtx, st, auth.Config{
		InitialMode:           cfg.AuthMode,
		InitialStaticPassword: cfg.StaticPassword,
		InitialDynamicTTL:     cfg.DynamicTTL,
		OverrideModeFromCLI:   visited["auth-mode"],
		OverrideStaticFromCLI: visited["static-password"],
		OverrideDynamicTTLCLI: visited["dynamic-ttl"],
	})
	if err != nil {
		return fmt.Errorf("init auth: %w", err)
	}
	// Clear plaintext CLI password from memory struct after Argon2id hashing.
	cfg.StaticPassword = ""
	if state, stErr := authSvc.AdminState(runCtx); stErr == nil {
		log.Printf("host: authentication initialized (mode=%s)", state.Mode)
	}

	thumbSvc, err := thumbs.NewService(cfg.ThumbCacheDir, cfg.FFmpegPath, cfg.ThumbWorkers)
	if err != nil {
		return fmt.Errorf("init thumbs: %w", err)
	}

	mediaCacheDir := filepath.Join(filepath.Dir(cfg.ThumbCacheDir), "media")
	mediaSvc, err := media.NewService(media.Config{
		CacheDir:    mediaCacheDir,
		FFmpegPath:  cfg.FFmpegPath,
		HWAccelMode: hwaccel.Mode(cfg.TranscodeHWAccel),
		Store:       st,
	})
	if err != nil {
		return fmt.Errorf("init media pipeline: %w", err)
	}
	defer func() {
		if closeErr := mediaSvc.Close(); closeErr != nil {
			log.Printf("host: close media pipeline error: %v", closeErr)
		}
	}()

	indexer := catalog.NewIndexer(st, thumbSvc.FFmpegAvailable())
	stats, err := indexer.RegisterAndScan(runCtx, cfg.ShareDirs)
	if err != nil {
		return fmt.Errorf("index shared folders: %w", err)
	}
	log.Printf("host: indexed %d files (pruned %d, skipped %d); ffmpeg=%v",
		stats.Indexed, stats.Pruned, stats.Skipped, thumbSvc.FFmpegAvailable())

	webFS, err := web.DistFS()
	if err != nil {
		return fmt.Errorf("init embedded frontend: %w", err)
	}

	transportCfg := transport.Config{
		Mode:           cfg.TransportMode,
		BindAddr:       cfg.ListenAddr,
		PublicURL:      cfg.PublicURL,
		TrustedProxies: cfg.TrustedProxies,
		TSNetHostname:  transport.SanitizeTSNetHostname(cfg.TSNetHostname),
		TSNetStateDir:  cfg.TSNetStateDir,
		TSNetFunnel:    cfg.TSNetFunnel,
		TSNetAuthKey:   cfg.TSNetAuthKey,
	}
	if err := transport.ValidateConfig(transportCfg); err != nil {
		return fmt.Errorf("invalid transport config: %w", err)
	}

	limiter := api.NewTransferLimiter(cfg.BandwidthLimitBPS, cfg.MaxConcurrentStreams)
	hostCtrl := api.NewHostController(api.HostControllerConfig{
		ListenAddr:        cfg.ListenAddr,
		Domain:            cfg.Domain,
		DataDir:           cfg.DataDir,
		HeartbeatInterval: cfg.HeartbeatInterval,
		TrustedProxies:    trustedProxies,
		TransportConfig:   &transportCfg,
		WebFS:             webFS,
		Limiter:           limiter,
		Auth:              authSvc,
		Media:             mediaSvc,
	}, st, thumbSvc)

	watcher, err := catalog.NewWatcher(st, indexer, 250*time.Millisecond, func(ev catalog.CatalogChangeEvent) {
		log.Printf("host: filesystem delta detected (indexed=%d pruned=%d); broadcasting catalog refresh",
			ev.Stats.Indexed, ev.Stats.Pruned)
		hostCtrl.BroadcastCatalogUpdated()
	})
	if err != nil {
		return fmt.Errorf("init folder watcher: %w", err)
	}
	if err := watcher.Start(runCtx); err != nil {
		_ = watcher.Close()
		return fmt.Errorf("start folder watcher: %w", err)
	}
	defer func() {
		if closeErr := watcher.Close(); closeErr != nil {
			log.Printf("host: close watcher error: %v", closeErr)
		}
	}()

	if err := hostCtrl.ComeOnline(runCtx); err != nil {
		return err
	}
	log.Printf("host: client transport %q listening on %s", hostCtrl.Domain(), hostCtrl.PublicURL())

	autoMgr := autostart.NewOSManager(autostart.AppSpec{
		AppName:        autostart.DefaultAppName,
		AppID:          autostart.DefaultAppID,
		ExecutablePath: exePath,
		Args:           buildAutostartArgs(cfg),
	})

	adminLn, err := net.Listen("tcp", cfg.AdminListenAddr)
	if err != nil {
		_ = hostCtrl.GoOffline(context.Background())
		return fmt.Errorf("listen admin %s: %w", cfg.AdminListenAddr, err)
	}
	adminURL := "http://" + adminLn.Addr().String()

	var trayAdapter tray.Adapter
	syncTray := func() {
		if trayAdapter == nil {
			return
		}
		autoOn, _ := autoMgr.IsEnabled()
		trayAdapter.UpdateState(tray.State{
			HostOnline:       hostCtrl.IsOnline(),
			AutostartEnabled: autoOn,
			Domain:           hostCtrl.Domain(),
			AdminURL:         adminURL,
		})
	}

	adminSrv, err := api.NewAdminServer(api.AdminServerConfig{
		ListenAddr:       adminLn.Addr().String(),
		WebFS:            webFS,
		Auth:             authSvc,
		Media:            mediaSvc,
		OnSettingsChange: syncTray,
	}, st, indexer, watcher, hostCtrl, autoMgr)
	if err != nil {
		_ = adminLn.Close()
		_ = hostCtrl.GoOffline(context.Background())
		return fmt.Errorf("init admin server: %w", err)
	}

	hostCtrl.SetOnStateChange(func(_ bool) {
		syncTray()
	})

	adminErrCh := make(chan error, 1)
	go func() {
		adminErrCh <- adminSrv.Serve(adminLn)
	}()
	log.Printf("host: isolated admin console listening on %s", adminURL)

	autoOn, _ := autoMgr.IsEnabled()
	trayAdapter = tray.New(cfg.Headless, tray.State{
		HostOnline:       hostCtrl.IsOnline(),
		AutostartEnabled: autoOn,
		Domain:           hostCtrl.Domain(),
		AdminURL:         adminURL,
	}, tray.Callbacks{
		OnOpenConsole: func() {
			if err := tray.OpenLocalConsoleURL(adminURL); err != nil {
				log.Printf("host: open console failed: %v", err)
			}
		},
		OnToggleAutostart: func(next bool) error {
			if err := autoMgr.SetEnabled(next); err != nil {
				return err
			}
			syncTray()
			return nil
		},
		OnTogglePower: func(nextOnline bool) error {
			opCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
			defer cancel()
			var opErr error
			if nextOnline {
				opErr = hostCtrl.ComeOnline(opCtx)
			} else {
				opErr = hostCtrl.GoOffline(opCtx)
			}
			syncTray()
			return opErr
		},
		OnQuit: func() {
			cancelRun()
		},
	})

	trayErrCh := make(chan error, 1)
	go func() {
		trayErrCh <- trayAdapter.Run(runCtx)
	}()

	var runErr error
	select {
	case serveErr := <-adminErrCh:
		runErr = serveErr
		cancelRun()
	case trayErr := <-trayErrCh:
		if trayErr != nil {
			log.Printf("host: tray exited with error: %v", trayErr)
		}
		cancelRun()
	case <-runCtx.Done():
	}

	log.Printf("host: shutdown initiated; notifying clients and draining...")
	trayAdapter.Close()

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancelShutdown()

	if err := hostCtrl.GoOffline(shutdownCtx); err != nil && runErr == nil {
		runErr = fmt.Errorf("shutdown client server: %w", err)
	}
	if err := adminSrv.Shutdown(shutdownCtx); err != nil && runErr == nil {
		runErr = fmt.Errorf("shutdown admin server: %w", err)
	}

	select {
	case serveErr := <-adminErrCh:
		if serveErr != nil && !errors.Is(serveErr, net.ErrClosed) && runErr == nil {
			runErr = serveErr
		}
	case <-time.After(time.Second):
	}

	log.Printf("host: shutdown complete")
	return runErr
}

func applyPersistedSettings(ctx context.Context, st *store.Store, cfg *config.Config, visited map[string]bool) {
	saved, err := st.ListSettings(ctx)
	if err != nil {
		return
	}
	if !visited["domain"] {
		if v := strings.TrimSpace(saved[api.SettingKeyDomain]); v != "" {
			cfg.Domain = v
		}
	}
	if !visited["max-mbps"] {
		if v, ok := saved[api.SettingKeyBandwidthLimitBPS]; ok {
			if parsed, err := strconv.ParseInt(v, 10, 64); err == nil && parsed >= 0 {
				cfg.BandwidthLimitBPS = parsed
			}
		}
	}
	if !visited["max-streams"] {
		if v, ok := saved[api.SettingKeyMaxStreams]; ok {
			if parsed, err := strconv.Atoi(v); err == nil && parsed >= 0 {
				cfg.MaxConcurrentStreams = parsed
			}
		}
	}
	if !visited["transport"] {
		if v := strings.ToLower(strings.TrimSpace(saved[api.SettingKeyTransportMode])); v == transport.ModeDirect || v == transport.ModeTSNet {
			cfg.TransportMode = v
		}
	}
	if !visited["public-url"] {
		if v, ok := saved[api.SettingKeyTransportPublicURL]; ok {
			cfg.PublicURL = strings.TrimSpace(v)
		}
	}
	if !visited["trusted-proxy"] {
		if v, ok := saved[api.SettingKeyTransportTrustedProxies]; ok {
			parts := strings.Split(v, ",")
			list := make([]string, 0, len(parts))
			for _, p := range parts {
				if trimmed := strings.TrimSpace(p); trimmed != "" {
					list = append(list, trimmed)
				}
			}
			cfg.TrustedProxies = list
		}
	}
	if !visited["tsnet-hostname"] {
		if v := strings.TrimSpace(saved[api.SettingKeyTransportTSNetHostname]); v != "" {
			cfg.TSNetHostname = v
		}
	}
	if !visited["tsnet-funnel"] {
		if v, ok := saved[api.SettingKeyTransportTSNetFunnel]; ok {
			if parsed, err := strconv.ParseBool(v); err == nil {
				cfg.TSNetFunnel = parsed
			}
		}
	}
	if !visited["transcode-hwaccel"] {
		if v, ok := saved[api.SettingKeyTranscodeHWAccel]; ok {
			if parsed, valid := hwaccel.ParseMode(v); valid {
				cfg.TranscodeHWAccel = string(parsed)
			}
		}
	}
}

func buildAutostartArgs(cfg config.Config) []string {
	args := []string{
		"--addr", cfg.ListenAddr,
		"--admin-addr", cfg.AdminListenAddr,
	}
	if cfg.DataDir != "" {
		args = append(args, "--data-dir", cfg.DataDir)
	}
	args = append(args,
		"--db", cfg.DBPath,
		"--thumbs-dir", cfg.ThumbCacheDir,
	)
	return args
}
