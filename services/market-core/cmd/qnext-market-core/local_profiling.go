package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"runtime"
	"runtime/pprof"
	"runtime/trace"
	"strconv"
	"strings"
	"time"
)

const profilingAddress = "127.0.0.1:18081"
const profilingTokenHeader = "X-QNext-Profiling-Token"

// The profiling listener is never registered on the public market API mux.
// Both a long secret and an explicit opt-in are required. It only binds to
// loopback; do not reverse-proxy this port into public /qnext routes.
func startLocalProfiling(ctx context.Context) error {
	if strings.TrimSpace(os.Getenv("QNEXT_LOCAL_PROFILING")) != "1" {
		return nil
	}
	token := strings.TrimSpace(os.Getenv("QNEXT_LOCAL_PROFILING_TOKEN"))
	if len(token) < 24 {
		return errors.New("QNEXT_LOCAL_PROFILING_TOKEN must contain at least 24 characters when profiling is enabled")
	}
	listener, err := net.Listen("tcp", profilingAddress)
	if err != nil {
		return err
	}
	handler := localProfilingHandler(token)
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	// Keep sampling overhead fully disabled unless the operator opts in.
	runtime.SetMutexProfileFraction(5)
	runtime.SetBlockProfileRate(10_000_000)
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
		runtime.SetMutexProfileFraction(0)
		runtime.SetBlockProfileRate(0)
	}()
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("local profiling server stopped: %v", err)
		}
	}()
	log.Printf("QNext local profiling enabled on %s (loopback only)", profilingAddress)
	return nil
}

func localProfilingHandler(token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		provided := r.Header.Get(profilingTokenHeader)
		if len(provided) != len(token) || subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		serveLocalProfile(w, r)
	})
}

// Use the runtime's native profile encoders, without the generic HTTP
// profiling package's HTML, delta merger or default-mux registrations.
// Keep all diagnostic access behind the existing loopback/token guard.
func serveLocalProfile(w http.ResponseWriter, r *http.Request) {
	name, ok := strings.CutPrefix(r.URL.Path, "/debug/pprof/")
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	switch name {
	case "":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		for _, p := range pprof.Profiles() {
			fmt.Fprintln(w, p.Name())
		}
		fmt.Fprintln(w, "profile\ntrace\ncmdline\nsymbol")
	case "cmdline":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, strings.Join(os.Args, "\x00"))
	case "symbol":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "num_symbols: 1")
		for _, raw := range strings.Split(r.URL.RawQuery, "+") {
			pc, err := strconv.ParseUint(raw, 0, 64)
			if err == nil {
				if fn := runtime.FuncForPC(uintptr(pc)); fn != nil {
					fmt.Fprintf(w, "%#x %s\n", pc, fn.Name())
				}
			}
		}
	case "profile", "trace":
		seconds := 30
		start, stop := pprof.StartCPUProfile, pprof.StopCPUProfile
		if name == "trace" {
			seconds = 1
			start, stop = trace.Start, trace.Stop
		}
		if value := r.URL.Query().Get("seconds"); value != "" {
			n, err := strconv.Atoi(value)
			if err != nil || n < 1 || n > 60 {
				http.Error(w, "seconds must be between 1 and 60", http.StatusBadRequest)
				return
			}
			seconds = n
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		if err := start(w); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		defer stop()
		timer := time.NewTimer(time.Duration(seconds) * time.Second)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-r.Context().Done():
		}
	default:
		p := pprof.Lookup(name)
		if p == nil {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if q.Has("seconds") {
			http.Error(w, "delta profiles unsupported; capture two snapshots", http.StatusBadRequest)
			return
		}
		debug, _ := strconv.Atoi(q.Get("debug"))
		if debug < 0 || debug > 2 {
			http.Error(w, "debug must be between 0 and 2", http.StatusBadRequest)
			return
		}
		if name == "heap" && q.Get("gc") == "1" {
			runtime.GC()
		}
		if debug > 0 {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		} else {
			w.Header().Set("Content-Type", "application/octet-stream")
		}
		if err := p.WriteTo(w, debug); err != nil {
			log.Printf("local profile %s: %v", name, err)
		}
	}
}
