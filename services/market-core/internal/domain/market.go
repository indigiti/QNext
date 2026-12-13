package domain

import (
	"errors"
	"fmt"
	"time"
)

// ErrDerivedHistoryUnavailable distinguishes reconstruction failure from a genuine empty history range.
var ErrDerivedHistoryUnavailable = errors.New("derived history unavailable")

type Quality string

const (
	QualityGood      Quality = "GOOD"
	QualityRecovered Quality = "RECOVERED"
	QualityPartial   Quality = "PARTIAL"
	QualityStale     Quality = "STALE"
	QualityDegraded  Quality = "DEGRADED"
	QualityInvalid   Quality = "INVALID"
)

// QualityRank preserves the historical ordering used by candle and rollup
// engines, including the zero rank for unknown or empty quality values.
func QualityRank(value Quality) int {
	switch value {
	case QualityRecovered:
		return 1
	case QualityPartial:
		return 2
	case QualityStale:
		return 3
	case QualityDegraded:
		return 4
	case QualityInvalid:
		return 5
	default:
		return 0
	}
}

type Tick struct {
	// TradeID and AggressorSide are populated only for identified executions.
	TradeID       string `json:",omitempty"`
	AggressorSide string `json:",omitempty"`

	InstrumentID     string
	Provider         string
	Price            float64
	Quantity         float64
	CumulativeVolume float64
	OpenInterest     float64
	// EventTime is the provider market-data clock used for sequencing and
	// candle bucketing. It must advance with fresh market-data messages even
	// when the last traded time does not (notably for index feeds).
	EventTime time.Time
	// TradeTime preserves the provider's last-traded timestamp when one is
	// available. It is informational and must not drive candle chronology.
	TradeTime        time.Time
	ReceivedTime     time.Time
	ProcessedTime    time.Time
	PublishedTime    time.Time
	Sequence         uint64
	Quality          Quality
	SyntheticVersion string

	// SourceExpiry identifies the option basket behind an index synthetic.
	SourceExpiry string `json:",omitempty"`
}

type Bar struct {
	InstrumentID        string
	Timeframe           string
	OpenTime            time.Time
	CloseTime           time.Time
	Open                float64
	High                float64
	Low                 float64
	Close               float64
	Volume              float64
	VolumeSource        string
	VolumeStatus        string
	Final               bool
	Revision            uint32
	AuthorityProvider   string
	Quality             Quality
	Recovered           bool
	Corrected           bool
	CarryForward        bool
	SourceSequence      uint64
	CandleEngineVersion string
	SyntheticVersion    string
	SourceExpiry        string
	CreatedAt           time.Time
	CorrectedAt         time.Time
}

func (b Bar) Key() string {
	return fmt.Sprintf("%s|%s|%d", b.InstrumentID, b.Timeframe, b.OpenTime.UnixMilli())
}
