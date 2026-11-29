package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/schuettc/timewalk-cli/internal/api"
	"github.com/schuettc/timewalk-cli/internal/auth"
	"github.com/schuettc/timewalk-cli/internal/review"
)

const reviewUsage = "usage: timewalk games review [<id>...] [--folder <dir>] [--model <m>] [--max-budget-usd <n>]"

const reviewDetail = reviewUsage + `

Reviews finished games: a claude -p run (claude from the PATH, or CLAUDE_BIN,
on the Claude account signed in here; about $1 to $1.6 a game) reads the
game's record, both playbooks and the player's notes, and its review.json
and review.md are uploaded with the game. Only a finished game (a winner or
a draw) is reviewed.

With no ids it reviews every finished game with no review that this account
may fetch: every hosted game for a runner, and the games it recorded; with
ids, just those (again, when one has a review: the new one replaces it).
Each game is fetched into ~/.timewalk/review/<id>/, reviewed and uploaded,
and its folder removed; a game reviewed but not uploaded keeps its folder and
is uploaded on the next run without a second review. A game whose review
fails is left for the next run, and the command exits 1. One run at a time.

--folder reviews a game's folder on disk (just match's) and writes the review
into it, uploading nothing and needing no sign-in. --model names the
reviewer's model (default ` + review.DefaultModel + `); --max-budget-usd caps one
review's cost.`

// reviewSearch finds every finished game with no review that the signed-in
// account may fetch: game_files gives a runner any hosted game (a person in
// seat 2) and every account the games it recorded itself.
func reviewSearch(userID string) string {
	return "SELECT game_id FROM games WHERE finished = true AND review_model IS NULL " +
		"AND game_id NOT IN (SELECT DISTINCT game_id FROM reviews) " +
		"AND (seat2_label LIKE 'person:%' OR recorded_by = '" + strings.ReplaceAll(userID, "'", "''") + "') " +
		"ORDER BY game_id"
}

var gameIDPattern = regexp.MustCompile(`^[0-9A-Za-z-]+$`)

type reviewArgs struct {
	ids    []string
	folder string
	model  string
	budget *float64
	help   bool
}

func parseReviewArgs(args []string) (reviewArgs, error) {
	a := reviewArgs{model: review.DefaultModel}
	value := func(i *int, name string) (string, error) {
		if *i+1 >= len(args) || strings.HasPrefix(args[*i+1], "--") {
			return "", fmt.Errorf("%s needs a value\n%s", name, reviewUsage)
		}
		*i++
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, inline, hasInline := strings.Cut(arg, "=")
		var v string
		var err error
		switch name {
		case "-h", "--help":
			a.help = true
			continue
		case "--folder", "--model", "--max-budget-usd":
			if hasInline {
				v = inline
			} else if v, err = value(&i, name); err != nil {
				return a, err
			}
		default:
			if strings.HasPrefix(arg, "-") {
				return a, fmt.Errorf("unknown argument %q\n%s", arg, reviewUsage)
			}
			if !gameIDPattern.MatchString(arg) {
				return a, fmt.Errorf("%q is not a game id\n%s", arg, reviewUsage)
			}
			if !slices.Contains(a.ids, arg) {
				a.ids = append(a.ids, arg)
			}
			continue
		}
		switch name {
		case "--folder":
			a.folder = v
		case "--model":
			a.model = v
		case "--max-budget-usd":
			n, err := strconv.ParseFloat(v, 64)
			if err != nil || n <= 0 {
				return a, fmt.Errorf("--max-budget-usd takes a number of dollars, not %q", v)
			}
			a.budget = &n
		}
	}
	if a.folder != "" && len(a.ids) > 0 {
		return a, fmt.Errorf("--folder reviews one folder, with no game ids\n%s", reviewUsage)
	}
	return a, nil
}

func claudeBin() string {
	if b := os.Getenv("CLAUDE_BIN"); b != "" {
		return b
	}
	return "claude"
}

func costOf(r *review.Result) string {
	if r == nil || r.CostUSD == nil {
		return ""
	}
	return fmt.Sprintf(" ($%.2f)", *r.CostUSD)
}

// reviewFolder is `games review --folder`: the review written into the folder,
// nothing uploaded.
func reviewFolder(a reviewArgs, out io.Writer) error {
	ctx, stop := signalContext()
	defer stop()
	res, err := review.Run(ctx, review.Options{
		Dir: a.folder, ClaudeBin: claudeBin(), Model: a.model, MaxBudgetUSD: a.budget, Log: func(string) {},
	})
	if err != nil {
		return fmt.Errorf("no review of %s: %w", a.folder, err)
	}
	fmt.Fprintf(out, "Game %s reviewed into %s%s.\n", gameIDIn(a.folder), a.folder, costOf(res))
	return nil
}

func gameIDIn(dir string) string {
	var g struct {
		ID string `json:"id"`
	}
	if b, err := os.ReadFile(filepath.Join(dir, "game.json")); err == nil && json.Unmarshal(b, &g) == nil && g.ID != "" {
		return g.ID
	}
	return filepath.Base(dir)
}

// lastLine is an error's last line, for one line per game.
func lastLine(err error) string {
	s := strings.TrimSpace(err.Error())
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return s
}

// gamesReview is `games review` against the store: the games named, or every
// finished game with no review, each fetched, reviewed and uploaded.
func gamesReview(ctx context.Context, c api.Client, a reviewArgs, out io.Writer) error {
	state := authConfig().Dir
	work := filepath.Join(state, "review")
	if err := os.MkdirAll(work, 0o700); err != nil {
		return err
	}
	release, err := lockReview(state)
	if err != nil {
		return err
	}
	defer release()

	ids := a.ids
	if len(ids) == 0 {
		res, _, err := c.SearchGames(ctx, reviewSearch(auth.Subject(c.Token)))
		if err != nil {
			return fmt.Errorf("the search for games with no review failed: %w", err)
		}
		for _, row := range res.Rows {
			if p := row["game_id"]; p != nil && !slices.Contains(ids, *p) {
				ids = append(ids, *p)
			}
		}
		if len(ids) == 0 {
			fmt.Fprintln(out, "No finished game is waiting for a review.")
			return nil
		}
	}
	games := "games"
	if len(ids) == 1 {
		games = "game"
	}
	fmt.Fprintf(out, "Reviewing %d %s with %s (about $1 to $1.6 each).\n", len(ids), games, a.model)
	failed := 0
	for _, id := range ids {
		if !gameIDPattern.MatchString(id) {
			fmt.Fprintf(out, "%s: skipped: not a game id\n", id)
			failed++
			continue
		}
		line, ok := reviewOne(ctx, c, a, filepath.Join(work, id), id)
		fmt.Fprintf(out, "%s: %s\n", id, line)
		if !ok {
			failed++
		}
		if ctx.Err() != nil {
			return fmt.Errorf("stopped: %w", ctx.Err())
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d %s not reviewed and uploaded; run timewalk games review again to retry", failed, len(ids), games)
	}
	return nil
}

// reviewOne fetches, reviews and uploads one game, keeping its folder in
// game/folder until the upload is done; it says what happened in one line.
func reviewOne(ctx context.Context, c api.Client, a reviewArgs, game, id string) (string, bool) {
	dir := filepath.Join(game, "folder")
	earlier := false
	notes := 0
	var res *review.Result
	if _, err := os.Stat(filepath.Join(dir, "review.json")); err == nil {
		earlier = true
	} else {
		if err := os.RemoveAll(dir); err != nil {
			return "skipped: " + err.Error(), false
		}
		if err := gamesFetch(ctx, c, []string{id, dir}, io.Discard); err != nil {
			return "skipped: fetch failed: " + lastLine(err), false
		}
		var show bytes.Buffer
		if err := gamesShow(ctx, c, []string{id, "--json"}, &show); err != nil {
			return "skipped: its notes could not be read: " + lastLine(err), false
		}
		var shown struct {
			Notes []review.Note `json:"notes"`
		}
		if err := json.Unmarshal(show.Bytes(), &shown); err != nil {
			return "skipped: its notes could not be read: " + err.Error(), false
		}
		notes = len(shown.Notes)
		res, err = review.Run(ctx, review.Options{
			Dir: dir, ClaudeBin: claudeBin(), Model: a.model, MaxBudgetUSD: a.budget, Notes: shown.Notes, Log: func(string) {},
		})
		if err != nil {
			_ = os.Remove(filepath.Join(dir, "review.json"))
			if errors.Is(err, review.ErrUnfinished) {
				return "skipped: unfinished, so it gets no review", false
			}
			return "review failed: " + lastLine(err), false
		}
	}
	if err := gamesUpload(ctx, c, []string{dir}, io.Discard); err != nil {
		return "reviewed, not uploaded (the next run uploads it): " + lastLine(err), false
	}
	_ = os.RemoveAll(game)
	if earlier {
		return "uploaded the review an earlier run made", true
	}
	word := "notes"
	if notes == 1 {
		word = "note"
	}
	return fmt.Sprintf("reviewed with %d %s and uploaded%s", notes, word, costOf(res)), true
}

// lockReview holds ~/.timewalk/review/.lock for one run, or says another run
// holds it.
func lockReview(state string) (func(), error) {
	path := filepath.Join(state, "review", ".lock")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := tryLock(f); err != nil {
		f.Close()
		return nil, fmt.Errorf("another `timewalk games review` is running (it holds %s): this one stops", path)
	}
	return func() {
		_ = unlock(f)
		f.Close()
	}, nil
}
