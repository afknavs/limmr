package main

import (
	"context"
	"errors"
	"limmr/internal/hub"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"limmr/internal/health"
	"limmr/internal/startup"
)

// Exercise the authenticated startup ping through the watchdog's HTTP client.
type startupTransport struct{ http.Handler }

func (p startupTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	return w.Result(), nil
}

func TestStartupProgressKeepsWatchdogAliveUntilStall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stages := startup.New(18800, "fixture-control", "fixture-status", nil)
		transport := http.DefaultTransport
		http.DefaultTransport = startupTransport{stages}
		defer func() { http.DefaultTransport = transport }()
		exits := make(chan int, 1)
		watchdog := health.Watchdog{Home: t.TempDir(), URL: "http://127.0.0.1:18800", Token: "fixture-control", Beat: stages.LastBeat, Interval: 10 * time.Millisecond, Limit: 60 * time.Millisecond, Exit: func(code int) { exits <- code }}
		go watchdog.Run(t.Context())
		for _, stage := range []string{"first", "second", "third", "fourth"} {
			err := stages.Step(stage, func() error { time.Sleep(25 * time.Millisecond); return nil })
			if err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		select {
		case code := <-exits:
			t.Fatalf("watchdog exited %d during progressing startup", code)
		default:
		}
		err := stages.Step("stalled", func() error {
			select {
			case code := <-exits:
				if code != 75 {
					t.Fatalf("watchdog exit %d", code)
				}
			case <-time.After(100 * time.Millisecond):
				t.Fatal("watchdog missed stalled startup")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}

func TestMaintenanceSkipsTicksWhileGateIsHeld(t *testing.T) {
	var gate sync.RWMutex
	var pass maintenancePass
	runs := 0
	work := func() { gate.RLock(); defer gate.RUnlock(); runs++ }
	gate.Lock()
	pass.tryStart(work)
	pass.tryStart(work)
	gate.Unlock()
	pass.workers.Wait()
	if runs != 1 {
		t.Fatalf("blocked pass queued extra work: %d runs", runs)
	}
	pass.tryStart(work)
	pass.workers.Wait()
	if runs != 2 {
		t.Fatalf("next tick missed: %d runs", runs)
	}
}

func TestCanceledStartupSkipsNextMigration(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r, err := hub.OpenBase(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var entered []string
	step := startup.Stepper(func(name string, work func() error) error {
		entered = append(entered, name)
		err := work()
		cancel()
		return err
	}).WithContext(ctx)
	if err := r.MigrateSteps(step, nil); !errors.Is(err, context.Canceled) || len(entered) != 1 {
		t.Fatalf("stages after cancellation: %v, %v", entered, err)
	}
}
