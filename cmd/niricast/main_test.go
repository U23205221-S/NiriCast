package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/U23205221-S/NiriCast/internal/server"
)

func TestJoinInstancesIsAloneOnlyWhenNobodyElseRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "niricast.lock")
	first, alone := joinInstances(path)
	if !alone {
		t.Fatal("first instance should be alone")
	}
	second, alone := joinInstances(path)
	if alone {
		t.Fatal("second instance should see the first one")
	}
	_ = first.Close()
	third, alone := joinInstances(path)
	if alone {
		t.Fatal("third instance should see the second one after the first ended")
	}
	_ = second.Close()
	_ = third.Close()
	last, alone := joinInstances(path)
	if !alone {
		t.Fatal("locks were not released")
	}
	_ = last.Close()

	if lock, alone := joinInstances("niricast.lock"); lock != nil || alone {
		t.Fatal("lock must not be created in the working directory when XDG_RUNTIME_DIR is unset")
	}
}

func TestIsNiriCastRecognizesOnlyAnotherInstance(t *testing.T) {
	cases := []struct {
		name string
		code int
		body string
		want bool
	}{
		{"running instance", http.StatusOK, `{"encoder":"vah264enc","portal_ready":false}`, true},
		{"another JSON service", http.StatusOK, `{"status":"ok"}`, false},
		{"web page", http.StatusOK, `<html></html>`, false},
		{"error", http.StatusForbidden, `{"encoder":"vah264enc","portal_ready":false}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/status" {
					http.NotFound(w, r)
					return
				}
				w.WriteHeader(tc.code)
				fmt.Fprint(w, tc.body)
			}))
			defer ts.Close()
			if got := isNiriCast(strings.TrimPrefix(ts.URL, "http://")); got != tc.want {
				t.Fatalf("isNiriCast = %v, want %v", got, tc.want)
			}
		})
	}

	closed := httptest.NewServer(nil)
	addr := strings.TrimPrefix(closed.URL, "http://")
	closed.Close()
	if isNiriCast(addr) {
		t.Fatal("nothing listens there")
	}
}

func TestIsNiriCastRecognizesTheRealServer(t *testing.T) {
	ts := httptest.NewServer(server.New(server.Options{PairingPIN: "4829"}).Handler())
	defer ts.Close()
	if !isNiriCast(strings.TrimPrefix(ts.URL, "http://")) {
		t.Fatal("a running instance that asks for a PIN was not recognized")
	}
}
