//go:build !windows || goora

package oracle

// Live dequeue tests for the pure-Go adapter.
//
// They run only when a database is configured through the environment and skip
// cleanly otherwise (CI cannot reach the test database):
//
//	OMNI_GOORA_TEST_HOST, OMNI_GOORA_TEST_SERVICE, OMNI_GOORA_TEST_USER,
//	OMNI_GOORA_TEST_PASSWORD, optional OMNI_GOORA_TEST_PORT (default 1521),
//	optional OMNI_GOORA_TEST_LONG=1 to also run the 300 s (maximum wait) case.
//
// The database needs the OMNI_TRACER_API package to be installed already. The
// tests issue no DDL: they register their own uniquely named subscriber, send
// labelled events through OMNI_TRACER_API.Trace_Message, dequeue as that
// subscriber and unregister it again. Events go to every registered
// subscriber, so run them against a database you may send a few "GOORA-IT"
// events to.

import (
	"OmniView/internal/adapter/storage/boltdb"
	"OmniView/internal/core/domain"
	"OmniView/internal/service/tracer"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const itLabel = "GOORA-IT"

type itEnv struct {
	oa  *OracleAdapter
	ctx context.Context
}

func itAdapter(t *testing.T) *itEnv {
	t.Helper()
	user, pass := os.Getenv("OMNI_GOORA_TEST_USER"), os.Getenv("OMNI_GOORA_TEST_PASSWORD")
	host, service := os.Getenv("OMNI_GOORA_TEST_HOST"), os.Getenv("OMNI_GOORA_TEST_SERVICE")
	if user == "" || pass == "" || host == "" || service == "" {
		t.Skip("set OMNI_GOORA_TEST_{HOST,SERVICE,USER,PASSWORD} to run the live go-ora dequeue tests")
	}
	port := 1521
	if v := os.Getenv("OMNI_GOORA_TEST_PORT"); v != "" {
		var err error
		if port, err = strconv.Atoi(v); err != nil {
			t.Fatal("invalid OMNI_GOORA_TEST_PORT")
		}
	}
	p, err := domain.NewPort(port)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := domain.NewDatabaseSettings("goora-it", service, host, p, user, pass)
	if err != nil {
		t.Fatal("invalid test connection settings")
	}
	oa := NewOracleAdapter(settings)
	ctx := context.Background()
	if err := oa.Connect(ctx); err != nil {
		t.Fatalf("connect failed: %v", err)
	}
	t.Cleanup(func() { _ = oa.Close(ctx) })
	// The tests use the already-installed package and never deploy it.
	if ok, err := oa.PackageExists(ctx, "OMNI_TRACER_API"); err != nil || !ok {
		t.Skipf("OMNI_TRACER_API is not installed (valid) in the test schema (err=%v); these tests never deploy it", err)
	}
	return &itEnv{oa: oa, ctx: ctx}
}

// itSubscriber registers a uniquely named test subscriber and unregisters it on cleanup.
func (e *itEnv) itSubscriber(t *testing.T, batch, wait int) domain.Subscriber {
	t.Helper()
	bs, err := domain.NewBatchSize(batch)
	if err != nil {
		t.Fatal(err)
	}
	wt, err := domain.NewWaitTime(wait)
	if err != nil {
		t.Fatal(err)
	}
	name := "OMNI_GOORA_IT_" + strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", ""))[:16]
	sub, err := domain.NewSubscriber(name, bs, wt)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.oa.RegisterNewSubscriber(e.ctx, *sub); err != nil {
		t.Fatalf("register subscriber: %v", err)
	}
	t.Cleanup(func() {
		if err := e.oa.UnregisterSubscriber(context.Background(), *sub); err != nil {
			t.Errorf("unregister subscriber %s: %v", name, err)
		}
	})
	return *sub
}

func (e *itEnv) sendErr(text string) error {
	return e.oa.ExecuteWithParams(e.ctx, "BEGIN OMNI_TRACER_API.Trace_Message(:m, :l); END;",
		map[string]interface{}{"m": text, "l": "INFO"})
}

func (e *itEnv) send(t *testing.T, text string) {
	t.Helper()
	if err := e.sendErr(text); err != nil {
		t.Fatalf("send event: %v", err)
	}
}

// bigPattern is the deterministic payload that sendBig builds inside the database:
// "BIG:" followed by the cycle 0-9a-z, n characters in total.
func bigPattern(n int) string {
	const cycle = "0123456789abcdefghijklmnopqrstuvwxyz"
	var b strings.Builder
	b.WriteString("BIG:")
	for i := 0; i < n-4; i++ {
		b.WriteByte(cycle[i%len(cycle)])
	}
	return b.String()
}

// sendBig sends an n character event built server-side in a temporary CLOB
// (a >32 KB string cannot be bound from the client as a CLOB through go-ora).
func (e *itEnv) sendBig(t *testing.T, n int) {
	t.Helper()
	const chunk = 36 * 800 // multiple of the 36 char cycle so the phase carries across chunks
	const block = `DECLARE
  c    CLOB;
  cyc  VARCHAR2(36) := '0123456789abcdefghijklmnopqrstuvwxyz';
  left_ PLS_INTEGER := :n - 4;
  part VARCHAR2(32767);
BEGIN
  DBMS_LOB.CREATETEMPORARY(c, TRUE);
  DBMS_LOB.WRITEAPPEND(c, 4, 'BIG:');
  WHILE left_ > 0 LOOP
    part := SUBSTR(RPAD('x', LEAST(left_, :chunk) + 1, cyc), 2);
    DBMS_LOB.WRITEAPPEND(c, LENGTH(part), part);
    left_ := left_ - LENGTH(part);
  END LOOP;
  OMNI_TRACER_API.Trace_Message(c, 'INFO');
  DBMS_LOB.FREETEMPORARY(c);
END;`
	if err := e.oa.ExecuteWithParams(e.ctx, block, map[string]interface{}{"n": n, "chunk": chunk}); err != nil {
		t.Fatalf("send big event: %v", err)
	}
}

type tracerJSON struct {
	MessageID string `json:"MESSAGE_ID"`
	Payload   string `json:"PAYLOAD"`
	LogLevel  string `json:"LOG_LEVEL"`
}

func parseTracer(t *testing.T, raw string) tracerJSON {
	t.Helper()
	var m tracerJSON
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("dequeued payload is not valid JSON (len %d): %v", len(raw), err)
	}
	return m
}

func (e *itEnv) drain(t *testing.T, sub domain.Subscriber) int {
	t.Helper()
	total := 0
	for {
		msgs, _, n, err := e.oa.BulkDequeueTracerMessages(e.ctx, sub)
		if err != nil {
			t.Fatalf("drain: %v", err)
		}
		if n == 0 {
			return total
		}
		total += len(msgs)
	}
}

// ─────────────────────────
// Tests
// ─────────────────────────

func TestDequeueGoOra_Empty(t *testing.T) {
	e := itAdapter(t)
	sub := e.itSubscriber(t, 10, 1)
	start := time.Now()
	msgs, ids, n, err := e.oa.BulkDequeueTracerMessages(e.ctx, sub)
	elapsed := time.Since(start)
	if err != nil || n != 0 || len(msgs) != 0 || len(ids) != 0 {
		t.Fatalf("empty dequeue = %d msgs, %d ids, n=%d, err=%v", len(msgs), len(ids), n, err)
	}
	if elapsed < 900*time.Millisecond || elapsed > 4*time.Second {
		t.Fatalf("1 s wait took %s", elapsed)
	}
}

// The app always creates subscribers with domain.DefaultBatchSize / DefaultWaitTime
// (NewRandomSubscriber), i.e. a 5 s wait on an empty queue.
func TestDequeueGoOra_AppWaitValue(t *testing.T) {
	e := itAdapter(t)
	bs, wt := domain.DefaultBatchSize.Int(), domain.DefaultWaitTime.Int()
	sub := e.itSubscriber(t, bs, wt)

	start := time.Now()
	_, _, n, err := e.oa.BulkDequeueTracerMessages(e.ctx, sub)
	elapsed := time.Since(start)
	if err != nil || n != 0 {
		t.Fatalf("empty dequeue with the app's wait: n=%d err=%v", n, err)
	}
	if want := time.Duration(wt) * time.Second; elapsed < want-300*time.Millisecond || elapsed > want+3*time.Second {
		t.Fatalf("app wait of %s took %s", want, elapsed)
	}

	// A message arriving during the wait wakes the dequeue early.
	sendDone := make(chan error, 1)
	go func() {
		time.Sleep(1500 * time.Millisecond)
		sendDone <- e.sendErr(itLabel + " wake-up")
	}()
	start = time.Now()
	msgs, _, n, err := e.oa.BulkDequeueTracerMessages(e.ctx, sub)
	elapsed = time.Since(start)
	if sendErr := <-sendDone; sendErr != nil {
		t.Fatalf("send event: %v", sendErr)
	}
	if err != nil || n != 1 {
		t.Fatalf("dequeue during wait: n=%d err=%v", n, err)
	}
	if elapsed > time.Duration(wt)*time.Second-time.Second {
		t.Fatalf("message sent after 1.5 s should end the %d s wait early, took %s", wt, elapsed)
	}
	if got := parseTracer(t, msgs[0]).Payload; got != itLabel+" wake-up" {
		t.Fatalf("payload = %q", got)
	}
}

// Opt-in: the largest wait the domain allows (300 s). Past the driver's 60 s connect
// timeout and any idle-connection timer a firewall may apply.
func TestDequeueGoOra_MaxWait(t *testing.T) {
	if os.Getenv("OMNI_GOORA_TEST_LONG") != "1" {
		t.Skip("set OMNI_GOORA_TEST_LONG=1 to run the 300 s wait")
	}
	e := itAdapter(t)
	sub := e.itSubscriber(t, 10, domain.MaxWaitTime.Int())
	start := time.Now()
	_, _, n, err := e.oa.BulkDequeueTracerMessages(e.ctx, sub)
	if err != nil || n != 0 {
		t.Fatalf("n=%d err=%v after %s", n, err, time.Since(start))
	}
	if time.Since(start) < 295*time.Second {
		t.Fatalf("returned after only %s", time.Since(start))
	}
	e.send(t, itLabel+" after max wait")
	if _, _, n, err = e.oa.BulkDequeueTracerMessages(e.ctx, sub); err != nil || n != 1 {
		t.Fatalf("connection unusable after the long wait: n=%d err=%v", n, err)
	}
}

func TestDequeueGoOra_PayloadsByteExact(t *testing.T) {
	e := itAdapter(t)
	sub := e.itSubscriber(t, 10, 3)

	const unicode = itLabel + " ü € 日本 ñ ß"
	e.send(t, itLabel+" small")
	e.sendBig(t, 100_000)
	e.sendBig(t, 1<<20)
	e.send(t, unicode)
	e.send(t, "") // empty payload must not break the batch

	msgs, ids, n, err := e.oa.BulkDequeueTracerMessages(e.ctx, sub)
	if err != nil {
		t.Fatal(err)
	}
	if n != 5 || len(msgs) != 5 || len(ids) != 5 {
		t.Fatalf("n=%d msgs=%d ids=%d, want 5", n, len(msgs), len(ids))
	}
	want := []string{itLabel + " small", bigPattern(100_000), bigPattern(1 << 20), unicode, ""}
	for i, w := range want {
		got := parseTracer(t, msgs[i]).Payload
		if got != w {
			t.Errorf("message %d: payload differs (got %d bytes, want %d bytes)", i, len(got), len(w))
		}
		if len(ids[i]) != 16 {
			t.Errorf("message %d: id is %d bytes, want 16", i, len(ids[i]))
		}
	}
	if len(msgs[2]) < 1<<20 {
		t.Errorf("1 MiB message came back as only %d bytes", len(msgs[2]))
	}
}

// Messages come back in enqueue order and each id belongs to its payload. The
// reference is read independently, before dequeueing, from the queue table view.
func TestDequeueGoOra_OrderAndPairing(t *testing.T) {
	e := itAdapter(t)
	sub := e.itSubscriber(t, 100, 3)

	const count = 25
	sent := make([]string, count)
	for i := range sent {
		sent[i] = fmt.Sprintf("%s seq %02d", itLabel, i)
		e.send(t, sent[i])
	}

	// msg_id -> payload text as stored in the queue, read with plain SQL (no UDT decoding).
	rows, err := e.oa.db.QueryContext(e.ctx, fmt.Sprintf(`SELECT RAWTOHEX(msg_id),
			UTL_RAW.CAST_TO_VARCHAR2(DBMS_LOB.SUBSTR(q.user_data.json_data, 2000, 1))
		FROM %s q
		WHERE queue = :queueName AND consumer_name = :sub AND msg_state = 'READY'`, domain.QueueTableName),
		sql.Named("queueName", domain.QueueName), sql.Named("sub", sub.ConsumerName()))
	if err != nil {
		t.Fatalf("cannot read the queue view for the reference: %v", err)
	}
	reference := map[string]string{}
	for rows.Next() {
		var id, text string
		if err := rows.Scan(&id, &text); err != nil {
			t.Fatal(err)
		}
		reference[strings.ToUpper(id)] = parseTracer(t, text).Payload
	}
	rows.Close()
	if len(reference) != count {
		t.Fatalf("queue view shows %d READY messages for the subscriber, want %d", len(reference), count)
	}

	msgs, ids, n, err := e.oa.BulkDequeueTracerMessages(e.ctx, sub)
	if err != nil || n != count {
		t.Fatalf("n=%d err=%v", n, err)
	}
	lastSeq := int64(-1)
	for i := range msgs {
		m := parseTracer(t, msgs[i])
		if m.Payload != sent[i] {
			t.Errorf("position %d: got %q, want %q (order broken)", i, m.Payload, sent[i])
		}
		seq, err := strconv.ParseInt(m.MessageID, 10, 64)
		if err != nil || seq <= lastSeq {
			t.Errorf("position %d: MESSAGE_ID %q not increasing (last %d)", i, m.MessageID, lastSeq)
		}
		lastSeq = seq
		if ref := reference[strings.ToUpper(hex.EncodeToString(ids[i]))]; ref != m.Payload {
			t.Errorf("position %d: id %X is paired with %q but the queue holds %q for it", i, ids[i], m.Payload, ref)
		}
	}
}

func TestDequeueGoOra_BatchSizeLimit(t *testing.T) {
	e := itAdapter(t)
	sub := e.itSubscriber(t, 3, 2)
	for i := 0; i < 5; i++ {
		e.send(t, fmt.Sprintf("%s batch %d", itLabel, i))
	}
	_, _, n1, err := e.oa.BulkDequeueTracerMessages(e.ctx, sub)
	if err != nil || n1 != 3 {
		t.Fatalf("first batch n=%d err=%v", n1, err)
	}
	_, _, n2, err := e.oa.BulkDequeueTracerMessages(e.ctx, sub)
	if err != nil || n2 != 2 {
		t.Fatalf("second batch n=%d err=%v", n2, err)
	}
}

// Shutdown while a dequeue is waiting: the call must return promptly with the
// context error, the adapter must stay usable, and a later event must not be lost.
func TestDequeueGoOra_CancelDuringWait(t *testing.T) {
	e := itAdapter(t)
	sub := e.itSubscriber(t, 10, domain.MaxWaitTime.Int()) // would wait 300 s

	ctx, cancel := context.WithCancel(e.ctx)
	type result struct {
		n   int
		err error
		at  time.Duration
	}
	res := make(chan result, 1)
	start := time.Now()
	go func() {
		_, _, n, err := e.oa.BulkDequeueTracerMessages(ctx, sub)
		res <- result{n, err, time.Since(start)}
	}()
	time.Sleep(1500 * time.Millisecond)
	cancel()

	select {
	case r := <-res:
		if r.err != context.Canceled || r.n != 0 {
			t.Fatalf("cancelled dequeue: n=%d err=%v", r.n, r.err)
		}
		if r.at > 5*time.Second {
			t.Fatalf("cancel took %s to take effect", r.at)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("dequeue did not return after cancel")
	}

	// Already-cancelled context never touches the database.
	if _, _, _, err := e.oa.BulkDequeueTracerMessages(ctx, sub); err != context.Canceled {
		t.Fatalf("dequeue with cancelled ctx = %v", err)
	}

	// The adapter still works and the next event is delivered.
	if rows, err := e.oa.Fetch(e.ctx, "SELECT 1 FROM dual"); err != nil || len(rows) != 1 || rows[0] != "1" {
		t.Fatalf("query after cancel: %v %v", rows, err)
	}
	quick, err := domain.NewSubscriber(sub.ConsumerName(), sub.BatchSize(), 2)
	if err != nil {
		t.Fatal(err)
	}
	e.send(t, itLabel+" after cancel")
	msgs, _, n, err := e.oa.BulkDequeueTracerMessages(e.ctx, *quick)
	if err != nil || n != 1 || parseTracer(t, msgs[0]).Payload != itLabel+" after cancel" {
		t.Fatalf("event after cancel: n=%d err=%v", n, err)
	}
}

// Row values must come back as the strings the callers parse today.
func TestFetchGoOra_ValuesAndErrors(t *testing.T) {
	e := itAdapter(t)
	cases := []struct{ query, want string }{
		{"SELECT COUNT(1) FROM dual", "1"},
		{"SELECT 42 FROM dual", "42"},
		{"SELECT 2.5 FROM dual", "2.5"},
		{"SELECT -7 FROM dual", "-7"},
		{"SELECT 1000000 FROM dual", "1000000"},
		{"SELECT 'ü € 日本' FROM dual", "ü € 日本"},
		{"SELECT CAST(NULL AS VARCHAR2(5)) FROM dual", ""},
		{"SELECT CAST(NULL AS NUMBER) FROM dual", ""},
		{"SELECT TO_CLOB('clob text ü') FROM dual", "clob text ü"},
		{"SELECT TO_DATE('2026-01-02 03:04:05','YYYY-MM-DD HH24:MI:SS') FROM dual", "2026-01-02T03:04:05"}, // zone suffix depends on the client's zone
		{"SELECT 'a' FROM dual WHERE 1 = 0", "<no rows>"},
	}
	for _, c := range cases {
		got, err := e.oa.Fetch(e.ctx, c.query)
		if err != nil {
			t.Fatalf("%s: %v", c.query, err)
		}
		if c.want == "<no rows>" {
			if len(got) != 0 {
				t.Errorf("%s = %v, want no rows", c.query, got)
			}
			continue
		}
		if len(got) == 1 && strings.HasPrefix(c.query, "SELECT TO_DATE") && strings.HasPrefix(got[0], c.want) {
			continue
		}
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("%s = %q, want %q", c.query, got, c.want)
		}
	}

	// Named binds of the three supported types.
	got, err := e.oa.FetchWithParams(e.ctx, "SELECT :s || :i || :f FROM dual",
		map[string]interface{}{"s": "a", "i": 1, "f": 2.5})
	if err != nil || len(got) != 1 || got[0] != "a12.5" {
		t.Fatalf("binds = %q %v", got, err)
	}

	// Oracle errors keep their ORA- code and message text.
	_, err = e.oa.Fetch(e.ctx, "SELECT 1/0 FROM dual")
	if err == nil || !strings.Contains(err.Error(), "ORA-01476") {
		t.Fatalf("divide by zero error = %v", err)
	}
	err = e.oa.ExecuteStatement(e.ctx, "BEGIN RAISE_APPLICATION_ERROR(-20006, 'goora it'); END;")
	if err == nil || !strings.Contains(err.Error(), "ORA-20006") || !strings.Contains(err.Error(), "goora it") {
		t.Fatalf("raise_application_error = %v", err)
	}
	t.Logf("sample error text: %q", err.Error())
}

// The real TracerService (listener loop, processBatch, message parsing, event
// channel) running on the pure-Go adapter, without DeployAndCheck: nothing is
// deployed, only the package that is already installed is used. Also covers
// shutdown: CancelConnectionListener cancels the context and waits for the
// listener goroutines, so it only returns quickly if the parked dequeue honours
// cancellation (the ODPI adapter makes it wait out the full dequeue wait).
func TestTracerServiceEndToEndGoOra(t *testing.T) {
	e := itAdapter(t)

	bolt, err := boltdb.NewBoltAdapter(filepath.Join(t.TempDir(), "it.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := bolt.Initialize(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bolt.Close() })

	events := make(chan *domain.QueueMessage, 50)
	ts, err := tracer.NewTracerService(e.oa, bolt, events, tracer.TracerServiceOpts{})
	if err != nil {
		t.Fatal(err)
	}

	// Registered by hand: CancelConnectionListener unregisters it, as in the app.
	bs, _ := domain.NewBatchSize(domain.DefaultBatchSize.Int())
	wt, _ := domain.NewWaitTime(60) // a long wait, so shutdown has something to interrupt
	name := "OMNI_GOORA_IT_" + strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", ""))[:16]
	sub, err := domain.NewSubscriber(name, bs, wt)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.oa.RegisterNewSubscriber(e.ctx, *sub); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.oa.UnregisterSubscriber(context.Background(), *sub) })

	if err := ts.StartEventListener(e.ctx, sub, "IT"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1 * time.Second) // let the loop park in its dequeue

	want := []string{itLabel + " e2e one", itLabel + " e2e two ü € 日本", bigPattern(1 << 20), itLabel + " e2e four"}
	e.send(t, want[0])
	e.send(t, want[1])
	e.sendBig(t, 1<<20)
	e.send(t, want[3])

	for i, w := range want {
		select {
		case m := <-events:
			if m.Payload() != w {
				t.Fatalf("event %d: payload differs (got %d bytes, want %d bytes)", i, len(m.Payload()), len(w))
			}
			if m.MessageID() == "" || m.ProcessName() == "" || m.Timestamp().IsZero() {
				t.Fatalf("event %d: incomplete message %+v", i, m)
			}
		case <-time.After(15 * time.Second):
			t.Fatalf("event %d never reached the event channel", i)
		}
	}

	start := time.Now()
	ts.CancelConnectionListener()
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("shutdown took %s with a 60 s dequeue wait", took)
	} else {
		t.Logf("shutdown while parked in a 60 s dequeue wait took %s", took.Round(time.Millisecond))
	}

	left, err := e.oa.FetchWithParams(e.ctx, `SELECT COUNT(1) FROM ALL_QUEUE_SUBSCRIBERS
		WHERE QUEUE_NAME = :q AND CONSUMER_NAME = :s`, map[string]interface{}{"q": domain.QueueName, "s": name})
	if err != nil || len(left) != 1 || left[0] != "0" {
		t.Fatalf("subscriber still registered after shutdown: %v %v", left, err)
	}
}

// The listener opens a ref cursor on every dequeue, around the clock. Pin the pool
// to one session and run well past a typical open_cursors limit (300): a cursor or
// temp-LOB leak per dequeue would surface as ORA-01000 or a growing counter.
func TestDequeueGoOra_SteadyState(t *testing.T) {
	e := itAdapter(t)
	e.oa.db.SetMaxOpenConns(1)
	bs, _ := domain.NewBatchSize(50)
	name := "OMNI_GOORA_IT_" + strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", ""))[:16]
	sub, err := domain.NewSubscriber(name, bs, domain.MinWaitTime)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.oa.RegisterNewSubscriber(e.ctx, *sub); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.oa.UnregisterSubscriber(context.Background(), *sub) })

	stat := func(label string) {
		rows, err := e.oa.Fetch(e.ctx, `SELECT n.name || '=' || s.value FROM v$mystat s JOIN v$statname n ON n.statistic# = s.statistic#
			WHERE n.name IN ('opened cursors current', 'session cursor cache count')`)
		t.Logf("session counters %s: %v (err=%v)", label, rows, err)
	}
	tempLobs := func() string {
		rows, err := e.oa.Fetch(e.ctx, `SELECT COUNT(*) FROM v$temporary_lobs WHERE sid = SYS_CONTEXT('USERENV','SID')`)
		if err != nil || len(rows) != 1 {
			return "n/a"
		}
		return rows[0]
	}
	stat("before")
	lobsBefore := tempLobs()

	// Every round sends an event first so the dequeue returns at once (the minimum
	// wait is 1 s); rounds 100, 200, ... also send a 100 KB LOB event; the last
	// rounds are empty dequeues with the 1 s wait.
	const rounds = 700
	got := 0
	for i := 0; i < rounds+5; i++ {
		if i < rounds {
			if err := e.sendErr(fmt.Sprintf("%s steady %d", itLabel, i)); err != nil {
				t.Fatal(err)
			}
			if i%100 == 50 {
				e.sendBig(t, 100_000)
			}
		}
		_, _, n, err := e.oa.BulkDequeueTracerMessages(e.ctx, *sub)
		if err != nil {
			t.Fatalf("round %d: %v", i, err)
		}
		got += n
	}
	stat("after")
	t.Logf("%d dequeues on one pinned session returned %d messages; temp LOBs before=%s after=%s", rounds, got, lobsBefore, tempLobs())
	if want := rounds + 7; got != want { // one event per round + 7 LOB events (i%100 == 50)
		t.Fatalf("dequeued %d messages, want %d", got, want)
	}
}

// Deploy statements run to completion whatever the caller's deadline says (ODPI
// never applied it); queries honour it.
func TestExecuteStatementIgnoresCallerDeadlineGoOra(t *testing.T) {
	e := itAdapter(t)
	ctx, cancel := context.WithCancel(e.ctx)
	cancel()
	if err := e.oa.ExecuteStatement(ctx, "BEGIN NULL; END;"); err != nil {
		t.Fatalf("ExecuteStatement with a cancelled context = %v", err)
	}
	if _, err := e.oa.Fetch(ctx, "SELECT 1 FROM dual"); err == nil {
		t.Fatal("Fetch with a cancelled context should fail")
	}
}

// How go-ora sends script-like PL/SQL text through ExecuteStatement, checked live
// without any DDL: a header block comment, apostrophes and colons inside literals and
// comments, ":=", a trailing ";", LF and CRLF line endings, and statements far larger
// than the 32 KB / 64 KB marks (the real deploy bodies are about 14 KB).
func TestExecuteStatementScriptTextGoOra(t *testing.T) {
	e := itAdapter(t)
	pad := func(n int, eol string) string {
		var b strings.Builder
		for b.Len() < n {
			b.WriteString("  n := n + 1; -- padding with an apostrophe ' and a :colon" + eol)
		}
		return b.String()
	}
	for _, eol := range []string{"\n", "\r\n"} {
		for _, size := range []int{1_000, 40_000, 200_000, 1 << 20} {
			stmt := "/* header comment, it's here */" + eol +
				"DECLARE" + eol +
				"  v VARCHAR2(100) := ':not_a_bind ''quoted'' -- not a comment';" + eol +
				"  n NUMBER := 0;" + eol +
				"BEGIN" + eol +
				"  -- comment with ' and :colon" + eol +
				"  v := v || ':=';" + eol +
				pad(size, eol) +
				"  IF n < 1 OR v IS NULL THEN RAISE_APPLICATION_ERROR(-20999, 'unexpected'); END IF;" + eol +
				"END;" + eol
			if err := e.oa.ExecuteStatement(e.ctx, stmt); err != nil {
				t.Fatalf("eol=%q size=%d (%d bytes): %v", eol, size, len(stmt), err)
			}
		}
	}

	// An error raised from a large block comes back with its ORA code, not a driver error.
	err := e.oa.ExecuteStatement(e.ctx, "DECLARE n NUMBER := 0;\nBEGIN\n"+pad(100_000, "\n")+"  RAISE_APPLICATION_ERROR(-20007, 'big block failed');\nEND;")
	if err == nil || !strings.Contains(err.Error(), "ORA-20007") {
		t.Fatalf("error from a large block = %v", err)
	}
	// A statement with a ':name' placeholder but no argument reports an Oracle error, not a hang or panic.
	if err := e.oa.ExecuteStatement(e.ctx, "BEGIN NULL; IF :missing IS NULL THEN NULL; END IF; END;"); err == nil {
		t.Log("note: unbound placeholder was accepted")
	} else {
		t.Logf("unbound placeholder error: %q", err.Error())
	}
}

// The pool may hand any session to any call. Nothing in the package or the app keeps
// per-session state (no package variables, no session settings, subscribe/unsubscribe are
// autonomous transactions), so batches dequeued from alternating sessions must still
// arrive complete and in order, for a subscriber registered from yet another session.
func TestDequeueGoOra_AcrossSessions(t *testing.T) {
	e := itAdapter(t)
	e.oa.db.SetMaxOpenConns(2)
	sub := e.itSubscriber(t, 5, 2) // registered through the pool (some session)

	sid := func(c *sql.Conn) string {
		var s string
		if err := c.QueryRowContext(e.ctx, "SELECT TO_CHAR(SYS_CONTEXT('USERENV','SID')) FROM dual").Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	a, err := e.oa.db.Conn(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.oa.db.Conn(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if sid(a) == sid(b) {
		t.Fatal("expected two distinct sessions")
	}

	const total = 20
	for i := 0; i < total; i++ {
		e.send(t, fmt.Sprintf("%s xsession %02d", itLabel, i))
	}
	var got []string
	sessions := map[string]bool{}
	held := map[string]*sql.Conn{"a": a, "b": b}
	for round := 0; len(got) < total; round++ {
		// Free exactly one of the two held sessions so the dequeue must run on it.
		free := "a"
		if round%2 == 1 {
			free = "b"
		}
		c := held[free]
		sessions[sid(c)] = true
		_ = c.Close()
		msgs, _, n, err := e.oa.BulkDequeueTracerMessages(e.ctx, sub)
		if err != nil || n == 0 {
			t.Fatalf("round %d: n=%d err=%v", round, n, err)
		}
		for _, m := range msgs {
			got = append(got, parseTracer(t, m).Payload)
		}
		nc, err := e.oa.db.Conn(e.ctx) // take the freed slot back
		if err != nil {
			t.Fatal(err)
		}
		held[free] = nc
	}
	for _, c := range held {
		_ = c.Close()
	}
	if len(sessions) < 2 {
		t.Fatalf("dequeues ran on %d session(s), wanted 2", len(sessions))
	}
	for i, p := range got {
		if want := fmt.Sprintf("%s xsession %02d", itLabel, i); p != want {
			t.Fatalf("position %d: %q, want %q", i, p, want)
		}
	}
}
