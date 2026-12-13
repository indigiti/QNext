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

func TestCanonicalRecordingProfilePreservesSelections(t *testing.T) {
	cfg := validConfig()
	cfg.Timeframes = []string{"1m", "15s"}
	cfg.ChartTimeframes = []string{"15s"}
	cfg.OneSecondDisabled = []string{"QNEXT:NIFTY-SYN+"}
	profile, err := cfg.WithCanonicalRecordingProfile()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(profile.Timeframes, []string{"1m", "15s", "1s", "5s"}) ||
		!reflect.DeepEqual(profile.EffectiveChartTimeframes(), cfg.EffectiveChartTimeframes()) ||
		!reflect.DeepEqual(cfg.Timeframes, []string{"1m", "15s"}) {
		t.Fatal("canonical profile changed chart selections or original configuration")
	}
	if profile.OneSecondSelection()["QNEXT:NIFTY-SYN+"] || !profile.OneSecondSelection()["NSE:NIFTY50"] {
		t.Fatal("canonical profile changed explicit 1s exclusion")
	}
	again, err := profile.WithCanonicalRecordingProfile()
	if err != nil || !reflect.DeepEqual(again.Timeframes, profile.Timeframes) {
		t.Fatal("canonical profile is not idempotent")
	}
}
