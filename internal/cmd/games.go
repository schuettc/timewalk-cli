package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/schuettc/timewalk-cli/internal/api"
	"github.com/schuettc/timewalk-cli/internal/auth"
)

const gamesUsage = `usage:
  timewalk games upload <folder>
  timewalk games search <sql> [--json]
  timewalk games show <id> [--json]
  timewalk games keep <id> <numbers> --by <login>
  timewalk games fetch <id> <folder>
  timewalk games review [<id>...] [--folder <dir>] [--model <m>] [--max-budget-usd <n>]`

// putClient PUTs files to their presigned links. It never carries the bearer
// token: the link's signature is the whole authority.
var putClient = &http.Client{Timeout: 5 * time.Minute}

func runGames(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(gamesUsage)
	}
	sub, rest := args[0], args[1:]
	var run func(context.Context, api.Client, []string, io.Writer) error
	ctx := context.Background()
	switch sub {
	case "review":
		a, err := parseReviewArgs(rest)
		switch {
		case err != nil:
			return err
		case a.help:
			_, err := fmt.Fprintln(out, reviewDetail)
			return err
		case a.folder != "":
			// A folder on disk needs no sign-in: nothing is fetched or uploaded.
			return reviewFolder(a, out)
		}
		var stop context.CancelFunc
		ctx, stop = signalContext()
		defer stop()
		run = func(ctx context.Context, c api.Client, _ []string, out io.Writer) error {
			return gamesReview(ctx, c, a, out)
		}
	case "upload":
		run = gamesUpload
	case "search":
		run = gamesSearch
	case "show":
		run = gamesShow
	case "keep":
		run = gamesKeep
	case "fetch":
		run = gamesFetch
	default:
		return fmt.Errorf("unknown games command %q\n%s", sub, gamesUsage)
	}
	token, err := authConfig().AccessToken(ctx)
	if err != nil {
		return err
	}
	err = run(ctx, api.Client{URL: apiURL(), Token: token}, rest, out)
	if r, ok := api.IsRefused(err); ok {
		fmt.Fprintf(out, "Signed in as %s.\n", signedInAs(token))
		fmt.Fprintf(out, "timewalk refused %s", r.Tool)
		if r.Status != 0 {
			fmt.Fprintf(out, " (%d %s)", r.Status, http.StatusText(r.Status))
		}
		fmt.Fprintf(out, ": %s\n", r.Message)
		switch {
		case r.Status == http.StatusUnauthorized:
			fmt.Fprintln(out, "Sign in again with `timewalk login`.")
		case r.Status == http.StatusForbidden:
			fmt.Fprintln(out, "Ask to be added to timewalk's writers or readers.")
		default:
			fmt.Fprintln(out, "Uploading and keeping are for writers only: ask to be added to timewalk's writers.")
		}
	}
	return err
}

// signedInAs names the token's user: its sub, with the email token.json keeps
// when the token is the cached one.
func signedInAs(token string) string {
	sub := auth.Subject(token)
	email := ""
	if t, err := auth.Load(authConfig().TokenPath()); err == nil && t.AccessToken == token {
		email = t.Email
		if sub == "" {
			sub = t.Sub
		}
	}
	return who(email, sub)
}

// splitFlags pulls --json and --by out of args, wherever they are.
func splitFlags(args []string, allowJSON, allowBy bool) (pos []string, asJSON bool, by string, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--json" && allowJSON:
			asJSON = true
		case a == "--by" && allowBy:
			if i+1 >= len(args) {
				return nil, false, "", errors.New("--by needs a login")
			}
			i++
			by = args[i]
		case strings.HasPrefix(a, "--by=") && allowBy:
			by = strings.TrimPrefix(a, "--by=")
		case strings.HasPrefix(a, "--"):
			return nil, false, "", fmt.Errorf("unknown argument %q\n%s", a, gamesUsage)
		default:
			pos = append(pos, a)
		}
	}
	return pos, asJSON, by, nil
}

func gamesUpload(ctx context.Context, c api.Client, args []string, out io.Writer) error {
	pos, _, _, err := splitFlags(args, false, false)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: timewalk games upload <folder>")
	}
	dir := pos[0]
	data, err := os.ReadFile(filepath.Join(dir, "game.json"))
	if err != nil {
		return fmt.Errorf("%s is not a game's folder: %w", dir, err)
	}
	var game struct {
		ID       string `json:"id"`
		Snapshot string `json:"snapshot"`
	}
	if err := json.Unmarshal(data, &game); err != nil {
		return fmt.Errorf("%s: game.json is not JSON: %w", dir, err)
	}
	if game.ID == "" || game.Snapshot == "" {
		return fmt.Errorf("%s: game.json has no id or snapshot", dir)
	}
	// The store keeps the whole game folder (transcripts, readout, logs), not
	// only the two files record_game reads; subfolders are not part of a game.
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var files []string
	for _, e := range entries {
		// Dotfiles (.DS_Store from Finder) aren't the game's, and the server
		// refuses their names.
		if e.Type().IsRegular() && !strings.HasPrefix(e.Name(), ".") {
			files = append(files, e.Name())
		}
	}

	links, err := c.PresignGameUpload(ctx, game.ID, game.Snapshot, files)
	if err != nil {
		return err
	}
	for _, name := range files {
		url, ok := links.URLs[name]
		if !ok {
			return fmt.Errorf("presign_game_upload gave no link for %s", name)
		}
		if err := putFile(ctx, url, filepath.Join(dir, name)); err != nil {
			return fmt.Errorf("upload %s: %w (nothing recorded; run it again)", name, err)
		}
		fmt.Fprintf(out, "Uploaded %s\n", name)
	}
	rec, err := c.RecordGame(ctx, game.ID, game.Snapshot)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Recorded %s (%s): %d games, %d decisions, %d events, %d reviews rows.\n",
		rec.ID, rec.Snapshot, rec.Rows["games"], rec.Rows["decisions"], rec.Rows["events"], rec.Rows["reviews"])
	return nil
}

func putFile(ctx context.Context, url, path string) error {
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// A bytes.Reader gives the request its Content-Length: S3 refuses a
	// chunked PUT. The link signs no headers, so none are added.
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	resp, err := putClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("PUT answered %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	return nil
}

func gamesSearch(ctx context.Context, c api.Client, args []string, out io.Writer) error {
	pos, asJSON, _, err := splitFlags(args, true, false)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return errors.New("usage: timewalk games search <sql> [--json]")
	}
	res, raw, err := c.SearchGames(ctx, strings.Join(pos, " "))
	if err != nil {
		return err
	}
	if asJSON {
		_, err := fmt.Fprintf(out, "%s\n", raw)
		return err
	}
	printTable(out, res)
	rows := "rows"
	if res.RowCount == 1 {
		rows = "row"
	}
	fmt.Fprintf(out, "\n%d %s", res.RowCount, rows)
	if res.Truncated {
		fmt.Fprint(out, " (more not shown: the API returns at most 200)")
	}
	fmt.Fprintf(out, "; scanned %s.\n", humanBytes(res.BytesScanned))
	return nil
}

// maxCell keeps a table readable: longer values are cut here (--json has them whole).
const maxCell = 60

func cell(v *string) string {
	if v == nil {
		return "NULL"
	}
	s := strings.Join(strings.Fields(*v), " ")
	if utf8.RuneCountInString(s) > maxCell {
		s = string([]rune(s)[:maxCell-1]) + "…"
	}
	return s
}

func printTable(out io.Writer, res api.SearchResult) {
	widths := make([]int, len(res.Columns))
	cells := make([][]string, len(res.Rows))
	for i, col := range res.Columns {
		widths[i] = utf8.RuneCountInString(col)
	}
	for r, row := range res.Rows {
		cells[r] = make([]string, len(res.Columns))
		for i, col := range res.Columns {
			cells[r][i] = cell(row[col])
			widths[i] = max(widths[i], utf8.RuneCountInString(cells[r][i]))
		}
	}
	line := func(vals []string) {
		var b strings.Builder
		for i, v := range vals {
			if i > 0 {
				b.WriteString("  ")
			}
			b.WriteString(v)
			if i < len(vals)-1 {
				b.WriteString(strings.Repeat(" ", widths[i]-utf8.RuneCountInString(v)))
			}
		}
		fmt.Fprintln(out, b.String())
	}
	line(res.Columns)
	rule := make([]string, len(widths))
	for i, w := range widths {
		rule[i] = strings.Repeat("-", w)
	}
	line(rule)
	for _, row := range cells {
		line(row)
	}
}

func humanBytes(n int64) string {
	units := []string{"KB", "MB", "GB", "TB"}
	if n < 1000 {
		return fmt.Sprintf("%d bytes", n)
	}
	f := float64(n)
	u := -1
	for f >= 1000 && u < len(units)-1 {
		f /= 1000
		u++
	}
	return fmt.Sprintf("%.1f %s (%d bytes)", f, units[u], n)
}

func gamesShow(ctx context.Context, c api.Client, args []string, out io.Writer) error {
	pos, asJSON, _, err := splitFlags(args, true, false)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: timewalk games show <id> [--json]")
	}
	raw, err := c.ReadGame(ctx, pos[0])
	if err != nil {
		return err
	}
	if asJSON {
		_, err := fmt.Fprintf(out, "%s\n", raw)
		return err
	}
	var g struct {
		Game   map[string]*string `json:"game"`
		Review *struct {
			Summary       string `json:"summary"`
			TurningPoints []struct {
				Turn int    `json:"turn"`
				What string `json:"what"`
			} `json:"turningPoints"`
			Suggestions []struct {
				Deck            string `json:"deck"`
				Section         string `json:"section"`
				Kind            string `json:"kind"`
				WhatHappened    string `json:"whatHappened"`
				ProposedWording string `json:"proposedWording"`
			} `json:"suggestions"`
		} `json:"review"`
		// Kept: the kept suggestions, each with who kept it (the signed-in
		// user) and who approved it (null when kept before approved_by existed).
		Kept []struct {
			Suggestion int     `json:"suggestion"`
			KeptBy     *string `json:"keptBy"`
			ApprovedBy *string `json:"approvedBy"`
			KeptAt     *string `json:"keptAt"`
		} `json:"kept"`
		Notes []struct {
			Seat       *int    `json:"seat"`
			DecisionID *string `json:"decisionId"`
			Turn       *int    `json:"turn"`
			Text       string  `json:"text"`
			By         *string `json:"by"`
			At         *string `json:"at"`
		} `json:"notes"`
		Files string `json:"files"`
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		return fmt.Errorf("read_game answered %.200s: %w", raw, err)
	}
	v := func(k string) string {
		if p := g.Game[k]; p != nil {
			return *p
		}
		return "-"
	}
	fmt.Fprintf(out, "Game %s (%s)\n", v("game_id"), v("snapshot"))
	fmt.Fprintf(out, "  Seat 1:   %s, %s\n", v("seat1_label"), v("seat1_deck"))
	fmt.Fprintf(out, "  Seat 2:   %s, %s\n", v("seat2_label"), v("seat2_deck"))
	if v("finished") == "true" {
		fmt.Fprintf(out, "  Result:   %s won (%s) on turn %s\n", v("winner"), v("winner_deck"), v("turns"))
	} else {
		fmt.Fprintf(out, "  Result:   unfinished at turn %s\n", v("turns"))
	}
	fmt.Fprintf(out, "  Ran:      %s, %s to %s, seed %s\n", v("ran_by"), v("started_at"), v("ended_at"), v("seed"))
	fmt.Fprintf(out, "  Recorded: %s at %s\n", v("recorded_by"), v("recorded_at"))
	fmt.Fprintf(out, "  Files:    %s\n", g.Files)
	if len(g.Notes) > 0 {
		fmt.Fprintln(out, "\nNotes")
		for _, n := range g.Notes {
			where := "No turn"
			if n.Turn != nil {
				where = fmt.Sprintf("Turn %d", *n.Turn)
			}
			if n.DecisionID != nil && *n.DecisionID != "" {
				where += ", decision " + *n.DecisionID
			}
			var who []string
			if n.Seat != nil {
				who = append(who, fmt.Sprintf("seat %d", *n.Seat))
			}
			by := ""
			if n.By != nil {
				by = *n.By
			}
			if n.At != nil {
				by = strings.TrimSpace(by + " at " + *n.At)
			}
			if by != "" {
				who = append(who, by)
			}
			if len(who) > 0 {
				where += " (" + strings.Join(who, ", ") + ")"
			}
			fmt.Fprintf(out, "  %s: %s\n", where, n.Text)
		}
	}
	if g.Review == nil {
		fmt.Fprintln(out, "\nNo review.")
		return nil
	}
	fmt.Fprintf(out, "\nReview\n  %s\n", g.Review.Summary)
	if len(g.Review.TurningPoints) > 0 {
		fmt.Fprintln(out, "\nTurning points")
		for _, tp := range g.Review.TurningPoints {
			fmt.Fprintf(out, "  Turn %d: %s\n", tp.Turn, tp.What)
		}
	}
	if len(g.Review.Suggestions) > 0 {
		fmt.Fprintln(out, "\nSuggestions (keep with `timewalk games keep <id> <numbers> --by <login>`)")
		orDash := func(p *string) string {
			if p == nil || *p == "" {
				return "-"
			}
			return *p
		}
		for i, s := range g.Review.Suggestions {
			fmt.Fprintf(out, "  %d. %s / %s (%s)\n     %s\n     Proposed: %s\n", i+1, s.Deck, s.Section, s.Kind, s.WhatHappened, s.ProposedWording)
			for _, k := range g.Kept {
				if k.Suggestion == i+1 {
					fmt.Fprintf(out, "     Kept: approved by %s, kept by %s at %s\n", orDash(k.ApprovedBy), orDash(k.KeptBy), orDash(k.KeptAt))
				}
			}
		}
	}
	return nil
}

func gamesKeep(ctx context.Context, c api.Client, args []string, out io.Writer) error {
	const usage = "usage: timewalk games keep <id> <numbers> --by <login>   (numbers like 1,3)"
	pos, _, by, err := splitFlags(args, false, true)
	if err != nil {
		return err
	}
	if len(pos) < 2 || by == "" {
		return errors.New(usage)
	}
	var numbers []int
	for _, a := range pos[1:] {
		for _, f := range strings.Split(a, ",") {
			if f = strings.TrimSpace(f); f == "" {
				continue
			}
			n, err := strconv.Atoi(f)
			if err != nil || n < 1 {
				return fmt.Errorf("%q is not a suggestion number (they count from 1)\n%s", f, usage)
			}
			numbers = append(numbers, n)
		}
	}
	if len(numbers) == 0 {
		return errors.New(usage)
	}
	k, err := c.KeepSuggestions(ctx, pos[0], numbers, by)
	if err != nil {
		return err
	}
	nums := make([]string, len(k.Kept))
	for i, n := range k.Kept {
		nums[i] = strconv.Itoa(n)
	}
	fmt.Fprintf(out, "Kept suggestion %s of %s: approved by %s, kept by %s at %s.\n", strings.Join(nums, ", "), k.ID, k.ApprovedBy, k.KeptBy, k.KeptAt)
	return nil
}

// getClient GETs files from their presigned links, with no bearer token.
var getClient = &http.Client{Timeout: 5 * time.Minute}

// gamesFetch downloads every file the store keeps for a game into a folder,
// as `games upload` takes it back.
func gamesFetch(ctx context.Context, c api.Client, args []string, out io.Writer) error {
	pos, _, _, err := splitFlags(args, false, false)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return errors.New("usage: timewalk games fetch <id> <folder>")
	}
	id, dir := pos[0], pos[1]
	f, err := c.GameFilesOf(ctx, id)
	if err != nil {
		return err
	}
	// Every name is checked before anything is written: a file is one name
	// in the folder, never a path out of it.
	for _, file := range f.Files {
		if file.Name == "" || file.Name != filepath.Base(file.Name) || strings.ContainsAny(file.Name, `/\`) || strings.HasPrefix(file.Name, ".") {
			return fmt.Errorf("game_files named a file %q, which is not a file name in the game's folder; nothing fetched", file.Name)
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, file := range f.Files {
		if err := getFile(ctx, file.URL, filepath.Join(dir, file.Name)); err != nil {
			return fmt.Errorf("fetch %s: %w", file.Name, err)
		}
		fmt.Fprintf(out, "Fetched %s\n", file.Name)
	}
	files := "files"
	if len(f.Files) == 1 {
		files = "file"
	}
	fmt.Fprintf(out, "Fetched %d %s of game %s (%s) into %s.\n", len(f.Files), files, f.GameID, f.Snapshot, dir)
	return nil
}

func getFile(ctx context.Context, url, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := getClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("GET answered %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	return os.WriteFile(path, body, 0o644)
}
