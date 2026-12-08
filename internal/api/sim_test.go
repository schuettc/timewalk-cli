package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// simServer answers one route as given and keeps the request body it got.
func simServer(t *testing.T, method, path string, status int, body string, got *[]byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method || r.URL.Path != path {
			http.Error(w, "wrong request: "+r.Method+" "+r.URL.Path, http.StatusTeapot)
			return
		}
		if path != "/seasons" && r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "no bearer token", http.StatusTeapot)
			return
		}
		if got != nil {
			*got, _ = io.ReadAll(r.Body)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestStartSimGameSendsTheGameAndAnswersItsID(t *testing.T) {
	var got []byte
	srv := simServer(t, "POST", "/sim/games", 201, `{"gameId":"20261208T1000Z-aaaaaa"}`, &got)
	seed := 7
	models := []string{"claude-opus-5-5", "claude-opus-5-5"}
	id, err := SimClient{URL: srv.URL, Token: "tok"}.StartSimGame(context.Background(), SimGameInput{
		Snapshot: "extended-oath-trix", ClaudeDeck: "oath", PlayerDeck: "trix", Seed: &seed, RanBy: "runner:j-abc123",
		Sessions: []string{"s1", "s2"}, Models: &models,
	})
	if err != nil || id != "20261208T1000Z-aaaaaa" {
		t.Fatalf("id = %q, err = %v", id, err)
	}
	var body map[string]any
	if err := json.Unmarshal(got, &body); err != nil {
		t.Fatal(err)
	}
	if body["ranBy"] != "runner:j-abc123" || body["seed"] != 7.0 || len(body["sessions"].([]any)) != 2 || len(body["models"].([]any)) != 2 {
		t.Fatalf("body = %s", got)
	}
}

func TestStartSimGameSaysWhenTheQuotaIsFull(t *testing.T) {
	srv := simServer(t, "POST", "/sim/games", 409, `{"error":"all game servers are in use; try again in a few minutes"}`, nil)
	_, err := SimClient{URL: srv.URL, Token: "tok"}.StartSimGame(context.Background(), SimGameInput{})
	var q *QuotaFull
	if !errors.As(err, &q) || q.Message != "all game servers are in use; try again in a few minutes" {
		t.Fatalf("err = %v", err)
	}
}

func TestStartSimGameRefusalsCarryTheAPIsWords(t *testing.T) {
	srv := simServer(t, "POST", "/sim/games", 400, `{"error":"playerDeck burn is not a deck of extended-oath-trix"}`, nil)
	_, err := SimClient{URL: srv.URL, Token: "tok"}.StartSimGame(context.Background(), SimGameInput{})
	var bad *SimRefused
	if !errors.As(err, &bad) || bad.Message != "playerDeck burn is not a deck of extended-oath-trix" {
		t.Fatalf("err = %v", err)
	}
	srv = simServer(t, "POST", "/sim/games", 403, `{"error":"only a contributor on the writers list may run simulated games"}`, nil)
	_, err = SimClient{URL: srv.URL, Token: "tok"}.StartSimGame(context.Background(), SimGameInput{})
	if r, ok := IsRefused(err); !ok || r.Status != 403 {
		t.Fatalf("err = %v", err)
	}
}

func TestSimGameAnswersWhereTheGameStands(t *testing.T) {
	srv := simServer(t, "GET", "/sim/games/20261208T1000Z-aaaaaa", 200, `{"gameId":"20261208T1000Z-aaaaaa","state":"over","finished":true,"winner":2}`, nil)
	g, err := SimClient{URL: srv.URL, Token: "tok"}.SimGame(context.Background(), "20261208T1000Z-aaaaaa")
	if err != nil || g.State != "over" || g.Finished == nil || !*g.Finished || g.Winner == nil || *g.Winner != 2 {
		t.Fatalf("g = %+v, err = %v", g, err)
	}
	srv = simServer(t, "GET", "/sim/games/x", 404, `{"error":"no sim game x"}`, nil)
	if _, err := (SimClient{URL: srv.URL, Token: "tok"}).SimGame(context.Background(), "x"); !errors.Is(err, ErrNoSimGame) {
		t.Fatalf("err = %v", err)
	}
}

func TestSeasonsAndADecksPlaybook(t *testing.T) {
	srv := simServer(t, "GET", "/seasons", 200, `{"seasons":[{"snapshot":"extended-oath-trix","name":null,"title":"2001–2002","format":"extended","site":"s","reference":"r","tagline":null,"start":"2001-10-01","decks":[{"slug":"oath","title":"Oath"},{"slug":"trix","title":"Trix"}]}]}`, nil)
	seasons, err := SimClient{URL: srv.URL}.Seasons(context.Background())
	if err != nil || len(seasons) != 1 || seasons[0].Snapshot != "extended-oath-trix" || len(seasons[0].Decks) != 2 || seasons[0].Decks[1].Slug != "trix" {
		t.Fatalf("seasons = %+v, err = %v", seasons, err)
	}
	srv = simServer(t, "GET", "/seasons/extended-oath-trix/oath", 200, `{"season":{"snapshot":"extended-oath-trix","name":null,"title":"t","format":"extended","site":"s","reference":"r","tagline":null,"start":"2001-10-01"},"slug":"oath","title":"Oath","role":null,"source":null,"decklist":null,"prose":null,"playbook":"# Oath\nAttack.","you":{}}`, nil)
	p, err := SimClient{URL: srv.URL, Token: "tok"}.Playbook(context.Background(), "extended-oath-trix", "oath")
	if err != nil || p != "# Oath\nAttack." {
		t.Fatalf("playbook = %q, err = %v", p, err)
	}
}
