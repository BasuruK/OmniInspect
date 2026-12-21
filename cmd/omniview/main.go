package main

import (
	"OmniView/internal/adapter/logger"
	"OmniView/internal/adapter/security/credcipher"
	"OmniView/internal/adapter/storage/boltdb"
	"OmniView/internal/adapter/storage/oracle"
	"OmniView/internal/adapter/tracebuffer"
	"OmniView/internal/adapter/ui"
	"OmniView/internal/app"
	"OmniView/internal/core/domain"
	"OmniView/internal/core/ports"
	"OmniView/internal/service/tracer"
	updaterSvc "OmniView/internal/service/updater"
	"OmniView/internal/updater"
	"errors"
	"fmt"
	"os"
	"runtime"
)

func main() {
	omniApp := app.New()

	// "omniview --version" prints the build version and exits before anything else
	// runs (no log file, no database). The updater runs the downloaded binary this
	// way to check it before swapping it in.
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Printf("omniview %s\n", omniApp.GetVersion())
		return
	}

	if err := run(omniApp); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func run(omniApp *app.App) error {
	// ==========================================
	// Phase 1: Application Initialization - Pre-TUI setup
	// ==========================================

	// ── Logger ───────────────────────────────
	closeLog, err := logger.Init("omniview.log")
	if err != nil {
		return fmt.Errorf("failed to initialise logger: %w", err)
	}
	defer closeLog()
	logger.Info("OmniInspect starting", "version", omniApp.GetVersion())

	updater.CleanupOldBinary()

	// Enable at-rest encryption for credentials persisted in BoltDB. The master key is stored in a 0600 file alongside the database and generated on first run.
	const boltDBPath = "omniview.bolt"
	const keyPath = "omniview.key"
	if _, err := os.Stat(boltDBPath); err == nil {
		if _, keyErr := os.Stat(keyPath); keyErr != nil {
			if errors.Is(keyErr, os.ErrNotExist) {
				// To provide zero-friction upgrades for existing customers, we only block startup if the database actively contains encrypted credentials that need
				// a missing key. If no credentials are encrypted yet (i.e. legacy plaintext), we let database initialization automatically generate a new key file.
				tempBA, err := boltdb.NewBoltAdapter(boltDBPath)
				if err != nil {
					return fmt.Errorf("could not open BoltDB at %q to scan for encrypted credentials (key file: %q): %w", boltDBPath, keyPath, err)
				}
				hasEncrypted, scanErr := tempBA.HasEncryptedCredentials()
				if scanErr != nil {
					return fmt.Errorf("BoltDB encrypted-credentials scan failed on file %q (key file: %q): %w", boltDBPath, keyPath, scanErr)
				}
				if hasEncrypted {
					return fmt.Errorf("credential key %q is missing while %q already exists and contains encrypted credentials; restore the original key file or remove %q and reconfigure, otherwise stored credentials cannot be decrypted", keyPath, boltDBPath, boltDBPath)
				}
			} else {
				return fmt.Errorf("failed to stat credential key %s: %w", keyPath, keyErr)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to stat BoltDB file %s: %w", boltDBPath, err)
	}

	credCipher, err := credcipher.New(credcipher.NewFileKeyProvider(keyPath))
	if err != nil {
		return fmt.Errorf("failed to initialise credential cipher: %w", err)
	}
	domain.SetCredentialCipher(credCipher)

	// Initialize BoltDB
	boltAdapter, err := boltdb.NewBoltAdapter(boltDBPath)
	if err != nil {
		return fmt.Errorf("failed to create BoltDB adapter: %w", err)
	}
	if err := boltAdapter.Initialize(); err != nil {
		return fmt.Errorf("failed to initialize BoltDB: %w", err)
	}
	defer boltAdapter.Close()

	// ==========================================
	// Phase 2: Initialize Services
	// ==========================================

	eventCh := make(chan *domain.QueueMessage, 100)
	updaterService := updaterSvc.NewUpdaterService(omniApp.GetVersion())

	// Shared trace buffer — single source of truth for both the TUI and any non-UI consumers (e.g. the MCP server). Capacity matches the bounded
	// requirement from the M1 epic spec. maxTraceBufferBytes mirrors the TUI's own maxRawBytes ceiling (see ui/main_screen.go) so a handful of oversized payloads can't exhaust memory even while under the count cap.
	const maxTraceBufferBytes = 100 * 1024 * 1024
	traceAppender := tracebuffer.New(10000, maxTraceBufferBytes)

	// ── Phase 3: Start TUI ───────────────────────

	dbSettingsRepo := boltdb.NewDatabaseSettingsRepository(boltAdapter)

	model, err := ui.NewModel(ui.ModelOpts{
		App:         omniApp,
		BoltAdapter: boltAdapter,
		DBFactory: func(settings *domain.DatabaseSettings) (ports.DatabaseRepository, error) {
			adapter := oracle.NewOracleAdapter(settings)
			if adapter == nil {
				return nil, fmt.Errorf("failed to create oracle adapter: nil settings")
			}
			return adapter, nil
		},
		DBSettingsRepo: dbSettingsRepo,
		EventChannel:   eventCh,
		UpdaterService: updaterService,
		TraceAppender:  traceAppender,
		MCPAddr:        mcpListenAddr,
	})
	if err != nil {
		return fmt.Errorf("failed to create UI model: %w", err)
	}

	const minRows = 36
	const minCols = 130
	if fi, err := os.Stdout.Stat(); err == nil && (fi.Mode()&os.ModeCharDevice) != 0 {
		term := os.Getenv("TERM")
		emit := runtime.GOOS == "windows" ||
			(term != "" && term != "dumb") ||
			os.Getenv("WT_SESSION") != ""
		if emit {
			fmt.Printf("\033[8;%d;%dt", minRows, minCols)
		}
	}

	p := ui.NewProgram(model)
	hooks := ui.BindMCPNotify(p)
	model.SetOnProgramReady(hooks.MarkReady)

	// Auto-start the MCP server after the program exists so clear/mode/connect/stopped hooks can Program.Send into the TUI.
	// Hooks buffer until Init/MarkReady, then replay — MCP can accept requests before the TUI mailbox is live.
	// HTTP (not stdio) — TUI owns stdin/stdout. Busy port → MCP disabled, TUI still runs.
	stopMCP, err := startMCPServer(omniApp, boltAdapter, traceAppender, dbSettingsRepo, MCPCallbacks{
		OnTracesCleared:        hooks.OnTracesCleared,
		OnBroadcastModeChanged: hooks.OnBroadcastModeChanged,
		OnDatabaseConnected:    hooks.OnDatabaseConnected,
		OnStopped:              hooks.OnStopped,
	})
	if stopMCP != nil {
		defer stopMCP()
		model.SetMCPActive(true)
	}
	if err != nil {
		logger.Warn("MCP server disabled", "error", err)
	}
	if _, err := p.Run(); err != nil {
		tracer.StopWebhookDispatcher()
		return fmt.Errorf("TUI error: %w", err)
	}

	tracer.StopWebhookDispatcher()
	return nil
}
