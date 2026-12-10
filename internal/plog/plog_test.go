package plog

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"
	"time"
)

// The fields and timestamp layout match go-plugin's parseJSON, which
// Terraform uses to read provider stderr.
func TestRecordsParseLikeGoPlugin(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(New(&buf, slog.LevelDebug))
	log.Info("terralink link frozen", "link", "foo", "digest", "sha256:x")
	log.Warn("w")
	log.Debug("d")
	log.Error("e")
	want := []string{"info", "warn", "debug", "error"}
	dec := json.NewDecoder(&buf)
	for i := 0; dec.More(); i++ {
		var raw map[string]any
		if err := dec.Decode(&raw); err != nil {
			t.Fatal(err)
		}
		if raw["@level"] != want[i] {
			t.Errorf("record %d level = %v, want %s", i, raw["@level"], want[i])
		}
		if _, ok := raw["@message"].(string); !ok {
			t.Errorf("record %d has no @message: %v", i, raw)
		}
		ts, _ := raw["@timestamp"].(string)
		if _, err := time.Parse(TimestampLayout, ts); err != nil {
			t.Errorf("record %d timestamp %q: %v", i, ts, err)
		}
		if i == 0 && raw["link"] != "foo" {
			t.Errorf("attributes lost: %v", raw)
		}
	}
}
