package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/lancewilhelm/ai-ledger/internal/collector"
)

var version = "dev"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "init":
		runInit(os.Args[2:])
	case "setup":
		runSetup(os.Args[2:])
	case "sources":
		runSources(os.Args[2:])
	case "sync":
		runSync(os.Args[2:])
	case "daemon":
		runDaemon(os.Args[2:])
	case "status":
		runStatus(os.Args[2:])
	case "statusline":
		runStatusline(os.Args[2:])
	case "update":
		runUpdate(os.Args[2:])
	case "version":
		fmt.Println(version)
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Print(`ai-ledger-collector — incremental raw AI log collector

Usage:
  ai-ledger-collector init --server <url> --token <device-token> [--config <path>]
  ai-ledger-collector setup [--config <path>]
  ai-ledger-collector sources [list | enable <id>... | disable <id>...] [--config <path>]
  ai-ledger-collector sync [--config <path>] [--dry-run] [-v|--verbose]
  ai-ledger-collector daemon [--config <path>] [--interval 3m] [-v|--verbose]
  ai-ledger-collector status [--config <path>]
  ai-ledger-collector statusline [--install | --uninstall] [--config <path>]
  ai-ledger-collector update [--check] [--force] [--version <tag>] [--no-restart]
  ai-ledger-collector version
`)
}

func runInit(args []string) {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	cfgPath := fs.String("config", collector.DefaultConfigPath(), "config file path")
	serverURL := fs.String("server", "http://127.0.0.1:8484", "ai-ledger server URL")
	token := fs.String("token", "", "device bearer token from ai-ledger-server token create")
	_ = fs.Parse(args)

	if strings.TrimSpace(*token) == "" {
		fmt.Fprintln(os.Stderr, "error: --token is required")
		os.Exit(2)
	}
	// Keep an existing config's harness choices and paths; only replace the connection.
	cfg := loadConfigForEdit(*cfgPath)
	cfg.ServerURL = strings.TrimRight(strings.TrimSpace(*serverURL), "/")
	cfg.DeviceToken = strings.TrimSpace(*token)

	if err := collector.SaveConfig(*cfgPath, cfg); err != nil {
		fmt.Fprintf(os.Stderr, "save config: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Wrote collector config to %s\n", *cfgPath)
}

// loadConfigForEdit returns the config at path, or the defaults when no file exists yet.
func loadConfigForEdit(path string) collector.Config {
	cfg, err := collector.LoadConfig(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(os.Stderr, "load config %s: %v\n", path, err)
		os.Exit(1)
	}
	return cfg
}

func saveConfigOrExit(path string, cfg collector.Config) {
	if err := collector.SaveConfig(path, cfg); err != nil {
		fmt.Fprintf(os.Stderr, "save config: %v\n", err)
		os.Exit(1)
	}
}

func surveyOrExit(cfg collector.Config) []collector.HarnessStatus {
	statuses, err := collector.SurveyHarnesses(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "discover: %v\n", err)
		os.Exit(1)
	}
	return statuses
}

func printEnabledSummary(cfg collector.Config) {
	var on, off []string
	for _, h := range collector.Harnesses {
		if h.Enabled(cfg.Sources) {
			on = append(on, h.ID)
		} else {
			off = append(off, h.ID)
		}
	}
	fmt.Printf("Harvesting: %s\n", joinOrNone(on))
	fmt.Printf("Skipping:   %s\n", joinOrNone(off))
	fmt.Println("Running collectors pick this up on their next sync. Files already on the server stay archived.")
}

func joinOrNone(ids []string) string {
	if len(ids) == 0 {
		return "(none)"
	}
	return strings.Join(ids, ", ")
}

func runSetup(args []string) {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	cfgPath := fs.String("config", collector.DefaultConfigPath(), "config file path")
	_ = fs.Parse(args)

	cfg := loadConfigForEdit(*cfgPath)
	statuses := surveyOrExit(cfg)
	if !collector.RunHarnessSetup(os.Stdin, os.Stdout, &cfg.Sources, statuses) {
		return
	}
	saveConfigOrExit(*cfgPath, cfg)
	fmt.Printf("\nSaved %s\n", *cfgPath)
	printEnabledSummary(cfg)
	if cfg.ServerURL == "" || cfg.DeviceToken == "" {
		fmt.Println("No server connection is set yet. Run 'ai-ledger-collector init --server ... --token ...' next.")
	}
}

func runSources(args []string) {
	action := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("sources "+action, flag.ExitOnError)
	cfgPath := fs.String("config", collector.DefaultConfigPath(), "config file path")
	// Accept flags before, between, or after harness IDs.
	var ids []string
	for {
		_ = fs.Parse(args)
		if fs.NArg() == 0 {
			break
		}
		ids = append(ids, fs.Arg(0))
		args = fs.Args()[1:]
	}

	cfg := loadConfigForEdit(*cfgPath)
	switch action {
	case "list":
		statuses := surveyOrExit(cfg)
		enabled := make([]bool, len(statuses))
		for i, st := range statuses {
			enabled[i] = st.Enabled
		}
		collector.PrintHarnessTable(os.Stdout, statuses, enabled)
		fmt.Println("\nChange with 'ai-ledger-collector setup' or 'ai-ledger-collector sources enable|disable <id>...'.")
	case "enable", "disable":
		if len(ids) == 0 {
			fmt.Fprintf(os.Stderr, "usage: ai-ledger-collector sources %s <id>... (ids: %s, all)\n", action, strings.Join(collector.HarnessIDs(), ", "))
			os.Exit(2)
		}
		if err := collector.SetHarnesses(&cfg.Sources, ids, action == "enable"); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(2)
		}
		saveConfigOrExit(*cfgPath, cfg)
		printEnabledSummary(cfg)
	default:
		fmt.Fprintf(os.Stderr, "unknown sources action %q (use list, enable, or disable)\n", action)
		os.Exit(2)
	}
}

func loadConfigOrExit(path string) collector.Config {
	cfg, err := collector.LoadConfig(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load config %s: %v\nRun 'ai-ledger-collector init --server ... --token ...' first.\n", path, err)
		os.Exit(1)
	}
	if cfg.ServerURL == "" || cfg.DeviceToken == "" {
		fmt.Fprintln(os.Stderr, "error: server_url and device_token must be set in config")
		os.Exit(1)
	}
	return cfg
}

func runSync(args []string) {
	fs := flag.NewFlagSet("sync", flag.ExitOnError)
	cfgPath := fs.String("config", collector.DefaultConfigPath(), "config file path")
	dryRun := fs.Bool("dry-run", false, "discover and report without uploading")
	verbose := fs.Bool("verbose", false, "log each file as it syncs")
	verboseShort := fs.Bool("v", false, "shorthand for --verbose")
	_ = fs.Parse(args)

	cfg := loadConfigOrExit(*cfgPath)
	st, err := collector.LoadState(cfg.StatePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load state: %v\n", err)
		os.Exit(1)
	}
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	syncer := collector.NewSyncer(cfg, st, logger, *dryRun)
	syncer.SetVerbose(*verbose || *verboseShort)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	start := time.Now()
	stats, err := syncer.SyncOnce(ctx)
	if err != nil {
		logger.Error("sync failed", "err", err)
		os.Exit(1)
	}
	logger.Info("sync complete",
		"discovered", stats.Discovered,
		"uploaded_files", stats.UploadedFiles,
		"uploaded_bytes", stats.UploadedBytes,
		"skipped", stats.Skipped,
		"errors", stats.Errors,
		"elapsed", time.Since(start).Round(time.Millisecond),
	)
	if stats.Errors > 0 {
		os.Exit(1)
	}
}

func runDaemon(args []string) {
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	cfgPath := fs.String("config", collector.DefaultConfigPath(), "config file path")
	interval := fs.Duration("interval", 3*time.Minute, "sync interval")
	verbose := fs.Bool("verbose", false, "log each file as it syncs")
	verboseShort := fs.Bool("v", false, "shorthand for --verbose")
	_ = fs.Parse(args)

	cfg := loadConfigOrExit(*cfgPath)
	st, err := collector.LoadState(cfg.StatePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load state: %v\n", err)
		os.Exit(1)
	}
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	syncer := collector.NewSyncer(cfg, st, logger, false)
	syncer.SetVerbose(*verbose || *verboseShort)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	runPass := func() {
		// Re-read the config each pass so 'setup' and 'sources' changes apply without a restart.
		if fresh, err := collector.LoadConfig(*cfgPath); err != nil {
			logger.Warn("reload config failed; keeping previous config", "err", err)
		} else if fresh.ServerURL != "" && fresh.DeviceToken != "" {
			syncer.SetConfig(fresh)
		}
		stats, err := syncer.SyncOnce(ctx)
		if err != nil {
			logger.Warn("sync pass failed", "err", err)
			return
		}
		if stats.UploadedFiles > 0 || stats.Errors > 0 {
			logger.Info("sync pass",
				"discovered", stats.Discovered,
				"uploaded_files", stats.UploadedFiles,
				"uploaded_bytes", stats.UploadedBytes,
				"errors", stats.Errors,
			)
		}
	}

	logger.Info("ai-ledger-collector daemon started", "server", cfg.ServerURL, "interval", interval.String())
	runPass()

	ticker := time.NewTicker(*interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			logger.Info("daemon stopped")
			return
		case <-ticker.C:
			runPass()
		}
	}
}

func runStatus(args []string) {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	cfgPath := fs.String("config", collector.DefaultConfigPath(), "config file path")
	_ = fs.Parse(args)

	cfg, err := collector.LoadConfig(*cfgPath)
	if err != nil {
		cfg = collector.DefaultConfig()
		fmt.Printf("No config at %s (showing auto-discovered defaults)\n\n", *cfgPath)
	} else {
		fmt.Printf("Config: %s\nServer: %s\nState:  %s\n\n", *cfgPath, cfg.ServerURL, cfg.StatePath)
	}

	files, err := collector.Discover(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "discover: %v\n", err)
		os.Exit(1)
	}
	st, _ := collector.LoadState(cfg.StatePath)

	counts := make(map[string]int)
	bytesBySource := make(map[string]int64)
	syncedBySource := make(map[string]int)
	var totalBytes int64
	for _, f := range files {
		counts[f.Source]++
		bytesBySource[f.Source] += f.Size
		totalBytes += f.Size
		if st != nil {
			if c, ok := st.Get(f.Source, f.RelPath); ok && c.Size == f.Size {
				syncedBySource[f.Source]++
			}
		}
	}

	fmt.Printf("Discovered %d files (%.2f MB total):\n", len(files), float64(totalBytes)/(1024*1024))
	for src, cnt := range counts {
		fmt.Printf("  %-14s %4d files  %8.2f MB  (%d up-to-date)\n", src, cnt, float64(bytesBySource[src])/(1024*1024), syncedBySource[src])
	}
	var skipped []string
	for _, h := range collector.Harnesses {
		if !h.Enabled(cfg.Sources) {
			skipped = append(skipped, h.ID)
		}
	}
	if len(skipped) > 0 {
		fmt.Printf("\nSkipping harnesses: %s (change with 'ai-ledger-collector setup')\n", strings.Join(skipped, ", "))
	}
}

func runStatusline(args []string) {
	fs := flag.NewFlagSet("statusline", flag.ExitOnError)
	cfgPath := fs.String("config", collector.DefaultConfigPath(), "config file path")
	install := fs.Bool("install", false, "install Claude Code statusLine hook in ~/.claude/settings.json")
	uninstall := fs.Bool("uninstall", false, "restore previous Claude Code statusLine in ~/.claude/settings.json")
	_ = fs.Parse(args)

	cfg, err := collector.LoadConfig(*cfgPath)
	if err != nil {
		cfg = collector.DefaultConfig()
	}
	if *install {
		path, err := collector.InstallClaudeStatusline(cfg, *cfgPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "install statusline hook: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Installed Claude Code statusLine hook in %s\n", path)
		fmt.Printf("Rate-limit readings will be appended to %s and synced automatically.\n", cfg.Sources.LimitsPath)
		return
	}
	if *uninstall {
		path, err := collector.UninstallClaudeStatusline(cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "uninstall statusline hook: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Restored previous statusLine in %s\n", path)
		return
	}
	os.Exit(collector.RunClaudeStatusline(cfg, os.Stdin, os.Stdout))
}

func runUpdate(args []string) {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	checkOnly := fs.Bool("check", false, "check whether a newer release is available without installing")
	force := fs.Bool("force", false, "reinstall even if already on the target version")
	targetVer := fs.String("version", "latest", "target release tag (default: latest)")
	repo := fs.String("repo", collector.DefaultReleaseRepo, "GitHub repository (owner/repo)")
	noRestart := fs.Bool("no-restart", false, "skip restarting background service after updating")
	_ = fs.Parse(args)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	res, err := collector.SelfUpdate(ctx, collector.UpdateOptions{
		Repo:           *repo,
		CurrentVersion: version,
		TargetVersion:  *targetVer,
		CheckOnly:      *checkOnly,
		Force:          *force,
		NoRestart:      *noRestart,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "update failed: %v\n", err)
		os.Exit(1)
	}

	if res.AlreadyUpToDate {
		fmt.Printf("ai-ledger-collector is already up to date (%s).\n", res.CurrentVersion)
		return
	}
	if *checkOnly {
		fmt.Printf("Update available: %s -> %s\nRun 'ai-ledger-collector update' to install.\n", res.CurrentVersion, res.LatestVersion)
		return
	}

	fmt.Printf("Updated ai-ledger-collector: %s -> %s (%s)\n", res.CurrentVersion, res.LatestVersion, res.ExecutablePath)
	if res.ChecksumVerified {
		fmt.Println("Verified SHA-256 checksum against SHA256SUMS.txt")
	}
	if res.ServiceNote != "" {
		fmt.Println(res.ServiceNote)
	}
}
