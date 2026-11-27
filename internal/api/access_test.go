package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func accessServer(t *testing.T, status int, header map[string]string, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/games/live/access" || r.URL.Query().Get("session") != "s1" || r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "wrong request: "+r.URL.String()+" "+r.Header.Get("Authorization"), http.StatusTeapot)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		for k, v := range header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestLiveGameAccessAnswersTheGamesAccess(t *testing.T) {
	srv := accessServer(t, 200, nil, `{"gameId":"20261127T1000Z-55cd14","endpoint":"https://mvm-1.example","seat":1,"token":"mvm","expiresAt":"2026-11-27T11:00:00Z","boardUrl":"https://play.timewalk.gg/g/20261127T1000Z-55cd14","state":"running"}`)
	a, err := AccessClient{URL: srv.URL, Token: "tok"}.LiveGameAccess(context.Background(), "s1")
	if err != nil {
		t.Fatal(err)
	}
	if a.GameId != "20261127T1000Z-55cd14" || a.Seat != 1 || a.Token != "mvm" || a.State != "running" ||
		!a.ExpiresAt.Equal(time.Date(2026, 11, 27, 11, 0, 0, 0, time.UTC)) {
		t.Fatalf("access = %+v", a)
	}
}

func TestLiveGameAccessSaysWhenThereIsNoLiveGame(t *testing.T) {
	srv := accessServer(t, 404, nil, `{"error":"no live game"}`)
	_, err := AccessClient{URL: srv.URL, Token: "tok"}.LiveGameAccess(context.Background(), "s1")
	if !errors.Is(err, ErrNoLiveGame) {
		t.Fatalf("err = %v", err)
	}
}

func TestLiveGameAccessSaysHowLongToWaitWhileStarting(t *testing.T) {
	srv := accessServer(t, 503, map[string]string{"Retry-After": "4"}, `{"error":"starting"}`)
	_, err := AccessClient{URL: srv.URL, Token: "tok"}.LiveGameAccess(context.Background(), "s1")
	var s *GameStarting
	if !errors.As(err, &s) || s.RetryAfter != 4*time.Second {
		t.Fatalf("err = %v", err)
	}
}

func TestLiveGameAccessRefusalCarriesTheStatus(t *testing.T) {
	srv := accessServer(t, 403, nil, `{"error":"not on the writers list"}`)
	_, err := AccessClient{URL: srv.URL, Token: "tok"}.LiveGameAccess(context.Background(), "s1")
	r, ok := IsRefused(err)
	if !ok || r.Status != 403 || r.Message != "not on the writers list" {
		t.Fatalf("err = %v", err)
	}
}
