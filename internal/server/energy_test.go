package server_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lancewilhelm/ai-ledger/internal/archive"
	"github.com/lancewilhelm/ai-ledger/internal/energy"
	"github.com/lancewilhelm/ai-ledger/internal/pricing"
	"github.com/lancewilhelm/ai-ledger/internal/protocol"
	"github.com/lancewilhelm/ai-ledger/internal/server"
	"github.com/lancewilhelm/ai-ledger/internal/store"
)

func TestEnergySettingsAPI(t *testing.T) {
	dir := t.TempDir()
	st, err := store.OpenSQLite(filepath.Join(dir, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	arch, err := archive.New(filepath.Join(dir, "archive"), true)
	if err != nil {
		t.Fatal(err)
	}
	srv := server.New(server.Config{AdminToken: "secret"}, st, arch, pricing.NewCalculator())
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	send := func(method, token, body string) int {
		t.Helper()
		req, err := http.NewRequest(method, ts.URL+"/api/admin/energy", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode
	}

	for _, c := range []struct {
		method, token, body string
		want                int
	}{
		{"PUT", "", `{"small_scale":0.3}`, http.StatusUnauthorized},
		{"PUT", "secret", `{"small_scale":-1}`, http.StatusBadRequest},
		{"PUT", "secret", `{"low":{"output_per_m":99999}}`, http.StatusBadRequest},
		{"PUT", "secret", `{"small_scale":0.3}`, http.StatusOK},
	} {
		if got := send(c.method, c.token, c.body); got != c.want {
			t.Fatalf("%s %s = %d, want %d", c.method, c.body, got, c.want)
		}
	}

	want := energy.DefaultSettings()
	want.SmallScale = 0.3
	if got := getJSON[protocol.EnergySettingsResponse](t, ts.URL+"/api/energy"); !got.Customized || got.Settings != want {
		t.Fatalf("after save: %+v", got)
	}
	if got := send("DELETE", "secret", ""); got != http.StatusOK {
		t.Fatalf("reset = %d", got)
	}
	if got := getJSON[protocol.EnergySettingsResponse](t, ts.URL+"/api/energy"); got.Customized || got.Settings != got.Defaults {
		t.Fatalf("after reset: %+v", got)
	}
}
