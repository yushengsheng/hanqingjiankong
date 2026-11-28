package stockradar

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestStockMarketCapFileRejectsInvalidSnapshots(t *testing.T) {
	now := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	const valid = `{"version":1,"source":"Fixture","as_of":"2026-11-23T00:00:00Z","symbols":{"AAPL":100.25,"BRK/B":1e4}}`
	for name, raw := range map[string]string{
		"wrong version":            strings.Replace(valid, `"version":1`, `"version":2`, 1),
		"fractional version":       strings.Replace(valid, `"version":1`, `"version":1.0`, 1),
		"extra field":              strings.Replace(valid, `"version":1`, `"version":1,"currency":"CNY"`, 1),
		"duplicate field":          strings.Replace(valid, `"version":1`, `"version":1,"version":1`, 1),
		"duplicate escaped symbol": strings.Replace(valid, `"AAPL":100.25`, `"AAPL":100.25,"\u0041APL":5`, 1),
		"malformed time":           strings.Replace(valid, `2026-11-23T00:00:00Z`, `2026-11-23`, 1),
		"non-RFC3339 hour":         strings.Replace(valid, `2026-11-23T00:00:00Z`, `2026-11-23T0:00:00Z`, 1),
		"invalid timezone offset":  strings.Replace(valid, `2026-11-23T00:00:00Z`, `2026-11-23T00:00:00+24:00`, 1),
		"future time":              strings.Replace(valid, `2026-11-23T00:00:00Z`, `2026-11-23T00:00:01Z`, 1),
		"injected source":          strings.Replace(valid, `Fixture`, `<img src=x>`, 1),
		"control source":           strings.Replace(valid, `Fixture`, `Fixtures\nData`, 1),
		"leading control source":   strings.Replace(valid, `Fixture`, `	Fixture`, 1),
		"noncanonical symbol":      strings.Replace(valid, `"AAPL"`, `"aapl"`, 1),
		"zero cap":                 strings.Replace(valid, `100.25`, `0`, 1),
		"negative cap":             strings.Replace(valid, `100.25`, `-1`, 1),
		"nonfinite cap":            strings.Replace(valid, `100.25`, `1e999`, 1),
		"string cap":               strings.Replace(valid, `100.25`, `"100.25"`, 1),
		"trailing JSON":            valid + ` {}`,
		"empty":                    strings.Replace(valid, `{"AAPL":100.25,"BRK/B":1e4}`, `{}`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if snapshot, err := decodeMarketCapFile([]byte(raw), now); err == nil || snapshot != nil {
				t.Fatalf("invalid snapshot published: %v (%v)", snapshot, err)
			}
		})
	}
	var rows strings.Builder
	rows.WriteString(`{"version":1,"source":"Fixture","as_of":"2026-11-23T00:00:00Z","symbols":{`)
	for i := range maxSymbols {
		fmt.Fprintf(&rows, `"X%d":1,`, i)
	}
	boundary := strings.TrimSuffix(rows.String(), ",") + `}}`
	decoded, err := decodeMarketCapFile([]byte(boundary), now)
	if err != nil || len(decoded.usd) != maxSymbols {
		t.Fatalf("rejected a snapshot at the record limit: %v", err)
	}
	rows.WriteString(`"ONE_MORE":1}}`)
	if snapshot, err := decodeMarketCapFile([]byte(rows.String()), now); rows.Len() >= marketCapFileLimit || err == nil || snapshot != nil {
		t.Fatalf("record cap was not applied independently of bytes: %d bytes (%v)", rows.Len(), err)
	}
}

func TestStockMarketCapFileRejectsUnsafePaths(t *testing.T) {
	dir := t.TempDir()
	valid := filepath.Join(dir, "real")
	if err := os.WriteFile(valid, []byte(`test`), 0o600); err != nil {
		t.Fatal(err)
	}
	if raw, err := readMarketCapFile(valid); err != nil || string(raw) != "test" {
		t.Fatalf("rejected private regular file: %q (%v)", raw, err)
	}
	link, fifo, public, large := filepath.Join(dir, "link"), filepath.Join(dir, "pipe"), filepath.Join(dir, "public"), filepath.Join(dir, "large")
	if err := os.Symlink(valid, link); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(public, []byte(`test`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Creation modes are masked by umask; explicitly set the unsafe mode
	// inside the private fixture directory, even under the release umask.
	if err := os.Chmod(public, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(large, []byte(strings.Repeat(" ", marketCapFileLimit+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, link, fifo, public, large} {
		if raw, err := readMarketCapFile(path); err == nil || raw != nil {
			t.Fatalf("accepted unsafe %s: %d bytes (%v)", filepath.Base(path), len(raw), err)
		}
	}
}

func TestStockMarketCapFileBoundsNumberTokens(t *testing.T) {
	now := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	decode := func(number string) (*marketCapSnapshot, error) {
		return decodeMarketCapFile(fmt.Appendf(nil, `{"version":1,"source":"Fixture","as_of":"2026-11-23T00:00:00Z","symbols":{"AAPL":%s}}`, number), now)
	}
	const atLimit = 128
	if _, err := decode("1." + strings.Repeat("1", atLimit-2)); err != nil {
		t.Fatalf("rejected a cap token of %d bytes: %v", atLimit, err)
	}
	for name, number := range map[string]string{
		"too many digit bytes":   "1." + strings.Repeat("1", atLimit-1),
		"huge positive exponent": "1e9999999999999999999999999",
		"huge negative exponent": "1e-9999999999999999999999999",
	} {
		t.Run(name, func(t *testing.T) {
			if caps, err := decode(number); err == nil || caps != nil {
				t.Fatalf("over-limit cap token accepted: %s", number)
			}
		})
	}
}
