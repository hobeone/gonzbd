package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hobeone/gonzbd/internal/api/apitest"
	"github.com/hobeone/gonzbd/internal/buildinfo"
	"github.com/hobeone/gonzbd/internal/config"
	"github.com/hobeone/gonzbd/internal/history"
)

// TestHistoryDefault_ScriptLineButNoScriptLog pins the §10 history output for
// a job whose script ran (#908): script_line carries the stored summary, and
// script_log is present but empty, though the log is stored. SABnzbd's
// mode=history returns the line and not the log, and the log can be up to
// 512 KiB per row.
func TestHistoryDefault_ScriptLineButNoScriptLog(t *testing.T) {
	t.Parallel()
	s, repo := testHistoryServer(t)
	if err := repo.Add(t.Context(), history.Entry{
		NzoID:      "nzo-script",
		Name:       "Movie",
		Status:     "Completed",
		Completed:  time.Now(),
		ScriptLog:  []byte("working\nnotified\n"),
		ScriptLine: "notified",
	}); err != nil {
		t.Fatalf("Add: %v", err)
	}

	rr := apiGet(t, s.Handler(), "/api?mode=history&apikey="+testAPIKey)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200", rr.Code)
	}
	var resp struct {
		History struct {
			Slots []map[string]any `json:"slots"`
		} `json:"history"`
	}
	body := rr.Body.String()
	if err := json.NewDecoder(strings.NewReader(body)).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.History.Slots) != 1 {
		t.Fatalf("slots = %d, want 1; body %s", len(resp.History.Slots), body)
	}
	slot := resp.History.Slots[0]
	if got := slot["script_line"]; got != "notified" {
		t.Errorf("script_line = %v, want %q", got, "notified")
	}
	if got, ok := slot["script_log"]; !ok || got != "" {
		t.Errorf("script_log = %v (present %v), want present and empty", got, ok)
	}
}

func TestHistoryScriptLog(t *testing.T) {
	t.Parallel()
	s, repo := testHistoryServer(t)
	if err := repo.Add(t.Context(), history.Entry{
		NzoID:      "nzo-with-log",
		Name:       "Movie",
		Status:     "Completed",
		Completed:  time.Now(),
		ScriptLog:  []byte("step 1\nstep 2\n"),
		ScriptLine: "step 2",
	}); err != nil {
		t.Fatalf("Add with-log: %v", err)
	}
	if err := repo.Add(t.Context(), history.Entry{
		NzoID:     "nzo-empty-log",
		Name:      "Show",
		Status:    "Completed",
		Completed: time.Now(),
	}); err != nil {
		t.Fatalf("Add empty-log: %v", err)
	}

	t.Run("admin key returns full script_log", func(t *testing.T) {
		rr := apiGet(t, s.Handler(), "/api?mode=history_script_log&nzo_id=nzo-with-log&apikey="+testAPIKey)
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d; want 200 (%s)", rr.Code, rr.Body.String())
		}
		var resp struct {
			Status    bool   `json:"status"`
			NzoID     string `json:"nzo_id"`
			ScriptLog string `json:"script_log"`
		}
		if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if !resp.Status || resp.NzoID != "nzo-with-log" || resp.ScriptLog != "step 1\nstep 2\n" {
			t.Errorf("unexpected response: %+v", resp)
		}
	})

	t.Run("value parameter fallback works", func(t *testing.T) {
		rr := apiGet(t, s.Handler(), "/api?mode=history_script_log&value=nzo-with-log&apikey="+testAPIKey)
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d; want 200", rr.Code)
		}
		var resp struct {
			NzoID     string `json:"nzo_id"`
			ScriptLog string `json:"script_log"`
		}
		if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if resp.NzoID != "nzo-with-log" || resp.ScriptLog != "step 1\nstep 2\n" {
			t.Errorf("unexpected response: %+v", resp)
		}
	})

	t.Run("empty script_log returns empty string", func(t *testing.T) {
		rr := apiGet(t, s.Handler(), "/api?mode=history_script_log&nzo_id=nzo-empty-log&apikey="+testAPIKey)
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d; want 200", rr.Code)
		}
		var resp struct {
			Status    bool   `json:"status"`
			ScriptLog string `json:"script_log"`
		}
		if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if !resp.Status || resp.ScriptLog != "" {
			t.Errorf("unexpected response: %+v", resp)
		}
	})

	t.Run("trusted session cookie GET allowed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api?mode=history_script_log&nzo_id=nzo-with-log", nil)
		req.RemoteAddr = "127.0.0.1:54321"
		req.AddCookie(&http.Cookie{Name: "gonzbd_apikey", Value: s.SessionKey()})
		rr := httptest.NewRecorder()
		s.Handler().ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("cookie GET status = %d; want 200 (%s)", rr.Code, rr.Body.String())
		}
	})

	t.Run("nzb key forbidden", func(t *testing.T) {
		rr := apiGet(t, s.Handler(), "/api?mode=history_script_log&nzo_id=nzo-with-log&apikey="+testNZBKey)
		if rr.Code != http.StatusForbidden {
			t.Fatalf("status = %d; want 403", rr.Code)
		}
	})

	t.Run("missing auth unauthorized", func(t *testing.T) {
		rr := apiGet(t, s.Handler(), "/api?mode=history_script_log&nzo_id=nzo-with-log")
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d; want 401", rr.Code)
		}
	})

	t.Run("missing nzo_id returns 400", func(t *testing.T) {
		rr := apiGet(t, s.Handler(), "/api?mode=history_script_log&apikey="+testAPIKey)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("status = %d; want 400", rr.Code)
		}
	})

	t.Run("unknown nzo_id returns 404", func(t *testing.T) {
		rr := apiGet(t, s.Handler(), "/api?mode=history_script_log&nzo_id=does-not-exist&apikey="+testAPIKey)
		if rr.Code != http.StatusNotFound {
			t.Fatalf("status = %d; want 404", rr.Code)
		}
	})

	t.Run("history unwired returns 500", func(t *testing.T) {
		noHist := New(Options{
			Config: &config.Config{General: config.GeneralConfig{APIKey: testAPIKey}},
			Build:  buildinfo.Info{Version: "1.0.0-test"},
			App:    apitest.NopApp{},
		})
		rr := apiGet(t, noHist.Handler(), "/api?mode=history_script_log&nzo_id=nzo-with-log&apikey="+testAPIKey)
		if rr.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d; want 500", rr.Code)
		}
	})
}
