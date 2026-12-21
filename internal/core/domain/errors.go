package domain

import "errors"

// ==========================================
// Sentinel Errors
// ==========================================

var (
	// Subscriber errors
	ErrSubscriberNotFound         = errors.New("subscriber not found")
	ErrMultipleSubscribers        = errors.New("multiple subscribers found")
	ErrInvalidSubscriberName      = errors.New("invalid subscriber name")
	ErrSubscriberNotActive        = errors.New("subscriber is not active")
	ErrInvalidBatchSize           = errors.New("invalid batch size")
	ErrInvalidWaitTime            = errors.New("invalid wait time")
	ErrInvalidFunnyName           = errors.New("invalid funny name")
	ErrNoAvailableNames           = errors.New("no available funny names")
	ErrFunnyNameTooLong           = errors.New("funny name exceeds maximum length")
	ErrFunnyNameTooShort          = errors.New("funny name too short")
	ErrNilSubscriber              = errors.New("subscriber cannot be nil")
	ErrTracerNotInitialized       = errors.New("tracer service not initialized")
	ErrProcedureGeneration        = errors.New("procedure generation failed")
	ErrProcedureNotFound          = errors.New("procedure not found")
	ErrInvalidProcedureName       = errors.New("invalid procedure name")
	ErrProcedureOwnershipConflict = errors.New("procedure is owned by another subscriber")

	// Queue message errors
	ErrInvalidMessageID = errors.New("invalid message ID")
	ErrInvalidLogLevel  = errors.New("invalid log level")
	ErrInvalidPayload   = errors.New("payload cannot be empty")
	ErrInvalidTimestamp = errors.New("invalid timestamp")

	// Database settings errors
	ErrEmptyDatabaseID            = errors.New("database ID cannot be empty")
	ErrKeyCollision               = errors.New("key collision")
	ErrEmptyDatabase              = errors.New("database name cannot be empty")
	ErrEmptyHost                  = errors.New("host cannot be empty")
	ErrInvalidPort                = errors.New("invalid port number")
	ErrEmptyUsername              = errors.New("username cannot be empty")
	ErrEmptyPassword              = errors.New("password cannot be empty")
	ErrInvalidConnection          = errors.New("invalid connection string")
	ErrHostUnreachable            = errors.New("host is unreachable")
	ErrDefaultSettingsNotFound    = errors.New("default database settings not found")
	ErrDatabaseSettingsNotFound   = errors.New("database settings not found")
	ErrNilRepository              = errors.New("repository cannot be nil")
	ErrNilConfig                  = errors.New("config repository cannot be nil")
	ErrNilDatabase                = errors.New("database repository cannot be nil")
	ErrPackageNotFound            = errors.New("package source not found")
	ErrSectionNotFound            = errors.New("section markers not found")
	ErrSectionEmpty               = errors.New("section is empty")
	ErrPackageEndMarkerNotFound   = errors.New("package end marker not found")
	ErrProcedureEndMarkerNotFound = errors.New("procedure end marker not found")

	// Oracle adapter errors
	ErrDatabaseNotConnected  = errors.New("database connection is not established")
	ErrUnsupportedParameter  = errors.New("unsupported parameter type")
	ErrDequeueResultMismatch = errors.New("dequeue result mismatch")

	// Permission errors
	ErrPermissionDenied      = errors.New("permission denied")
	ErrMissingPermissions    = errors.New("missing required permissions")
	ErrPermissionCheckFailed = errors.New("permission check failed")

	// Updater errors
	ErrNoMatchingReleaseAsset = errors.New("no matching release asset")
	ErrNoUpdateInfo           = errors.New("no update info provided")
	ErrUnsafeArchivePath      = errors.New("unsafe archive path")

	// ErrUpdateLocationNotWritable: the running binary sits somewhere an update cannot
	// be written (read-only volume, translocated app, no write permission).
	ErrUpdateLocationNotWritable = errors.New("install location is not updatable")
	// ErrUpdateBinaryMissing: the release archive has no entry for the program binary.
	ErrUpdateBinaryMissing = errors.New("release archive has no omniview binary")
	// ErrUpdateVerificationFailed: the downloaded binary failed its pre-swap check.
	ErrUpdateVerificationFailed = errors.New("downloaded binary failed verification")

	// Webhook config errors
	ErrWebhookConfigNotFound = errors.New("webhook config not found")

	// Internal/Adapter sentinel errors
	ErrEarlyAbort          = errors.New("early return: encrypted credential found")
	ErrBoltAdapterNotReady = errors.New("bolt adapter not initialised")
	ErrBoltBucketNotFound  = errors.New("bolt bucket not found")
	ErrTraceCursorExpired  = errors.New("trace cursor expired or unknown")

	// MCP Tool Error Codes
	ErrCodeInvalidInput          = errors.New("invalid_input")
	ErrCodeNotFound              = errors.New("not_found")
	ErrCodeAlreadyExists         = errors.New("already_exists")
	ErrCodeInternalError         = errors.New("internal_error")
	ErrCodeDBUnreachable         = errors.New("db_unreachable")
	ErrCodePermissionCheckFailed = errors.New("permission_check_failed")
	ErrCodeTracerDeployFailed    = errors.New("tracer_deploy_failed")
	ErrCodeCursorExpired         = errors.New("cursor_expired")
)
