package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLocalProfilingDisabledByDefault(t *testing.T) {
	t.Setenv("QNEXT_LOCAL_PROFILING", "")
	t.Setenv("QNEXT_LOCAL_PROFILING_TOKEN", "")
	if err := startLocalProfiling(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestLocalProfilingRejectsShortToken(t *testing.T) {
	t.Setenv("QNEXT_LOCAL_PROFILING", "1")
	t.Setenv("QNEXT_LOCAL_PROFILING_TOKEN", "short")
	if err := startLocalProfiling(context.Background()); err == nil {
		t.Fatal("opt-in with weak token must fail before listener is opened")
	}
}

func TestLocalProfilingHandlerRequiresToken(t *testing.T) {
	const token = "one-long-random-token-for-tests-123456789"
	handler := localProfilingHandler(token)
	for _, tc := range []struct {
		token  string
		method string
		status int
	}{
		{token: "", method: http.MethodGet, status: http.StatusUnauthorized},
		{token: "incorrect", method: http.MethodGet, status: http.StatusUnauthorized},
		{token: token, method: http.MethodPost, status: http.StatusMethodNotAllowed},
		{token: token, method: http.MethodGet, status: http.StatusOK},
	} {
		request := httptest.NewRequest(tc.method, "/debug/pprof/", nil)
		request.Header.Set(profilingTokenHeader, tc.token)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != tc.status {
			t.Fatalf("token=%q method=%s got %d want %d", tc.token, tc.method, recorder.Code, tc.status)
		}
	}
}

func TestLocalProfilingRuntimeEndpoints(t *testing.T) {
	const token = "one-long-random-token-for-tests-123456789"
	handler := localProfilingHandler(token)
	for _, tc := range []struct {
		path   string
		status int
		gzip   bool
	}{
		{"/debug/pprof/heap", http.StatusOK, true},
		{"/debug/pprof/mutex", http.StatusOK, true},
		{"/debug/pprof/block", http.StatusOK, true},
		{"/debug/pprof/allocs", http.StatusOK, true},
		{"/debug/pprof/goroutine?debug=1", http.StatusOK, false},
		{"/debug/pprof/profile?seconds=1", http.StatusOK, true},
		{"/debug/pprof/profile?seconds=61", http.StatusBadRequest, false},
		{"/debug/pprof/trace?seconds=-1", http.StatusBadRequest, false},
		{"/debug/pprof/heap?seconds=1", http.StatusBadRequest, false},
		{"/debug/pprof/unknown", http.StatusNotFound, false},
		{"/", http.StatusNotFound, false},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Header.Set(profilingTokenHeader, token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Fatalf("%s: got %d want %d", tc.path, rec.Code, tc.status)
		}
		if tc.gzip && !bytes.HasPrefix(rec.Body.Bytes(), []byte{0x1f, 0x8b}) {
			t.Fatalf("%s: invalid compressed profile", tc.path)
		}
	}
}
