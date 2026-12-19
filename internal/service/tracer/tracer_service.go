package tracer

import (
	"OmniView/assets"
	"OmniView/internal/adapter/logger"
	"OmniView/internal/core/domain"
	"OmniView/internal/core/ports"
	"OmniView/internal/service/webhook"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

const (
	// Webhook worker pool settings
	webhookWorkers   = 4
	webhookQueueSize = 100
)

// webhookDispatcher handles bounded webhook delivery
type webhookDispatcher struct {
	service  *webhook.WebhookService
	queue    chan webhookJob
	wg       sync.WaitGroup
	stopped  bool
	mu       sync.RWMutex
	stopOnce sync.Once
}

// webhookJob represents a single webhook delivery task
type webhookJob struct {
	payload []byte
	url     string
	meta    webhook.WebhookMetadata
}

// newWebhookDispatcher creates and starts a new webhookDispatcher with a worker pool
func newWebhookDispatcher() *webhookDispatcher {
	d := &webhookDispatcher{
		service: webhook.NewWebhookService(),
		queue:   make(chan webhookJob, webhookQueueSize),
	}
	// Start worker pool
	for i := 0; i < webhookWorkers; i++ {
		d.wg.Add(1)
		go d.worker()
	}
	return d
}

// worker processes webhook jobs from the queue
func (d *webhookDispatcher) worker() {
	defer d.wg.Done()
	for job := range d.queue {
		if err := d.service.SendToWebhook(job.payload, job.url, job.meta); err != nil {
			logger.Error("webhook send failed", "error", err)
		}
	}
}

// Enqueue adds a webhook job to the dispatcher's queue if not stopped
func (d *webhookDispatcher) Enqueue(payload []byte, url string, meta webhook.WebhookMetadata) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.stopped {
		logger.Warn("webhook dispatcher stopped, dropping message",
			"url", url,
			"logLevel", meta.LogLevel,
			"timestamp", meta.Timestamp,
			"queue_len", len(d.queue),
			"queue_cap", cap(d.queue),
			"dispatcherStopped", d.stopped)
		return
	}

	select {
	case d.queue <- webhookJob{payload: payload, url: url, meta: meta}:
		// Job queued successfully
	default:
		// Queue full - drop the message
		logger.Warn("webhook queue full, dropping message",
			"url", url,
			"logLevel", meta.LogLevel,
			"timestamp", meta.Timestamp,
			"queue_len", len(d.queue),
			"queue_cap", cap(d.queue))
	}
}

// Stop signals the dispatcher to stop accepting new jobs and waits for in-flight deliveries to complete
func (d *webhookDispatcher) Stop() {
	d.stopOnce.Do(func() {
		d.mu.Lock()
		d.stopped = true
		close(d.queue)
		d.mu.Unlock()
		d.wg.Wait()
	})
}

// Global webhook dispatcher (initialized on first use)
var globalWebhookDispatcher *webhookDispatcher
var dispatcherOnce sync.Once

func getWebhookDispatcher() *webhookDispatcher {
	dispatcherOnce.Do(func() {
		globalWebhookDispatcher = newWebhookDispatcher()
	})
	return globalWebhookDispatcher
}

// StopWebhookDispatcher flushes any queued webhook deliveries and stops the global dispatcher if it was initialized.
func StopWebhookDispatcher() {
	if globalWebhookDispatcher != nil {
		globalWebhookDispatcher.Stop()
	}
}

// StopAll is deprecated. Use StopConnectionListener on TracerService and stop the
// global webhook dispatcher separately via StopWebhookDispatcher.
func StopAll(tracerService *TracerService) {
	if tracerService != nil {
		tracerService.StopConnectionListener()
	}
}

// Service: Manages package deployments
// Injects a DatabaseRepository and ConfigRepository to interact with the database.
// traceAppender is an optional sink for every dequeued message; when non-nil,
// TracerService publishes into it so non-UI consumers (MCP server, tests) share
// the same source of truth as the TUI.
type TracerService struct {
	db               ports.DatabaseRepository
	bolt             ports.ConfigRepository
	traceAppender    ports.TraceAppender
	processMu        sync.Mutex
	subscriberMu     sync.Mutex
	eventChannel     chan *domain.QueueMessage
	listenerCtx      context.Context
	listenerCancel   context.CancelFunc
	listenerWg       sync.WaitGroup
	activeSubscriber *domain.Subscriber
}

// TracerServiceOpts holds optional dependencies for NewTracerService.
type TracerServiceOpts struct {
	// TraceAppender is an optional sink for every dequeued message; when
	// non-nil, TracerService publishes into it so non-UI consumers (MCP
	// server, tests) share the same source of truth as the TUI.
	TraceAppender ports.TraceAppender
}

// Constructor: NewTracerService Constructor for TracerService. opts.TraceAppender
// is optional (zero value is fine) — see the TracerService doc comment.
func NewTracerService(
	db ports.DatabaseRepository,
	bolt ports.ConfigRepository,
	eventChannel chan *domain.QueueMessage,
	opts TracerServiceOpts,
) (*TracerService, error) {
	if db == nil {
		return nil, fmt.Errorf("NewTracerService: %w", domain.ErrNilRepository)
	}
	if bolt == nil {
		return nil, fmt.Errorf("NewTracerService: %w", domain.ErrNilConfig)
	}

	return &TracerService{
		db:            db,
		bolt:          bolt,
		eventChannel:  eventChannel,
		traceAppender: opts.TraceAppender,
	}, nil
}

// StopConnectionListener stops the current connection-scoped listener and clears
// any queued connection events that raced with cancellation.
func (ts *TracerService) StopConnectionListener() {
	ts.CancelConnectionListener()
}

// CancelConnectionListener stops the current connection-scoped listener and waits for its goroutines to exit.
// If a subscriber is active, it is unregistered from Oracle AQ with a 5-second timeout.
// Unregistration errors are logged but never block shutdown.
func (ts *TracerService) CancelConnectionListener() {
	if ts == nil {
		return
	}
	if ts.listenerCancel != nil {
		ts.listenerCancel()
		ts.listenerWg.Wait()
		ts.listenerCancel = nil
		ts.listenerCtx = nil
	}
	ts.drainEventChannel()

	ts.subscriberMu.Lock()
	var sub *domain.Subscriber
	if ts.activeSubscriber != nil {
		copy := *ts.activeSubscriber
		sub = &copy
		ts.activeSubscriber = nil
	}
	ts.subscriberMu.Unlock()

	if ts.db != nil && sub != nil {
		unregCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := ts.db.UnregisterSubscriber(unregCtx, *sub); err != nil {
			logger.Warn("failed to unregister subscriber from Oracle AQ", "consumer", sub.ConsumerName(), "error", err)
		}
	}
}

// StartEventListener starts goroutines that listen for new tracer messages for the given subscriber and processes them
func (ts *TracerService) StartEventListener(ctx context.Context, subscriber *domain.Subscriber, schema string) error {
	if subscriber == nil {
		return fmt.Errorf("subscriber cannot be nil")
	}
	ts.StopConnectionListener()

	ts.subscriberMu.Lock()
	ts.activeSubscriber = new(domain.Subscriber)
	*ts.activeSubscriber = *subscriber
	ts.subscriberMu.Unlock()

	// Create a cancellable context for event listeners
	ts.listenerCtx, ts.listenerCancel = context.WithCancel(ctx)

	// Initial processing to handle any existing messages
	// any remaining messages for the subscriber that was sent before starting the listener will be processed here
	ts.listenerWg.Add(1)
	listenerCtx := ts.listenerCtx
	go func() {
		defer ts.listenerWg.Done()
		if err := ts.processBatch(listenerCtx, subscriber); err != nil && listenerCtx.Err() == nil {
			logger.Error("initial batch processing failed", "subscriber", subscriber.Name(), "error", err)
		}
	}()

	// Start the goroutine to listen for notifications
	ts.listenerWg.Add(1)
	go ts.blockingConsumerLoop(ts.listenerCtx, subscriber)

	return nil
}

func (ts *TracerService) drainEventChannel() {
	if ts == nil || ts.eventChannel == nil {
		return
	}
	for {
		select {
		case <-ts.eventChannel:
		default:
			return
		}
	}
}

// blockingConsumerLoop continuously waits for new messages for the subscriber and processes them until the context is cancelled
func (ts *TracerService) blockingConsumerLoop(ctx context.Context, subscriber *domain.Subscriber) {
	defer ts.listenerWg.Done()

	const errorDelay = 5 * time.Second
	for {
		// Check if context is cancelled before blocking
		select {
		case <-ctx.Done():
			logger.Info("event listener stopping", "subscriber", subscriber.Name())
			return
		default:
			// Continue to blocking wait
		}

		// Blocking wait — Oracle holds this call until messages arrive or wait time expires
		err := ts.processBatch(ctx, subscriber)
		if err != nil {
			if ctx.Err() != nil {
				// Shutdown interrupted the dequeue wait; not a failure.
				logger.Info("event listener stopping", "subscriber", subscriber.Name())
				return
			}
			logger.Error("batch processing failed", "subscriber", subscriber.Name(), "error", err)
			select {
			case <-time.After(errorDelay):
				continue
			case <-ctx.Done():
				return
			}
		}
	}
}

// processBatch processes a batch of tracer data for the given subscriber ID
func (ts *TracerService) processBatch(ctx context.Context, subscriber *domain.Subscriber) error {
	if subscriber == nil {
		return fmt.Errorf("subscriber cannot be nil")
	}

	// Use a closure to ensure the lock is released properly
	err := func() error {
		// Lock for processing to maintain dequeue+delivery atomicity
		ts.processMu.Lock()
		defer ts.processMu.Unlock()

		messages, msgIDs, count, err := ts.db.BulkDequeueTracerMessages(ctx, *subscriber)
		if err != nil {
			return err
		}

		if count == 0 {
			return nil
		}

		if len(messages) < count || len(msgIDs) < count {
			return fmt.Errorf("bulk dequeue invariant violated: count=%d messages=%d msgIDs=%d", count, len(messages), len(msgIDs))
		}

		for i := 0; i < count; i++ {
			msg := &domain.QueueMessage{}
			if err := json.Unmarshal([]byte(messages[i]), msg); err != nil {
				logger.Error("failed to unmarshal message", "msgID", msgIDs[i], "error", err)
				continue
			}
			// Deliver while holding lock to preserve ordering
			if !ts.handleTracerMessage(ctx, msg) {
				return ctx.Err()
			}
		}
		return nil
	}()

	return err
}

// handleTracerMessage processes a single tracer message and dispatches to UI and webhooks
func (ts *TracerService) handleTracerMessage(ctx context.Context, msg *domain.QueueMessage) bool {
	// Publish to the shared trace appender first so non-UI consumers (MCP
	// server, tests) observe every dequeued message even if the TUI channel
	// is full or closed. Best-effort: an append error must never break the
	// TUI feed.
	if ts.traceAppender != nil {
		if err := ts.traceAppender.Append(ctx, msg); err != nil {
			logger.Warn("trace appender append failed", "msgID", msg.MessageID(), "error", err)
		}
	}

	// Always send to TUI if channel is available.
	// Non-blocking: processMu is held by the caller (processBatch), so we must not
	// block here — a full channel would stall the lock until the UI consumer catches up.
	// The buffered channel absorbs normal bursts; drops only occur when the consumer
	// is not yet running (e.g., during the welcome animation) and the buffer is full.
	if ts.eventChannel != nil {
		select {
		case ts.eventChannel <- msg:
		case <-ctx.Done():
			return false
		default:
			logger.Warn("event channel full, dropping message")
		}
	} else {
		logger.Info("event channel unavailable, emitting via structured logger", "msg", msg.Format())
	}

	if !msg.SendToWebhook() {
		return true
	}

	// Dispatch to webhook if configured
	webhookConfig, err := ts.bolt.GetWebhookConfig()
	if err != nil || webhookConfig == nil || webhookConfig.URL == "" {
		return true
	}

	payload, err := json.Marshal(msg)
	if err != nil {
		logger.Error("failed to marshal message for webhook", "error", err)
		return true
	}

	meta := webhook.WebhookMetadata{
		LogLevel:  string(msg.LogLevel()),
		Timestamp: msg.Timestamp().Format(time.RFC3339),
	}
	getWebhookDispatcher().Enqueue(payload, webhookConfig.URL, meta)
	return true
}

// DeployAndCheck ensures the necessary tracer package is deployed and initialized
func (ts *TracerService) DeployAndCheck(ctx context.Context) error {
	newHash, err := deployTracerPackage(ctx, ts)
	if err != nil {
		return fmt.Errorf("failed to deploy tracer package: %w", err)
	}
	// Package existence does not prove queue readiness after an interrupted startup.
	if err := initializeTracerPackage(ctx, ts); err != nil {
		return fmt.Errorf("failed to initialize tracer package: %w", err)
	}
	if newHash != "" {
		if err := ts.bolt.SetTracerPackageVersion(newHash); err != nil {
			logger.Warn("failed to store updated package hash", "currentHash", newHash, "error", err)
		}
	}

	return nil
}

// deployTracerPackage deploys the Omni tracer package and returns a new hash to
// persist after initialization, or an empty string when deployment is unchanged.
//
// If the package specification/body are valid and the content hash matches,
// DeployFile is skipped to avoid redundant database deployments (startup overhead
// savings). If the hash differs or no prior hash exists, DeployFile is called
// unconditionally to ensure embedded package updates reach existing databases
// (guaranteed-update trade-off: every content change takes effect on next restart,
// even if it means an extra database round-trip on startup).
func deployTracerPackage(ctx context.Context, ts *TracerService) (string, error) {
	exists, err := ts.db.PackageExists(ctx, "OMNI_TRACER_API")
	if err != nil {
		return "", fmt.Errorf("failed to check package existence: %w", err)
	}

	omniTracerSQLPackage, err := assets.GetSQLFile("Omni_Tracer.sql")
	if err != nil {
		return "", fmt.Errorf("failed to read Omni tracer package file: %w", err)
	}

	currentHash := fmt.Sprintf("%x", sha256.Sum256(omniTracerSQLPackage))

	storedHash, err := ts.bolt.GetTracerPackageVersion()
	if err != nil {
		return "", fmt.Errorf("failed to read stored package version: %w", err)
	}

	if exists && storedHash == currentHash {
		logger.Debug("Omni_Tracer.sql content unchanged", "hash", currentHash[:16])
		return "", nil
	}

	if err := ts.db.DeployFile(ctx, string(omniTracerSQLPackage)); err != nil {
		return "", fmt.Errorf("failed to deploy Omni tracer package: %w", err)
	}
	return currentHash, nil
}

// InitializeTracerPackage initializes the Omni tracer package in the database
func initializeTracerPackage(ctx context.Context, ts *TracerService) error {
	omniInitInsFile, err := assets.GetInsFile("Omni_Initialize.ins")
	if err != nil {
		return fmt.Errorf("failed to read Omni initialize file: %w", err)
	}

	if err := ts.db.ExecuteStatement(ctx, string(omniInitInsFile)); err != nil {
		return fmt.Errorf("failed to deploy Omni initialize file: %w", err)
	}

	return nil
}
