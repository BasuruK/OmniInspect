// Package oracle contains the Oracle implementation of ports.DatabaseRepository.
//
// Two adapters live here. They expose the same type names (OracleAdapter,
// NewOracleAdapter) and are chosen at build time with build constraints, so
// no caller (cmd/omniview, the MCP server, the tests) knows which one it got:
//
//	oracle_adapter.go, dequeue_odpi.go, dequeue_ops.c   ODPI-C (cgo)   windows && !goora
//	oracle_adapter_goora.go, dequeue_goora.go           go-ora (pure Go) !windows || goora
//	oracle_common.go, queue.go, subscriptions.go, sql_parse.go          both
//
// A plain Windows build gets ODPI-C exactly as before. Every other platform
// (macOS, Linux) gets the pure-Go adapter and builds with CGO_ENABLED=0.
//
// Moving Windows to pure Go later is one explicit change: build it with
// `-tags goora` (the only edit is in the Windows build/release steps), or
// delete the three ODPI files. Nothing else in the tree depends on the choice.
package oracle
