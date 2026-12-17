package directfeed

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDirectRecordingSelectionAndDuplicateRoute(t *testing.T) {
	path := filepath.Join(t.TempDir(), "feeds.json")
	raw := `{"feeds":[{"adapter":"okx-linear-swap","instrument_id":"OKX:A","provider_key":"A","enabled":true,"record_1s":true},{"adapter":"okx-linear-swap","instrument_id":"OKX:B","provider_key":"B","enabled":true}]}`
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	specs, err := Load(path)
	if err != nil || len(specs) != 2 || !specs[0].Record1s || specs[1].Record1s {
		t.Fatalf("unexpected recording config: %+v %v", specs, err)
	}
	raw = `{"feeds":[{"adapter":"okx-linear-swap","instrument_id":"OKX:A","provider_key":"A","enabled":true},{"adapter":"okx-linear-swap","instrument_id":"OKX:B","provider_key":"A","enabled":true}]}`
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("duplicate active adapter route accepted")
	}
}

func TestDirectRecordingRejectsExplicitNonBooleanFlags(t *testing.T) {
	path := filepath.Join(t.TempDir(), "feeds.json")
	for _, flags := range []string{
		`"enabled":null`,
		`"enabled":true,"record_1s":null`,
		`"enabled":true,"record_1s":"false"`,
		`"enabled":1`,
	} {
		raw := `{"feeds":[{"adapter":"okx-linear-swap","instrument_id":"OKX:A",` + flags + `}]}`
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Fatalf("accepted invalid recording flags: %s", flags)
		}
	}
}
