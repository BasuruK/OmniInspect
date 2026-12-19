//go:build !windows || goora

package oracle

import (
	"OmniView/internal/core/domain"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	go_ora "github.com/sijms/go-ora/v3"
	"github.com/sijms/go-ora/v3/configurations"
	"github.com/sijms/go-ora/v3/network"
)

// ==========================================
// Pure-Go Oracle adapter (go-ora)
// ==========================================
//
// Used on macOS and Linux, and on Windows when built with `-tags goora`.
// No cgo, no ODPI-C, no Oracle Instant Client. See doc.go for the selection rule.

const (
	// maxOpenConns lets housekeeping calls (queue depth, unregister) run while a
	// dequeue is parked in its wait. The ODPI adapter shares one session, so
	// there those calls queue up behind the wait.
	maxOpenConns = 4
	maxIdleConns = 2

	connectTimeout = 60 * time.Second
	pingTimeout    = 60 * time.Second

	// TCP keepalive: ODPI's (ENABLE=BROKEN) only turned SO_KEEPALIVE on and left
	// the timers to the OS (macOS/Linux default: first probe after 2 hours).
	// go-ora has no such switch, so the dialer below sets it explicitly with
	// short timers; a silently dead peer is noticed in about 90 s instead of 2 h+.
	keepAliveIdle     = 30 * time.Second
	keepAliveInterval = 15 * time.Second
	keepAliveCount    = 4
)

// OracleAdapter implements ports.DatabaseRepository on top of database/sql + go-ora.
type OracleAdapter struct {
	db     *sql.DB
	config domain.DatabaseSettings
	dialer configurations.DialerContext // overridable in tests
}

// NewOracleAdapter creates a new OracleAdapter and injects configuration.
func NewOracleAdapter(cfg *domain.DatabaseSettings) *OracleAdapter {
	if cfg == nil {
		return nil
	}
	return &OracleAdapter{config: *cfg, dialer: keepAliveDialer()}
}

// keepAliveDialer is handed to go-ora so TCP keepalive behaviour is explicit.
func keepAliveDialer() *net.Dialer {
	return &net.Dialer{
		Timeout: connectTimeout,
		KeepAliveConfig: net.KeepAliveConfig{
			Enable:   true,
			Idle:     keepAliveIdle,
			Interval: keepAliveInterval,
			Count:    keepAliveCount,
		},
	}
}

// connectionURL builds the go-ora connection URL. go-ora's own builder escapes
// user, password and service name, so special characters in a password survive.
func connectionURL(cfg domain.DatabaseSettings) string {
	return go_ora.BuildUrl(cfg.Host(), cfg.Port().Int(), cfg.Database(), cfg.Username(), cfg.Password(), nil)
}

// Connect opens the connection pool and verifies it with a ping.
func (oa *OracleAdapter) Connect(ctx context.Context) error {
	connector := go_ora.NewConnector(connectionURL(oa.config))
	oraConnector, ok := connector.(*go_ora.OracleConnector)
	if !ok {
		return fmt.Errorf("failed to create database connection: unexpected connector type %T", connector)
	}
	oraConnector.Dialer(oa.dialer)

	db := sql.OpenDB(oraConnector)
	db.SetMaxOpenConns(maxOpenConns)
	db.SetMaxIdleConns(maxIdleConns)

	pingCtx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		_ = db.Close()
		return fmt.Errorf("failed to create database connection: %w", err)
	}

	oa.db = db
	return nil
}

// Close releases the connection pool.
func (oa *OracleAdapter) Close(ctx context.Context) error {
	_ = ctx
	if oa.db == nil {
		return nil
	}
	err := oa.db.Close()
	oa.db = nil
	return err
}

// ─────────────────────────
// Queries and statements
// ─────────────────────────

// Fetch executes a SELECT query and returns the first column of every row as a string.
func (oa *OracleAdapter) Fetch(ctx context.Context, query string) ([]string, error) {
	return oa.FetchWithParams(ctx, query, nil)
}

// FetchWithParams executes a SELECT query with named parameters and returns the
// first column of every row as a string (see formatValue for the conversion rules).
func (oa *OracleAdapter) FetchWithParams(ctx context.Context, query string, params map[string]interface{}) ([]string, error) {
	if oa.db == nil {
		return nil, domain.ErrDatabaseNotConnected
	}
	args, err := namedArgs(params)
	if err != nil {
		return nil, err
	}

	rows, err := oa.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to execute statement: %w", err)
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("failed to fetch data: %w", err)
	}

	var results []string
	for rows.Next() {
		// Scan every column (the caller only wants the first) so wider SELECTs work.
		values := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range values {
			ptrs[i] = &values[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, fmt.Errorf("failed to fetch data: %w", err)
		}
		results = append(results, formatValue(values[0]))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to fetch data: %w", err)
	}
	return results, nil
}

// ExecuteStatement executes a statement without results. It is used to deploy the
// tracer and permission packages (CREATE OR REPLACE types/packages, queue
// initialisation) and to drop the permission package.
//
// The caller's cancellation and deadline are deliberately NOT applied, as with the
// ODPI adapter (which ignored ctx for every call): callers such as the MCP
// connect_database tool wrap the whole deploy in a 5 s deadline that ODPI never
// enforced, and aborting a deploy half way would leave the package spec and body
// out of step. Other calls (queries, register/unregister, dequeue, connect) do
// honour the context.
func (oa *OracleAdapter) ExecuteStatement(ctx context.Context, query string) error {
	return oa.ExecuteWithParams(context.WithoutCancel(ctx), query, nil)
}

// ExecuteWithParams executes a non-SELECT statement with named parameters.
func (oa *OracleAdapter) ExecuteWithParams(ctx context.Context, query string, params map[string]interface{}) error {
	if oa.db == nil {
		return domain.ErrDatabaseNotConnected
	}
	args, err := namedArgs(params)
	if err != nil {
		return err
	}
	if _, err := oa.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("failed to execute statement: %w", err)
	}
	return nil
}

// namedArgs converts the adapter's parameter map into named bind arguments.
// Like the ODPI adapter it accepts string, int and float64 only.
func namedArgs(params map[string]interface{}) ([]any, error) {
	args := make([]any, 0, len(params))
	for name, value := range params {
		switch value.(type) {
		case string, int, float64:
			args = append(args, sql.Named(name, value))
		default:
			return nil, fmt.Errorf("%w for %s", domain.ErrUnsupportedParameter, name)
		}
	}
	return args, nil
}

// isNoMessages reports whether err is ORA-25228 (dequeue timeout / no messages).
func isNoMessages(err error) bool {
	var oraErr *network.OracleError
	return errors.As(err, &oraErr) && oraErr.ErrCode == 25228
}

// formatValue renders a fetched column value the way the ODPI adapter's
// FetchData did, because callers parse these strings (Atoi on COUNT(*), JSON on
// text columns):
//   - strings and bytes: as is
//   - integers: %d
//   - floats: %g
//   - NULL: "" (ODPI returned "" for NULL text; COUNT(*) is never NULL)
//
// Dates and timestamps were never rendered meaningfully by the ODPI adapter (it
// treated them as bytes); here they become RFC 3339 strings.
func formatValue(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case int:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	case float32:
		return fmt.Sprintf("%g", x)
	case float64:
		return fmt.Sprintf("%g", x)
	case time.Time:
		return x.Format(time.RFC3339Nano)
	default:
		return fmt.Sprint(x)
	}
}
