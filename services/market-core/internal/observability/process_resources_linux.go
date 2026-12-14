//go:build linux

package observability

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Numeric process-only evidence; nil denotes unavailable, never fabricated zero.
// Cache across feed-status consumers without a polling goroutine or tick-path I/O.
var resourceCache struct {
	sync.Mutex
	at    time.Time
	value ProcessResources
}

func currentProcessResources() *ProcessResources {
	resourceCache.Lock()
	defer resourceCache.Unlock()
	now := time.Now()
	if resourceCache.at.IsZero() || now.Sub(resourceCache.at) >= 10*time.Second {
		resourceCache.value = sampleProcessResources(now)
		resourceCache.at = now
	}
	value := resourceCache.value
	return &value
}

func sampleProcessResources(now time.Time) ProcessResources {
	out := ProcessResources{AtMS: now.UnixMilli(), Goroutines: runtime.NumGoroutine()}
	var usage syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &usage) == nil {
		us := uint64(usage.Utime.Sec)*1000000 + uint64(usage.Utime.Usec) + uint64(usage.Stime.Sec)*1000000 + uint64(usage.Stime.Usec)
		out.CPUTimeUS = &us
	}
	if status, err := os.ReadFile("/proc/self/status"); err == nil {
		if kb := resourceValue(string(status), "VmRSS:", "kB"); kb != nil && *kb <= ^uint64(0)/1024 {
			bytes := *kb * 1024
			out.RSSBytes = &bytes
		}
	}
	if io, err := os.ReadFile("/proc/self/io"); err == nil {
		out.ReadBytes = resourceValue(string(io), "read_bytes:", "")
		out.WriteBytes = resourceValue(string(io), "write_bytes:", "")
	}
	return out
}

func resourceValue(raw, key, unit string) *uint64 {
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != key {
			continue
		}
		if (unit == "" && len(fields) != 2) || (unit != "" && (len(fields) != 3 || fields[2] != unit)) {
			return nil
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err == nil {
			return &value
		}
		return nil
	}
	return nil
}
