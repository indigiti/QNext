package marketconfig

import (
	"reflect"
	"testing"
)

func TestRecordingExclusionsPreserveCanonicalLanes(t *testing.T) {
	cfg := validConfig()
	if cfg.OneSecondSelection() != nil {
		t.Fatal("legacy configuration changed")
	}
	cfg.Timeframes = append([]string{"1s", "5s"}, cfg.Timeframes...)
	cfg.OneSecondDisabled = []string{"QNEXT:NIFTY-SYN", "QNEXT:NIFTY-SYN+"}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	selection := cfg.OneSecondSelection()
	if !selection["NSE:NIFTY50"] || selection["QNEXT:NIFTY-SYN"] || selection["QNEXT:NIFTY-SYN+"] {
		t.Fatalf("unexpected selection: %+v", selection)
	}
	frames := []string{"1s", "5s", "1m"}
	if !reflect.DeepEqual(cfg.RecordingTimeframes("QNEXT:NIFTY-SYN+", frames), []string{"5s", "1m"}) ||
		!reflect.DeepEqual(cfg.RecordingTimeframes("NSE:NIFTY50", frames), frames) {
		t.Fatal("recording changed canonical lanes")
	}
	cfg.Timeframes = []string{"5s", "1m"}
	if len(cfg.OneSecondSelection()) != 0 {
		t.Fatal("disabled global lane must remain off")
	}
	for _, ids := range [][]string{{"NSE:RELIANCE"}, {"QNEXT:NIFTY-SYN", "QNEXT:NIFTY-SYN"}} {
		cfg.OneSecondDisabled = ids
		if cfg.Validate() == nil {
			t.Fatal("invalid recording exclusions accepted")
		}
	}
}
