package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPprofIsOffByDefault pins the hardening: profiling is an operator
// opt-in. The monitor port is commonly published for Prometheus scraping, so
// a default-on pprof would expose goroutine stacks and heap contents to
// anything that can reach it.
func TestPprofIsOffByDefault(t *testing.T) {
	srv, err := NewServer(&Options{Name: "test", ServicePort: 1, MonitorPort: 2})
	require.NoError(t, err)
	cs := srv.(*commonServer)
	cs.initMonitor()

	rec := httptest.NewRecorder()
	cs.monitorMux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil))
	assert.Equal(t, http.StatusNotFound, rec.Code, "pprof must not be registered unless enabled")

	rec = httptest.NewRecorder()
	cs.monitorMux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	assert.Equal(t, http.StatusOK, rec.Code, "metrics stay available")

	rec = httptest.NewRecorder()
	cs.monitorMux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	assert.Equal(t, http.StatusOK, rec.Code, "health stays available")
}

// TestPprofEnabledWhenRequested keeps the operator escape hatch working.
func TestPprofEnabledWhenRequested(t *testing.T) {
	srv, err := NewServer(&Options{Name: "test", ServicePort: 1, MonitorPort: 2, EnablePprof: true})
	require.NoError(t, err)
	cs := srv.(*commonServer)
	cs.initMonitor()

	rec := httptest.NewRecorder()
	cs.monitorMux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
}
