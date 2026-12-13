package domain

// CandleStorageClass is a bounded classification, not authorization to omit a
// write. Eligibility still depends on durable sources and reader certification.
type CandleStorageClass uint8

const (
	StorageCanonical CandleStorageClass = iota
	StorageDerivedCandidate
	StorageProtectedDerived
	StorageIndependentSeconds
	StorageCalendar
	StorageUnknown
	StorageClassCount
)

func ClassifyCandleStorage(bar Bar) CandleStorageClass {
	switch bar.Timeframe {
	case "1s", "5s", "1m":
		return StorageCanonical
	case "15s", "30s", "2m", "3m", "5m", "10m", "15m", "30m", "45m", "1h", "2h", "3h", "4h":
		if !bar.Final || bar.Corrected || bar.Revision != 0 ||
			(bar.Quality != QualityGood && bar.Quality != QualityRecovered) {
			return StorageProtectedDerived
		}
		return StorageDerivedCandidate
	case "10s", "45s":
		return StorageIndependentSeconds
	case "1D", "1W", "1M", "3M", "6M", "12M":
		return StorageCalendar
	default:
		return StorageUnknown
	}
}
