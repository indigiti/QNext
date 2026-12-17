package marketcalendar

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

type Session string

const (
	SessionRegular  Session = "regular"
	SessionExtended Session = "extended"
)

type Clock struct {
	Hour   int
	Minute int
}

// SessionWindow uses local civil minutes, including 1440 for midnight.
// Windows are non-overlapping and cannot cross into the next civil day.
type SessionWindow struct {
	OpenMinute  int
	CloseMinute int
}

type Definition struct {
	ID              string
	Version         string
	Timezone        string
	Continuous      bool // full local calendar days, including weekends
	RegularOpen     Clock
	RegularClose    Clock
	ExtendedOpen    Clock
	ExtendedClose   Clock
	RegularWindows  []SessionWindow
	ExtendedWindows []SessionWindow
	ClosedDates     map[string]string
	SupportedFrom   string
	SupportedTo     string
}

type Window struct {
	Start time.Time
	End   time.Time
}

type Registry struct {
	mu          sync.RWMutex
	definitions map[string]Definition
}

func NewRegistry() *Registry {
	return &Registry{definitions: make(map[string]Definition)}
}

func DefaultRegistry() *Registry {
	registry := NewRegistry()
	_ = registry.Register(NSEEquities2026())
	_ = registry.Register(BSEEquities2026())
	_ = registry.Register(NSEDerivatives2026())
	_ = registry.Register(BSEDerivatives2026())
	_ = registry.Register(OKXCrypto24x7())
	_ = registry.Register(BitunixCrypto24x7())
	return registry
}

func (r *Registry) Register(definition Definition) error {
	if err := validateDefinition(definition); err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	key := strings.ToUpper(strings.TrimSpace(definition.ID))
	if _, exists := r.definitions[key]; exists {
		return errors.New("calendar already registered")
	}
	definition.ID = key
	definition = copyDefinition(definition)
	r.definitions[key] = definition
	return nil
}

func (r *Registry) Definition(id string) (Definition, bool) {
	return r.definitionWithPolicy(id, activePolicy.Load())
}

func (r *Registry) definitionWithPolicy(id string, policy *PolicyConfig) (Definition, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	definition, ok := r.definitions[strings.ToUpper(strings.TrimSpace(id))]
	definition = extendCalendar(definition, policy)
	return copyDefinition(definition), ok
}

func copyDefinition(def Definition) Definition {
	def.ClosedDates = copyClosedDates(def.ClosedDates)
	def.RegularWindows = append([]SessionWindow(nil), def.RegularWindows...)
	def.ExtendedWindows = append([]SessionWindow(nil), def.ExtendedWindows...)
	return def
}

func copyClosedDates(dates map[string]string) map[string]string {
	if dates == nil {
		return nil
	}
	copied := make(map[string]string, len(dates))
	for day, name := range dates {
		copied[day] = name
	}
	return copied
}

func (r *Registry) Windows(id string, from, to time.Time, session Session) ([]Window, Definition, error) {
	// Resolve all dates and derivative closes from one immutable snapshot.
	// A future-policy reload must not mix versions within a calendar response.
	return r.windowsWithPolicy(id, from, to, session, activePolicy.Load())
}

func (r *Registry) windowsWithPolicy(id string, from, to time.Time, session Session, policy *PolicyConfig) ([]Window, Definition, error) {
	definition, ok := r.definitionWithPolicy(id, policy)
	if !ok {
		return nil, Definition{}, errors.New("market calendar is not registered")
	}
	if from.IsZero() || to.IsZero() || !from.Before(to) {
		return nil, Definition{}, errors.New("invalid calendar range")
	}
	if session == "" {
		session = SessionRegular
	}
	if session != SessionRegular && session != SessionExtended {
		return nil, Definition{}, errors.New("unsupported market session")
	}

	location, err := time.LoadLocation(definition.Timezone)
	if err != nil {
		return nil, Definition{}, fmt.Errorf("load calendar timezone: %w", err)
	}
	supportedFrom, err := time.ParseInLocation("2006-01-02", definition.SupportedFrom, location)
	if err != nil {
		return nil, Definition{}, fmt.Errorf("parse supported_from: %w", err)
	}
	supportedTo, err := time.ParseInLocation("2006-01-02", definition.SupportedTo, location)
	if err != nil {
		return nil, Definition{}, fmt.Errorf("parse supported_to: %w", err)
	}
	if from.Before(supportedFrom) || to.After(supportedTo) {
		return nil, Definition{}, fmt.Errorf(
			"calendar range is outside certified window [%s, %s)",
			definition.SupportedFrom,
			definition.SupportedTo,
		)
	}

	openClock := definition.RegularOpen
	closeClock := definition.RegularClose
	configured := definition.RegularWindows
	if session == SessionExtended {
		openClock = definition.ExtendedOpen
		closeClock = definition.ExtendedClose
		configured = definition.ExtendedWindows
		if len(configured) == 0 {
			configured = definition.RegularWindows
		}
	}

	localFrom := from.In(location)
	localTo := to.In(location)
	cursor := time.Date(localFrom.Year(), localFrom.Month(), localFrom.Day(), 0, 0, 0, 0, location)
	last := time.Date(localTo.Year(), localTo.Month(), localTo.Day(), 0, 0, 0, 0, location)

	windows := make([]Window, 0, 32)
	for !cursor.After(last) {
		if definition.Continuous {
			start := cursor
			end := start.AddDate(0, 0, 1)
			if end.After(from) && start.Before(to) {
				if start.Before(from) {
					start = from
				}
				if end.After(to) {
					end = to
				}
				if start.Before(end) {
					windows = append(windows, Window{Start: start.UTC(), End: end.UTC()})
				}
			}
			cursor = cursor.AddDate(0, 0, 1)
			continue
		}
		weekday := cursor.Weekday()
		dateKey := cursor.Format("2006-01-02")
		_, closed := definition.ClosedDates[dateKey]
		if weekday != time.Saturday && weekday != time.Sunday && !closed {
			if len(configured) > 0 {
				for _, span := range configured {
					start := time.Date(cursor.Year(), cursor.Month(), cursor.Day(), span.OpenMinute/60, span.OpenMinute%60, 0, 0, location)
					end := time.Date(cursor.Year(), cursor.Month(), cursor.Day(), span.CloseMinute/60, span.CloseMinute%60, 0, 0, location)
					if start.Before(from) {
						start = from
					}
					if end.After(to) {
						end = to
					}
					if start.Before(end) {
						windows = append(windows, Window{Start: start.UTC(), End: end.UTC()})
					}
				}
				cursor = cursor.AddDate(0, 0, 1)
				continue
			}
			start := time.Date(
				cursor.Year(),
				cursor.Month(),
				cursor.Day(),
				openClock.Hour,
				openClock.Minute,
				0,
				0,
				location,
			)
			// Resolve the date-versioned segment close without rewriting historical windows.
			dayClose := closeClock
			if definition.ID == "NSE_FO" || definition.ID == "BSE_FO" {
				dayClose = Clock{Hour: 15, Minute: equityDerivativeCloseMinuteWithPolicy(cursor, policy)}
			}
			end := time.Date(
				cursor.Year(),
				cursor.Month(),
				cursor.Day(),
				dayClose.Hour,
				dayClose.Minute,
				0,
				0,
				location,
			)
			if end.After(from) && start.Before(to) {
				if start.Before(from) {
					start = from
				}
				if end.After(to) {
					end = to
				}
				if start.Before(end) {
					windows = append(windows, Window{Start: start.UTC(), End: end.UTC()})
				}
			}
		}
		cursor = cursor.AddDate(0, 0, 1)
	}

	sort.Slice(windows, func(i, j int) bool {
		return windows[i].Start.Before(windows[j].Start)
	})
	return windows, definition, nil
}

func validateDefinition(definition Definition) error {
	if strings.TrimSpace(definition.ID) == "" ||
		strings.TrimSpace(definition.Version) == "" ||
		strings.TrimSpace(definition.Timezone) == "" {
		return errors.New("calendar id, version and timezone are required")
	}
	location, err := time.LoadLocation(definition.Timezone)
	if err != nil {
		return errors.New("invalid calendar timezone")
	}
	from, fromErr := time.ParseInLocation("2006-01-02", definition.SupportedFrom, location)
	to, toErr := time.ParseInLocation("2006-01-02", definition.SupportedTo, location)
	if fromErr != nil || toErr != nil || !from.Before(to) {
		return errors.New("invalid calendar support window")
	}
	if definition.Continuous && (len(definition.RegularWindows) != 0 || len(definition.ExtendedWindows) != 0) {
		return errors.New("continuous calendar cannot define split sessions")
	}
	switch strings.ToUpper(strings.TrimSpace(definition.ID)) {
	case "NSE_EQ", "NSE_FO", "BSE_EQ", "BSE_FO":
		if len(definition.RegularWindows) != 0 || len(definition.ExtendedWindows) != 0 {
			return errors.New("built-in segment requires its certified session policy")
		}
	}
	for _, windows := range [][]SessionWindow{definition.RegularWindows, definition.ExtendedWindows} {
		if len(windows) > 8 {
			return errors.New("too many daily session windows")
		}
		last := 0
		for _, span := range windows {
			if span.OpenMinute < last || span.CloseMinute <= span.OpenMinute || span.CloseMinute > 1440 {
				return errors.New("invalid or overlapping session windows")
			}
			last = span.CloseMinute
		}
	}
	if !validClock(definition.RegularOpen) || !validClock(definition.RegularClose) ||
		!validClock(definition.ExtendedOpen) || !validClock(definition.ExtendedClose) {
		return errors.New("calendar session clocks are invalid")
	}
	return nil
}

func validClock(clock Clock) bool {
	return clock.Hour >= 0 && clock.Hour <= 23 && clock.Minute >= 0 && clock.Minute <= 59
}

func NSEEquities2026() Definition {
	return Definition{
		ID:            "NSE_EQ",
		Version:       "nse-equities-2026-v1",
		Timezone:      "Asia/Kolkata",
		RegularOpen:   Clock{Hour: 9, Minute: 15},
		RegularClose:  Clock{Hour: 15, Minute: 30},
		ExtendedOpen:  Clock{Hour: 9, Minute: 15},
		ExtendedClose: Clock{Hour: 15, Minute: 30},
		SupportedFrom: "2026-01-01",
		SupportedTo:   "2027-01-01",
		ClosedDates: map[string]string{
			"2026-01-15": "Municipal Corporation Election - Maharashtra",
			"2026-01-26": "Republic Day",
			"2026-03-03": "Holi",
			"2026-03-26": "Shri Ram Navami",
			"2026-03-31": "Shri Mahavir Jayanti",
			"2026-04-03": "Good Friday",
			"2026-04-14": "Dr. Baba Saheb Ambedkar Jayanti",
			"2026-05-01": "Maharashtra Day",
			"2026-05-28": "Bakri Id",
			"2026-06-26": "Muharram",
			"2026-09-14": "Ganesh Chaturthi",
			"2026-10-02": "Mahatma Gandhi Jayanti",
			"2026-10-20": "Dussehra",
			"2026-11-10": "Diwali-Balipratipada",
			"2026-11-24": "Prakash Gurpurb Sri Guru Nanak Dev",
			"2026-12-25": "Christmas",
		},
	}
}

func BSEEquities2026() Definition {
	definition := NSEEquities2026()
	definition.ID = "BSE_EQ"
	definition.Version = "bse-equities-2026-v1"
	return definition
}

// NSE equity derivatives continue trading to 15:40 IST from 2026-08-03
// (NSE/FAOP/74467). Keep the cash-index calendar independent: the index
// spot level itself must not create fabricated post-15:30 price candles.
func NSEDerivatives2026() Definition {
	definition := NSEEquities2026()
	definition.ID = "NSE_FO"
	definition.Version = "nse-equity-derivatives-2026-v3-dec07"
	definition.RegularClose = Clock{Hour: 15, Minute: 45}
	definition.ExtendedClose = definition.RegularClose
	return definition
}

// BSE notice 20260612-9 likewise extended equity derivatives trading to
// 15:40 from 2026-08-03. Separate futures/option price from cash indices.
func BSEDerivatives2026() Definition {
	definition := BSEEquities2026()
	definition.ID = "BSE_FO"
	definition.Version = "bse-equity-derivatives-2026-v3-dec07"
	definition.RegularClose = Clock{Hour: 15, Minute: 45}
	definition.ExtendedClose = definition.RegularClose
	return definition
}

// OKXCrypto24x7 represents continuous UTC exchange trading rather than an
// NSE/BSE trading session. Windows() handles the full-day close as next midnight.
func OKXCrypto24x7() Definition {
	return Definition{
		ID: "OKX_CRYPTO_24_7", Version: "okx-crypto-utc-v1", Timezone: "UTC", Continuous: true,
		RegularOpen: Clock{0, 0}, RegularClose: Clock{23, 59},
		ExtendedOpen: Clock{0, 0}, ExtendedClose: Clock{23, 59},
		SupportedFrom: "2025-01-01", SupportedTo: "2031-01-01",
	}
}

func BitunixCrypto24x7() Definition {
	definition := OKXCrypto24x7()
	definition.ID = "BITUNIX_CRYPTO_24_7"
	definition.Version = "bitunix-crypto-utc-v1"
	return definition
}
