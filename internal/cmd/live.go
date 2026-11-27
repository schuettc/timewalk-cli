package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// The live file: what `timewalk watch` knows of its session's live game,
// kept in ~/.timewalk/live/<session>.json for the timewalk plugin's band
// (plugins/timewalk/hooks/band.js), which draws it above Claude Code's
// prompt. `timewalk note` keeps its note count.

// liveSide is one side of the game: its seat, deck slug and life.
type liveSide struct {
	Seat int    `json:"seat"`
	Deck string `json:"deck,omitempty"`
	Life int    `json:"life"`
}

// liveState is the live file's JSON.
type liveState struct {
	GameID   string   `json:"gameId"`
	Snapshot string   `json:"snapshot,omitempty"`
	BoardURL string   `json:"boardUrl,omitempty"`
	Claude   liveSide `json:"claude"`
	You      liveSide `json:"you"`
	// Move is whose move it is: claude or you; "" once the game is over.
	Move  string `json:"move"`
	Turn  int    `json:"turn"`
	Notes int    `json:"notes"`
	Over  bool   `json:"over"`
	// Winner, once Over: claude, you, or "" when the game named no winner.
	Winner    string    `json:"winner,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// livePath is the session's live file under dir (~/.timewalk).
func livePath(dir, session string) string {
	return filepath.Join(dir, "live", session+".json")
}

func readLive(path string) (liveState, error) {
	var s liveState
	data, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(data, &s)
	return s, err
}

// writeLive replaces the file whole, so the band never reads half of one.
func writeLive(path string, s liveState) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".live-*.json")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}
