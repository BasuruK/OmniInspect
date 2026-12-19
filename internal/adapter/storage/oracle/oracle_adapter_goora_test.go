//go:build !windows || goora

package oracle

import (
	"OmniView/internal/core/domain"
	"errors"
	"fmt"
	"net/url"
	"testing"
	"time"

	"github.com/sijms/go-ora/v3/configurations"
	"github.com/sijms/go-ora/v3/network"
)

func TestFormatValue(t *testing.T) {
	ts := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	tests := []struct {
		name string
		in   any
		want string
	}{
		{"null", nil, ""},
		{"string", "OMNI_TRACER_API", "OMNI_TRACER_API"},
		{"empty string", "", ""},
		{"bytes", []byte("abc"), "abc"},
		{"int64", int64(42), "42"},
		{"negative int64", int64(-7), "-7"},
		{"large int64 stays plain", int64(1000000), "1000000"},
		{"float64", 2.5, "2.5"},
		{"float64 whole", float64(3), "3"},
		{"float64 %g like ODPI", float64(1e21), "1e+21"},
		{"non-ASCII text", "ü € 日本", "ü € 日本"},
		{"time", ts, "2026-01-02T03:04:05Z"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatValue(tt.in); got != tt.want {
				t.Fatalf("formatValue(%#v) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestNamedArgs(t *testing.T) {
	args, err := namedArgs(map[string]interface{}{"s": "x", "i": 1, "f": 1.5})
	if err != nil || len(args) != 3 {
		t.Fatalf("namedArgs = %v, %v", args, err)
	}
	if args, err = namedArgs(nil); err != nil || len(args) != 0 {
		t.Fatalf("namedArgs(nil) = %v, %v", args, err)
	}
	_, err = namedArgs(map[string]interface{}{"b": true})
	if !errors.Is(err, domain.ErrUnsupportedParameter) {
		t.Fatalf("bool param error = %v, want ErrUnsupportedParameter", err)
	}
}

func TestIsNoMessages(t *testing.T) {
	noMsg := fmt.Errorf("failed to dequeue messages: %w", &network.OracleError{ErrCode: 25228})
	if !isNoMessages(noMsg) {
		t.Fatal("ORA-25228 must be treated as an empty dequeue")
	}
	if isNoMessages(&network.OracleError{ErrCode: 1017}) || isNoMessages(errors.New("x")) || isNoMessages(nil) {
		t.Fatal("only ORA-25228 is an empty dequeue")
	}
}

func TestConnectionURLSurvivesSpecialCharacters(t *testing.T) {
	port, err := domain.NewPort(1521)
	if err != nil {
		t.Fatal(err)
	}
	password := `p@ss:w/rd?#%&+ =ü`
	user := "IFS APP"
	settings, err := domain.NewDatabaseSettings("t", "IFS/PDB", "db.example.com", port, user, password)
	if err != nil {
		t.Fatal(err)
	}
	raw := connectionURL(*settings)

	if _, err := url.Parse(raw); err != nil {
		t.Fatalf("URL does not parse: %v", err)
	}
	cfg, err := configurations.ParseConfig(raw)
	if err != nil {
		t.Fatalf("go-ora cannot parse its own URL: %v", err)
	}
	if cfg.UserID != user || cfg.Password != password {
		t.Fatalf("credentials changed in transit: user=%q passwordMatches=%v", cfg.UserID, cfg.Password == password)
	}
	if cfg.ServiceName != "IFS/PDB" {
		t.Fatalf("service name = %q", cfg.ServiceName)
	}
	if len(cfg.Servers) != 1 || cfg.Servers[0].Addr != "db.example.com" || cfg.Servers[0].Port != 1521 {
		t.Fatalf("servers = %+v", cfg.Servers)
	}
}

func TestKeepAliveDialerIsExplicit(t *testing.T) {
	d := keepAliveDialer()
	if !d.KeepAliveConfig.Enable || d.KeepAliveConfig.Idle <= 0 || d.KeepAliveConfig.Interval <= 0 || d.KeepAliveConfig.Count <= 0 {
		t.Fatalf("keepalive not fully configured: %+v", d.KeepAliveConfig)
	}
	if d.Timeout != connectTimeout {
		t.Fatalf("dial timeout = %s", d.Timeout)
	}
}

func TestNewOracleAdapterNilSettings(t *testing.T) {
	if NewOracleAdapter(nil) != nil {
		t.Fatal("nil settings must give a nil adapter, as the ODPI adapter does")
	}
}

func TestAdapterWithoutConnectionFailsCleanly(t *testing.T) {
	port, _ := domain.NewPort(1521)
	settings, _ := domain.NewDatabaseSettings("t", "svc", "h", port, "u", "p")
	oa := NewOracleAdapter(settings)
	sub, err := domain.NewSubscriberWithDefaults("X")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := oa.Fetch(t.Context(), "select 1 from dual"); !errors.Is(err, domain.ErrDatabaseNotConnected) {
		t.Fatalf("Fetch error = %v", err)
	}
	if err := oa.ExecuteStatement(t.Context(), "begin null; end;"); !errors.Is(err, domain.ErrDatabaseNotConnected) {
		t.Fatalf("ExecuteStatement error = %v", err)
	}
	if _, _, _, err := oa.BulkDequeueTracerMessages(t.Context(), *sub); !errors.Is(err, domain.ErrDatabaseNotConnected) {
		t.Fatalf("BulkDequeue error = %v", err)
	}
	if err := oa.Close(t.Context()); err != nil {
		t.Fatalf("Close on unconnected adapter = %v", err)
	}
}
