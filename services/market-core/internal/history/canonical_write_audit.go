package history

import (
	"sync/atomic"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

type canonicalWriteAudit struct {
	records [domain.StorageClassCount]atomic.Uint64
	bytes   [domain.StorageClassCount]atomic.Uint64
}

type CanonicalWriteCounts struct {
	Records uint64 `json:"records"`
	Bytes   uint64 `json:"encoded_bytes"`
}

func (a *canonicalWriteAudit) add(records, bytes [domain.StorageClassCount]uint64) {
	for i, n := range records {
		if n != 0 {
			a.records[i].Add(n)
			a.bytes[i].Add(bytes[i])
		}
	}
}

// EnableCanonicalWriteAudit is startup-only. Counts measure successful disk
// appends, including revisions and recovery, not allocated filesystem blocks.
func (s *Store) EnableCanonicalWriteAudit() {
	s.migrationAudit = &canonicalWriteAudit{}
}

func (s *Store) CanonicalWriteAudit() map[string]CanonicalWriteCounts {
	if s.migrationAudit == nil {
		return nil
	}
	names := [...]string{"canonical", "derived_candidate", "protected_derived", "independent_seconds", "calendar", "unknown"}
	result := make(map[string]CanonicalWriteCounts, len(names))
	for i, name := range names {
		result[name] = CanonicalWriteCounts{
			Records: s.migrationAudit.records[i].Load(),
			Bytes:   s.migrationAudit.bytes[i].Load(),
		}
	}
	return result
}
