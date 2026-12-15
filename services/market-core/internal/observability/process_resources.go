package observability

// ProcessResources reports bounded numeric process evidence. Missing values
// mean unavailable; cumulative CPU and I/O require two same-process samples.
type ProcessResources struct {
	AtMS       int64   `json:"at_ms"`
	CPUTimeUS  *uint64 `json:"cpu_time_us,omitempty"`
	RSSBytes   *uint64 `json:"rss_bytes,omitempty"`
	ReadBytes  *uint64 `json:"read_bytes,omitempty"`
	WriteBytes *uint64 `json:"write_bytes,omitempty"`
	Goroutines int     `json:"goroutines"`
}
