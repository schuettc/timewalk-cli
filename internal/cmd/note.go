package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/schuettc/timewalk-cli/internal/api"
	"github.com/schuettc/timewalk-cli/internal/session"
)

const noteUsage = "usage: timewalk note <text> [--game <id>]"

// runNote keeps a note on the session's live game, or on the game --game
// names, and says where it was kept.
func runNote(args []string, out io.Writer) error {
	var game string
	var words []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--game":
			if i+1 >= len(args) || args[i+1] == "" {
				return errors.New("--game needs a game id\n" + noteUsage)
			}
			i++
			game = args[i]
		case strings.HasPrefix(a, "--game="):
			game = strings.TrimPrefix(a, "--game=")
		default:
			words = append(words, a)
		}
	}
	text := strings.TrimSpace(strings.Join(words, " "))
	if text == "" {
		return errors.New(noteUsage)
	}
	ctx := context.Background()
	token, err := authConfig().AccessToken(ctx)
	if err != nil {
		return err
	}
	s := session.FromEnv()
	n, err := api.Client{URL: apiURL(), Token: token, Session: s.ID}.LeaveNote(ctx, text, game)
	if err != nil {
		return err
	}
	where := "game " + n.GameID
	if n.Turn != nil {
		where += fmt.Sprintf(", turn %d", *n.Turn)
		if n.Decision != nil && *n.Decision != "" {
			where += ", decision " + *n.Decision
		}
	}
	fmt.Fprintf(out, "Note kept on %s.\n", where)
	if s.ID != "" {
		// The band shows the count; a file for another game is left alone.
		path := livePath(authConfig().Dir, s.ID)
		if l, err := readLive(path); err == nil && l.GameID == n.GameID {
			l.Notes = n.Count
			_ = writeLive(path, l)
		}
	}
	return nil
}
