//go:build !windows || goora

package oracle

import (
	"OmniView/assets"
	"context"
	"database/sql"
	"database/sql/driver"
	"strings"
	"sync"
	"testing"
)

// ─────────────────────────
// A recording database/sql driver (no database needed)
// ─────────────────────────

type recordedCall struct {
	query string
	args  []driver.NamedValue
}

type recorder struct {
	mu    sync.Mutex
	calls []recordedCall
}

func (r *recorder) Connect(context.Context) (driver.Conn, error) { return &recConn{r}, nil }
func (r *recorder) Driver() driver.Driver                        { return nil }

type recConn struct{ r *recorder }

func (c *recConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (c *recConn) Close() error                        { return nil }
func (c *recConn) Begin() (driver.Tx, error)           { return nil, driver.ErrSkip }
func (c *recConn) ExecContext(_ context.Context, q string, a []driver.NamedValue) (driver.Result, error) {
	c.r.mu.Lock()
	defer c.r.mu.Unlock()
	c.r.calls = append(c.r.calls, recordedCall{q, a})
	return driver.RowsAffected(0), nil
}

func recordingAdapter(t *testing.T) (*OracleAdapter, *recorder) {
	t.Helper()
	rec := &recorder{}
	db := sql.OpenDB(rec)
	t.Cleanup(func() { _ = db.Close() })
	return &OracleAdapter{db: db}, rec
}

// What the go-ora adapter hands to the driver for the deploy scripts must be exactly
// what the shared Extract() produced (the ODPI adapter passes the same strings to
// dpiStmt_execute unchanged): no terminators added or stripped, no "/" separators
// leaking through, no bind arguments (so go-ora never has to interpret ":" in PL/SQL
// text; it only binds what is passed in args), and statement order preserved.
func TestDeployFileSendsExtractedStatementsUnchanged(t *testing.T) {
	for _, name := range []string{"Omni_Tracer.sql", "Permission_Checks.sql"} {
		t.Run(name, func(t *testing.T) {
			content, err := assets.GetSQLFile(name)
			if err != nil {
				t.Fatal(err)
			}
			seqs, types, specs, bodies, err := Extract(string(content))
			if err != nil {
				t.Fatal(err)
			}
			var want []string
			for _, group := range [][]string{seqs, types, specs, bodies} {
				want = append(want, group...)
			}

			oa, rec := recordingAdapter(t)
			if err := oa.DeployFile(context.Background(), string(content)); err != nil {
				t.Fatal(err)
			}
			if len(rec.calls) != len(want) || len(want) == 0 {
				t.Fatalf("driver got %d statements, want %d", len(rec.calls), len(want))
			}
			for i, w := range want {
				c := rec.calls[i]
				if c.query != w {
					t.Errorf("statement %d altered on the way to the driver", i)
				}
				if len(c.args) != 0 {
					t.Errorf("statement %d sent with %d bind arguments, want none", i, len(c.args))
				}
				for _, line := range strings.Split(c.query, "\n") {
					if strings.TrimSpace(line) == "/" {
						t.Errorf("statement %d contains a SQL*Plus '/' separator line", i)
					}
				}
				if strings.HasSuffix(strings.TrimSpace(c.query), "/") {
					t.Errorf("statement %d ends with '/'", i)
				}
				if strings.ContainsRune(c.query, '\r') {
					t.Errorf("statement %d contains CR (script has CRLF line endings; the '\\n/\\n' splitter would have missed separators)", i)
				}
				if len(c.query) > 30000 {
					t.Logf("statement %d is %d bytes", i, len(c.query))
				}
			}
			// Order: sequences, types, specs, bodies (a body must follow its spec).
			if name == "Omni_Tracer.sql" {
				first := func(s string) int {
					for i, c := range rec.calls {
						if strings.Contains(c.query, s) {
							return i
						}
					}
					return -1
				}
				if !(first("CREATE SEQUENCE") < first("CREATE OR REPLACE PACKAGE OMNI_TRACER_API AS") &&
					first("CREATE OR REPLACE PACKAGE OMNI_TRACER_API AS") < first("CREATE OR REPLACE PACKAGE BODY OMNI_TRACER_API")) {
					t.Fatal("deploy order is not sequence -> spec -> body")
				}
			}
		})
	}
}

// The initialise script and the permission-package drop go through ExecuteStatement
// verbatim: leading block comment, BEGIN...END; with its trailing semicolon, and no args.
func TestExecuteStatementSendsTextVerbatim(t *testing.T) {
	ins, err := assets.GetInsFile("Omni_Initialize.ins")
	if err != nil {
		t.Fatal(err)
	}
	texts := []string{
		string(ins),
		`BEGIN
		EXECUTE IMMEDIATE 'DROP PACKAGE TXEVENTQ_PERMISSION_CHECK_API';
	EXCEPTION
		WHEN OTHERS THEN
			IF SQLCODE != -4043 THEN
				RAISE;
			END IF;
	END;`,
		"DECLARE x VARCHAR2(10) := ':not_a_bind'; BEGIN x := 'it''s -- not a comment /* nor this */'; END;",
		"BEGIN NULL; END;\n",
	}
	oa, rec := recordingAdapter(t)
	for _, q := range texts {
		if err := oa.ExecuteStatement(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
	for i, q := range texts {
		if rec.calls[i].query != q || len(rec.calls[i].args) != 0 {
			t.Errorf("text %d changed or got bind args", i)
		}
	}
}

// Both deploy assets must use LF line endings: the splitter looks for "\n/\n".
func TestDeployAssetsUseLFLineEndings(t *testing.T) {
	for _, name := range []string{"Omni_Tracer.sql", "Permission_Checks.sql"} {
		b, err := assets.GetSQLFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "\r") {
			t.Errorf("%s contains CR characters", name)
		}
	}
}
