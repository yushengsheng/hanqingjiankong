package runtime

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRepairUnchangedObservationsLogAtMostEveryFiveMinutes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `[{"p":"100","T":`+"1"+`}]`) }))
	defer srv.Close()
	cfg := testConfig(t)
	cfg.Binance.BaseURL = srv.URL
	var out bytes.Buffer
	c, err := New(cfg, t.TempDir()+"/config.yaml", nil, nil, &out)
	if err != nil {
		t.Fatal(err)
	}
	defer c.active.close()
	c.tick(context.Background(), c.active)
	before := out.Len()
	time.Sleep(time.Millisecond)
	c.tick(context.Background(), c.active)
	if out.Len() != before {
		t.Fatalf("unchanged observation emitted redundant lines (%d -> %d), text=%s", before, out.Len(), strings.TrimSpace(out.String()))
	}
}
