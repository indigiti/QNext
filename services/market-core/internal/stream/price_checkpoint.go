package stream

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/pipeline"
	"github.com/indigiti/QNext/services/market-core/internal/research"
)

const checkpointMaxBytes = 64 * 1024 * 1024

type priceCheckpoint struct {
	Version    string
	Instrument string
	Cursor     research.SynPlusReplayCursor
	Initial    uint64
	Sequence   uint64
	LastPrice  time.Time
	Pipeline   json.RawMessage
	Bars       map[string]domain.Bar
}

type checkpointEnvelope struct {
	Payload json.RawMessage
	Digest  string
}

type priceReplay struct {
	engine     *candle.Engine
	canonical  *pipeline.Pipeline
	replayed   map[string]domain.Bar
	lastPrice  time.Time
	sequence   uint64
	count      int
	checkpoint []byte
	used       bool
}

// Bind persisted recurrence state to an exact clean source revision. A
// binary without build provenance uses the full authoritative replay.
func checkpointVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	var revision, modified string
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			modified = setting.Value
		}
	}
	if revision == "" || modified != "false" {
		return ""
	}
	return "QNEXT.SYNPLUS.PRICE.CHECKPOINT/1:" + revision
}

func checkpointPath(root, id string) string {
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(root, "recovery", "synplus", hex.EncodeToString(sum[:])+".json")
}

func readPriceCheckpoint(path string) (priceCheckpoint, error) {
	var state priceCheckpoint
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return state, errors.New("checkpoint missing or unsafe")
	}
	file, err := os.Open(path)
	if err != nil {
		return state, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > checkpointMaxBytes || info.Mode().Perm()&0077 != 0 {
		return state, errors.New("invalid checkpoint file")
	}
	raw, err := io.ReadAll(io.LimitReader(file, checkpointMaxBytes+1))
	if err != nil || len(raw) > checkpointMaxBytes {
		return state, errors.New("checkpoint read exceeds budget")
	}
	var envelope checkpointEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return state, err
	}
	sum := sha256.Sum256(envelope.Payload)
	if hex.EncodeToString(sum[:]) != envelope.Digest {
		return state, errors.New("checkpoint checksum mismatch")
	}
	if err := json.Unmarshal(envelope.Payload, &state); err != nil {
		return priceCheckpoint{}, err
	}
	return state, nil
}

func savePriceCheckpoint(path string, payload []byte) error {
	if len(payload) == 0 || len(payload) > checkpointMaxBytes-1024 {
		return errors.New("checkpoint payload outside budget")
	}
	sum := sha256.Sum256(payload)
	raw, err := json.Marshal(checkpointEnvelope{Payload: payload, Digest: hex.EncodeToString(sum[:])})
	if err != nil || len(raw) > checkpointMaxBytes {
		return errors.New("checkpoint envelope outside budget")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || resolved != dir {
		return errors.New("unsafe checkpoint directory")
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return errors.New("checkpoint directory is not private")
	}
	temp, err := os.CreateTemp(dir, ".checkpoint-")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	n, err := temp.Write(raw)
	if err == nil && n != len(raw) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = temp.Sync()
	}
	if err = errors.Join(err, temp.Close()); err != nil {
		return err
	}
	if err := os.Rename(temp.Name(), path); err != nil {
		return err
	}
	directory, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

func rememberPriceBars(replayed map[string]domain.Bar, bars []domain.Bar) {
	for _, bar := range bars {
		duration, err := candle.ParseTimeframe(bar.Timeframe)
		if err == nil && duration <= 24*time.Hour {
			replayed[bar.Key()] = bar
		}
	}
}

func recoverPriceReplay(root, id string, frames []string, through time.Time, initial uint64, version string) (priceReplay, error) {
	// A checkpoint is a cache of price-only recurrence state, not an
	// authority. On any incompatibility discard the complete candidate.
	path := checkpointPath(root, id)
	var saved *priceCheckpoint
	if version != "" {
		if state, err := readPriceCheckpoint(path); err == nil && state.Version == version &&
			state.Instrument == id && state.Initial == initial && state.Cursor.Complete &&
			state.Cursor.Count >= 0 && state.Cursor.Count <= 86400 &&
			state.Sequence == initial+uint64(state.Cursor.Count) && !state.LastPrice.After(state.Cursor.Through) &&
			len(state.Bars) <= 100000 {
			saved = &state
		}
	}
	for {
		out := priceReplay{engine: candle.New("candle-v2-session-aligned-shadow"),
			replayed: make(map[string]domain.Bar), sequence: initial}
		canonical, err := pipeline.New(out.engine, nil, frames)
		if err != nil {
			return priceReplay{}, err
		}
		out.canonical = canonical
		var prior *research.SynPlusReplayCursor
		if saved != nil {
			valid := saved.Bars != nil
			for key, bar := range saved.Bars {
				if key != bar.Key() || bar.InstrumentID != id || bar.Volume != 0 {
					valid = false
					break
				}
			}
			if valid && canonical.RestorePriceRecoveryState(id, saved.Pipeline) == nil {
				prior = &saved.Cursor
				out.replayed, out.lastPrice, out.sequence = saved.Bars, saved.LastPrice, saved.Sequence
				out.used = true
			} else {
				saved = nil
				continue
			}
		}
		cursor, err := research.ReplaySynPlusDayFrom(root, id, through, prior, func(snapshot research.SynPlusSnapshot) error {
			at := time.UnixMilli(snapshot.SnapshotAtMS).UTC()
			out.sequence++
			tick := domain.Tick{InstrumentID: id, Provider: "qnext-syn-plus-shadow",
				Price: snapshot.Value, EventTime: at, ReceivedTime: at, Sequence: out.sequence,
				Quality: domain.QualityGood, SyntheticVersion: snapshot.Version, SourceExpiry: snapshot.Expiry}
			out.engine.ObserveSourceExpiry(tick)
			if !out.engine.InInstrumentSession(id, at) {
				return nil
			}
			bars, err := canonical.ApplyTick(tick)
			if err != nil {
				return err
			}
			rememberPriceBars(out.replayed, bars)
			out.lastPrice = at
			return nil
		})
		if err != nil {
			if saved != nil {
				log.Printf("SYN+ recovery checkpoint rejected; replaying authoritative journal")
				saved = nil
				continue
			}
			return priceReplay{}, err
		}
		out.count = cursor.Count
		if version != "" && cursor.Complete && cursor.Count > 0 && len(out.replayed) <= 100000 {
			// Capture BEFORE session-close finalization, volume overlays and
			// durable history substitution. All are repeated on every restart.
			if state, err := canonical.MarshalPriceRecoveryState(id); err == nil {
				payload, err := json.Marshal(priceCheckpoint{Version: version, Instrument: id, Cursor: cursor,
					Initial: initial, Sequence: out.sequence, LastPrice: out.lastPrice, Pipeline: state, Bars: out.replayed})
				if err == nil && len(payload) <= checkpointMaxBytes-1024 {
					out.checkpoint = payload
				}
			}
		}
		return out, nil
	}
}
