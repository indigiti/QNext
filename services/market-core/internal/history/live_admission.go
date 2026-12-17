package history

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

// LiveAdmission owns a bounded independent-device FIFO. Enable only before
// producers start, with exclusive history authority and permanent retention.
type LiveAdmission interface {
	Admit(domain.Bar) error
	ReplayOneStrict(func(domain.Bar) error) (bool, error)
	Pending() int
	VerifyCanonical() error
	Close() error
}

func (s *Store) EnableLiveAdmission(inbox LiveAdmission) error {
	if s == nil || inbox == nil || !s.permanentHistory || (s.omission != nil && !s.omission.permanent) || s.admission != nil {
		return errors.New("live admission requires permanent history and exclusive startup")
	}
	raw, err := readSmallHistoryFile(filepath.Join(filepath.Dir(s.root), "config", "canonical-candles-permanent"), 128)
	if err != nil || strings.TrimSpace(string(raw)) != "PERMANENT CANONICAL HISTORY/1" {
		return errors.New("live admission requires verified permanent activation marker")
	}
	asyncRegistry.Lock()
	defer asyncRegistry.Unlock()
	if asyncRegistry.writers[s] != nil {
		return errors.New("live admission requires startup before producers")
	}
	// Drain persisted pending records before any new writer can accept.
	// Startup owns the same exclusive authority as live replay. Reuse the
	// bounded, identity-checked partition watermarks instead of rescanning
	// an entire growing day for every consecutive admitted final.
	s.admissionWatermarks = make(map[string]admissionWatermark)
	activated := false
	defer func() {
		if !activated {
			s.admissionWatermarks = nil
		}
	}()
	for inbox.Pending() > 0 {
		ok, err := inbox.ReplayOneStrict(s.CommitAdmissionBar)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("pending admission replay did not advance")
		}
	}
	s.admission = inbox
	activated = true
	return nil
}

func (s *Store) replayLiveAdmission(expected domain.Bar) error {
	ok, err := s.admission.ReplayOneStrict(func(bar domain.Bar) error {
		if liveSourceBar(bar) != liveSourceBar(expected) || !bar.CreatedAt.Equal(expected.CreatedAt) ||
			!bar.CorrectedAt.Equal(expected.CorrectedAt) {
			return errors.New("independent admission order mismatch")
		}
		return s.CommitAdmissionBar(bar)
	})
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("independent admission missing queued record")
	}
	return nil
}
