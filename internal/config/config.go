package config

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hostshare/internal/media/hwaccel"
)

// Config holds runtime settings for the Host daemon.
type Config struct {
	ListenAddr           string
	AdminListenAddr      string
	Domain               string
	DataDir              string
	DBPath               string
	ThumbCacheDir        string
	ShareDirs            []string
	FFmpegPath           string
	TranscodeHWAccel     string
	ThumbWorkers         int
	BandwidthLimitBPS    int64
	MaxConcurrentStreams int
	HeartbeatInterval    time.Duration
	ShutdownTimeout      time.Duration
	TrustedProxies       []string
	Headless             bool

	// Milestone 4 Auth & Pluggable Transport configuration.
	AuthMode       string
	StaticPassword string
	DynamicTTL     time.Duration
	TransportMode  string
	PublicURL      string
	TSNetHostname  string
	TSNetStateDir  string
	TSNetFunnel    bool
	TSNetAuthKey   string
}

// Default returns sensible low-footprint defaults for the Host.
func Default() Config {
	paths, err := ResolveStoragePaths(strings.TrimSpace(os.Getenv(EnvDataDir)))
	if err != nil {
		paths = StoragePaths{
			DataDir:       ".",
			DBPath:        "hostshare.db",
			ThumbCacheDir: filepath.Join(".hostshare-cache", "thumbs"),
			TSNetStateDir: ".hostshare-tsnet",
		}
	}
	return Config{
		ListenAddr:           "127.0.0.1:8080",
		AdminListenAddr:      "127.0.0.1:8081",
		Domain:               "my-host",
		DataDir:              paths.DataDir,
		DBPath:               paths.DBPath,
		ThumbCacheDir:        paths.ThumbCacheDir,
		TranscodeHWAccel:     string(hwaccel.ModeAuto),
		ThumbWorkers:         2,
		BandwidthLimitBPS:    0,
		MaxConcurrentStreams: 0,
		HeartbeatInterval:    15 * time.Second,
		ShutdownTimeout:      5 * time.Second,
		TrustedProxies:       []string{"127.0.0.1/32"},
		Headless:             true,
		AuthMode:             "open",
		DynamicTTL:           1 * time.Hour,
		TransportMode:        "direct",
		TSNetStateDir:        paths.TSNetStateDir,
	}
}

// ValidateLoopbackAddr verifies that addr explicitly binds to a loopback IP (127.0.0.1 or ::1).
func ValidateLoopbackAddr(addr string) error {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return fmt.Errorf("config: invalid admin listen address %q: %w", addr, err)
	}
	if port == "" {
		return fmt.Errorf("config: admin listen address %q missing port", addr)
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("config: admin listen address %q must bind strictly to a loopback IP (127.0.0.1 or ::1)", addr)
	}
	return nil
}

// Validate checks required fields and normalizes paths.
func (c *Config) Validate() error {
	c.ListenAddr = strings.TrimSpace(c.ListenAddr)
	if c.ListenAddr == "" {
		return fmt.Errorf("config: listen address must not be empty")
	}
	c.AdminListenAddr = strings.TrimSpace(c.AdminListenAddr)
	if c.AdminListenAddr == "" {
		return fmt.Errorf("config: admin listen address must not be empty")
	}
	if err := ValidateLoopbackAddr(c.AdminListenAddr); err != nil {
		return err
	}
	c.Domain = strings.TrimSpace(c.Domain)
	if c.Domain == "" {
		return fmt.Errorf("config: domain must not be empty")
	}
	c.DBPath = strings.TrimSpace(c.DBPath)
	if c.DBPath == "" {
		return fmt.Errorf("config: db path must not be empty")
	}
	if c.ThumbWorkers <= 0 {
		c.ThumbWorkers = 2
	}
	parsedHWAccel, ok := hwaccel.ParseMode(c.TranscodeHWAccel)
	if !ok {
		return fmt.Errorf("config: transcode_hwaccel %q must be auto, cpu, nvenc, qsv, videotoolbox, or vaapi", c.TranscodeHWAccel)
	}
	c.TranscodeHWAccel = string(parsedHWAccel)
	if c.BandwidthLimitBPS < 0 {
		return fmt.Errorf("config: bandwidth limit must be >= 0")
	}
	if c.MaxConcurrentStreams < 0 {
		return fmt.Errorf("config: max concurrent streams must be >= 0")
	}
	if c.HeartbeatInterval <= 0 {
		c.HeartbeatInterval = 15 * time.Second
	}
	if c.ShutdownTimeout <= 0 {
		c.ShutdownTimeout = 5 * time.Second
	}
	c.AuthMode = strings.ToLower(strings.TrimSpace(c.AuthMode))
	if c.AuthMode == "" {
		c.AuthMode = "open"
	}
	if c.AuthMode != "open" && c.AuthMode != "static" && c.AuthMode != "dynamic" {
		return fmt.Errorf("config: auth mode %q must be open, static, or dynamic", c.AuthMode)
	}
	if c.DynamicTTL <= 0 {
		c.DynamicTTL = 1 * time.Hour
	}
	c.TransportMode = strings.ToLower(strings.TrimSpace(c.TransportMode))
	if c.TransportMode == "" {
		c.TransportMode = "direct"
	}
	if c.TransportMode != "direct" && c.TransportMode != "tsnet" {
		return fmt.Errorf("config: transport mode %q must be direct or tsnet", c.TransportMode)
	}
	if strings.TrimSpace(c.TSNetStateDir) == "" {
		c.TSNetStateDir = ".hostshare-tsnet"
	}
	if strings.TrimSpace(c.TSNetHostname) == "" {
		c.TSNetHostname = c.Domain
	}
	cleaned := make([]string, 0, len(c.ShareDirs))
	for _, dir := range c.ShareDirs {
		trimmed := strings.TrimSpace(dir)
		if trimmed == "" {
			continue
		}
		abs, err := filepath.Abs(trimmed)
		if err != nil {
			return fmt.Errorf("config: resolve share dir %q: %w", trimmed, err)
		}
		cleaned = append(cleaned, filepath.Clean(abs))
	}
	c.ShareDirs = cleaned
	return nil
}
