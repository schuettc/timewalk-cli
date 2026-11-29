// Package review is the review after a finished game, ported from
// timewalk-table's mcp/src/review.ts: a `claude -p --json-schema` reads the
// record and both playbooks (and a hosted game's notes) and returns its
// suggestions as structured output, kept as review.json (api/review.schema.json)
// and written out as review.md by code. A game two Claudes played is reviewed
// with prompts/review.md; a hosted game, a person in seat 2 (label
// person:<id>), with prompts/review-hosted.md and the player's notes, which the
// review must answer. An unfinished game gets none.
//
// record.gen.go and review.gen.go are generated from api/*.schema.json (just
// schema-gen); testdata holds the TypeScript's own output for fixed inputs,
// which this port must match byte for byte.
package review

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/schuettc/timewalk-cli/api"
)

//go:embed prompts/review.md
var promptLocal string

//go:embed prompts/review-hosted.md
var promptHosted string

// DefaultModel is the reviewer's model when none is named, as in just match.
const DefaultModel = "claude-fable-5-2"

// DefaultTimeout is how long the reviewer may take before it is stopped.
const DefaultTimeout = 15 * time.Minute

// ErrUnfinished is Run's answer for a game with no end: it gets no review.
var ErrUnfinished = errors.New("the game is unfinished: no review")

// Game is a game's record (game.json) as the review reads it.
type Game struct {
	GameRecord
	// era is the record's era as game.json has it: the reviewer reads it in the
	// file's key order, as the TypeScript passed it on.
	era json.RawMessage
}

// ParseRecord reads game.json.
func ParseRecord(data []byte) (*Game, error) {
	var g Game
	if err := json.Unmarshal(data, &g.GameRecord); err != nil {
		return nil, fmt.Errorf("game.json is not a game record: %w", err)
	}
	var raw struct {
		Era json.RawMessage `json:"era"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	g.era = raw.Era
	if len(g.Seats) != 2 {
		return nil, fmt.Errorf("game.json has %d seats, not 2", len(g.Seats))
	}
	return &g, nil
}

// Note is a note a player left on a game (read_game's notes, `timewalk games
// show --json`).
type Note struct {
	Seat *int `json:"seat"`
	// DecisionID is the player's decision pending when they wrote it, as
	// s<seat>-d<id>; nil when none was.
	DecisionID *string `json:"decisionId"`
	Turn       *int    `json:"turn"`
	Text       string  `json:"text"`
	By         *string `json:"by,omitempty"`
	At         *string `json:"at,omitempty"`
}

// IsHosted says whether a person played seat 2 on the board (label person:<id>).
func IsHosted(g *Game) bool {
	for _, s := range g.Seats {
		if s.Seat == 2 {
			return strings.HasPrefix(s.Label, "person:")
		}
	}
	return false
}

// NoteLines are the player's notes as the reviewer and review.md quote them:
// one line each with its turn and decision.
func NoteLines(notes []Note) []string {
	lines := make([]string, len(notes))
	for i, n := range notes {
		turn := "Turn unknown"
		if n.Turn != nil {
			turn = fmt.Sprintf("Turn %d", *n.Turn)
		}
		at := "with no decision pending"
		if n.DecisionID != nil {
			at = "at decision " + *n.DecisionID
		}
		lines[i] = fmt.Sprintf("- %s, %s: \"%s\"", turn, at, strings.TrimSpace(n.Text))
	}
	return lines
}

// maxOptions is how many options of one decision reach the reviewer at most
// (Cursed Scroll's "choose a card name" has 35,000).
const maxOptions = 30

func optionLabel(o Option) string {
	s := fmt.Sprintf("%d: %s", o.Number, o.Label)
	if c, ok := o.Card.(map[string]any); ok {
		s += " #" + jsNumber(c["id"])
	}
	return s
}

// jsNumber writes a JSON number as JavaScript's template strings do.
func jsNumber(v any) string {
	switch n := v.(type) {
	case float64:
		return strconv.FormatFloat(n, 'f', -1, 64)
	case nil:
		return "undefined"
	default:
		return fmt.Sprint(n)
	}
}

// shownOptions are a decision's options as the reviewer reads them: all of
// them, or past maxOptions the picks, the first others and a count.
func shownOptions(d Decision) []string {
	if len(d.Options) <= maxOptions {
		out := make([]string, len(d.Options))
		for i, o := range d.Options {
			out[i] = optionLabel(o)
		}
		return out
	}
	var kept []Option
	for _, o := range d.Options {
		if slices.Contains(d.Pick, o.Number) {
			kept = append(kept, o)
		}
	}
	for _, o := range d.Options {
		if len(kept) >= maxOptions {
			break
		}
		if !slices.Contains(d.Pick, o.Number) {
			kept = append(kept, o)
		}
	}
	slices.SortStableFunc(kept, func(a, b Option) int { return a.Number - b.Number })
	out := make([]string, 0, len(kept)+1)
	for _, o := range kept {
		out = append(out, optionLabel(o))
	}
	return append(out, fmt.Sprintf("… and %d more options", len(d.Options)-len(kept)))
}

type reviewSeat struct {
	Seat     SeatSeat `json:"seat"`
	Label    string   `json:"label"`
	Name     string   `json:"name"`
	Deck     string   `json:"deck"`
	Decklist string   `json:"decklist"`
}

type reviewDecision struct {
	ID        string       `json:"id"`
	Turn      int          `json:"turn"`
	Phase     string       `json:"phase"`
	Kind      DecisionKind `json:"kind"`
	Prompt    string       `json:"prompt"`
	Options   []string     `json:"options"`
	Pick      []int        `json:"pick"`
	Reasoning *string      `json:"reasoning"`
}

type reviewRecord struct {
	ID        string           `json:"id"`
	Snapshot  string           `json:"snapshot"`
	Era       json.RawMessage  `json:"era"`
	Seats     []reviewSeat     `json:"seats"`
	Finished  bool             `json:"finished"`
	Winner    *string          `json:"winner"`
	Turns     int              `json:"turns"`
	Log       []string         `json:"log"`
	Decisions []reviewDecision `json:"decisions"`
}

// recordFor is the record as the reviewer reads it: everything but each
// decision's view (the log and the decisions carry the game), phase and mana
// lines, and the options past maxOptions of a decision with very many.
func recordFor(g *Game) reviewRecord {
	era := g.era
	if era == nil {
		era, _ = json.Marshal(g.Era)
	}
	r := reviewRecord{
		ID: g.ID, Snapshot: g.Snapshot, Era: era, Finished: g.Finished, Winner: g.Winner, Turns: g.Turns,
		Seats: make([]reviewSeat, 0, len(g.Seats)), Log: []string{}, Decisions: make([]reviewDecision, 0, len(g.Decisions)),
	}
	for _, s := range g.Seats {
		r.Seats = append(r.Seats, reviewSeat{s.Seat, s.Label, s.Name, s.Deck, s.Decklist})
	}
	for _, e := range g.Log {
		if e.Type != "PHASE" && e.Type != "MANA" {
			r.Log = append(r.Log, e.Message)
		}
	}
	for _, d := range g.Decisions {
		pick := d.Pick
		if pick == nil {
			pick = []int{}
		}
		r.Decisions = append(r.Decisions, reviewDecision{
			ID: fmt.Sprintf("s%d-d%d", d.Seat, d.ID), Turn: d.Turn, Phase: d.Phase, Kind: d.Kind, Prompt: d.Prompt,
			Options: shownOptions(d), Pick: pick, Reasoning: d.Reasoning,
		})
	}
	return r
}

// marshal writes JSON as JavaScript's JSON.stringify does: no HTML escapes,
// indented by indent ("" for none).
func marshal(v any, indent string) (string, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if indent != "" {
		enc.SetIndent("", indent)
	}
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

func playbookText(s Seat) string {
	if p, ok := s.Playbook.(map[string]any); ok {
		if t, ok := p["text"].(string); ok {
			return t
		}
	}
	return "(this deck has no playbook)"
}

var placeholder = regexp.MustCompile(`\{\{(\w+)\}\}`)

// Prompt is the reviewer's prompt: prompts/review.md filled in with the record
// and both playbooks as given, or for a hosted game prompts/review-hosted.md
// with the player's notes too.
func Prompt(g *Game, notes []Note) (string, error) {
	one, two := g.Seats[0], g.Seats[1]
	result := "It is unfinished."
	if g.Finished {
		if g.Winner == nil {
			result = fmt.Sprintf("It was a draw on turn %d.", g.Turns)
		} else {
			result = fmt.Sprintf("%s won on turn %d.", *g.Winner, g.Turns)
		}
	}
	rec, err := marshal(recordFor(g), " ")
	if err != nil {
		return "", err
	}
	noteText := "The player left no notes."
	if len(notes) > 0 {
		noteText = strings.Join(NoteLines(notes), "\n")
	}
	values := map[string]string{
		"snapshot":  g.Snapshot,
		"deck1":     one.Deck,
		"deck2":     two.Deck,
		"result":    result,
		"record":    rec,
		"playbook1": playbookText(one),
		"playbook2": playbookText(two),
		"notes":     noteText,
	}
	tmpl := promptLocal
	if IsHosted(g) {
		tmpl = promptHosted
	}
	return placeholder.ReplaceAllStringFunc(tmpl, func(m string) string {
		if v, ok := values[m[2:len(m)-2]]; ok {
			return v
		}
		return m
	}), nil
}

var kindWords = map[ReviewSuggestionsElemKind]string{
	ReviewSuggestionsElemKindAgainstPlaybook: "went against the playbook",
	ReviewSuggestionsElemKindPlaybookSilent:  "the playbook is silent",
	ReviewSuggestionsElemKindMistake:         "looked like a mistake",
}

// Markdown is review.md, made from the review by code; a hosted game's quotes
// the player's notes after its first paragraph.
func Markdown(g *Game, rv *Review, model string, notes []Note) string {
	hosted := IsHosted(g)
	from := " and both playbooks"
	if hosted {
		from = ", both playbooks and the player's notes"
	}
	out := []string{
		fmt.Sprintf("# Review of game %s: %s against %s", g.ID, g.Seats[0].Deck, g.Seats[1].Deck),
		"",
		"Written by " + model + " from the game's record" + from + ". " +
			"It only suggests: one game is a story, not a " +
			"measurement, and a person decides what goes into a playbook. Decision ids such as s1-d12 (seat 1's decision 12) " +
			"are those in game.json.",
		"",
	}
	if hosted {
		out = append(out, "## The player's notes", "")
		if len(notes) == 0 {
			out = append(out, "The player left no notes.")
		} else {
			out = append(out, NoteLines(notes)...)
		}
		out = append(out, "")
	}
	out = append(out, "## How the game went", "", strings.TrimSpace(rv.Summary), "", "## Turning points", "")
	if len(rv.TurningPoints) == 0 {
		out = append(out, "None named.")
	}
	for _, t := range rv.TurningPoints {
		line := fmt.Sprintf("- Turn %d: %s", t.Turn, strings.TrimSpace(t.What))
		if len(t.Decisions) > 0 {
			line += " (" + strings.Join(t.Decisions, ", ") + ")"
		}
		out = append(out, line)
	}
	out = append(out, "", "## Suggestions", "")
	if len(rv.Suggestions) == 0 {
		out = append(out, "None: the reviewer found nothing in this game to change.")
	}
	for i, s := range rv.Suggestions {
		if i > 0 {
			out = append(out, "")
		}
		now := "the playbook says nothing about this."
		if s.CurrentWording != nil {
			now = `"` + strings.TrimSpace(*s.CurrentWording) + `"`
		}
		out = append(out,
			fmt.Sprintf("### %d. %s, %s (%s)", i+1, s.Deck, s.Section, kindWords[s.Kind]),
			"",
			"- What happened: "+strings.TrimSpace(s.WhatHappened),
			"- Now: "+now,
			`- Suggested: "`+strings.TrimSpace(s.ProposedWording)+`"`,
			"- Decisions: "+strings.Join(s.Decisions, ", "),
			"- Why: "+strings.TrimSpace(s.Why),
		)
	}
	return strings.Join(out, "\n") + "\n"
}

var (
	schemaOnce sync.Once
	schema     *jsonschema.Schema
	schemaErr  error
)

// Check reads a review and checks it against api/review.schema.json, naming
// each field that doesn't fit.
func Check(raw []byte) (*Review, error) {
	schemaOnce.Do(func() {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(api.ReviewSchema))
		if err != nil {
			schemaErr = err
			return
		}
		c := jsonschema.NewCompiler()
		if schemaErr = c.AddResource("review.schema.json", doc); schemaErr == nil {
			schema, schemaErr = c.Compile("review.schema.json")
		}
	})
	if schemaErr != nil {
		return nil, fmt.Errorf("api/review.schema.json: %w", schemaErr)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("the review is not JSON: %w", err)
	}
	if err := schema.Validate(inst); err != nil {
		var ve *jsonschema.ValidationError
		if !errors.As(err, &ve) {
			return nil, err
		}
		var msgs []string
		for _, u := range ve.BasicOutput().Errors {
			if u.Error == nil {
				continue
			}
			loc := u.InstanceLocation
			if loc == "" {
				loc = "/"
			}
			msgs = append(msgs, loc+" "+u.Error.String())
		}
		return nil, fmt.Errorf("the review doesn't fit api/review.schema.json: %s", strings.Join(msgs, "; "))
	}
	var rv Review
	if err := json.Unmarshal(raw, &rv); err != nil {
		return nil, err
	}
	return &rv, nil
}

// member is one key of a JSON object: where its key starts and its value
// starts and ends.
type member struct {
	key                     string
	keyStart, valStart, end int
}

// topLevel lists an object's keys with their offsets, and the offset of its
// closing brace.
func topLevel(data []byte) ([]member, int, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, 0, errors.New("not a JSON object")
	}
	var ms []member
	for dec.More() {
		start := int(dec.InputOffset())
		for start < len(data) && (data[start] == ',' || data[start] == ' ' || data[start] == '\n' || data[start] == '\r' || data[start] == '\t') {
			start++
		}
		t, err := dec.Token()
		if err != nil {
			return nil, 0, err
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, 0, err
		}
		end := int(dec.InputOffset())
		ms = append(ms, member{key: t.(string), keyStart: start, valStart: end - len(v), end: end})
	}
	if _, err := dec.Token(); err != nil {
		return nil, 0, err
	}
	return ms, int(dec.InputOffset()) - 1, nil
}

// setReviewModel sets game.json's reviewModel, keeping every other byte: the
// value is replaced where it stands, or the key added last.
func setReviewModel(data []byte, model string) ([]byte, error) {
	ms, closing, err := topLevel(data)
	if err != nil {
		return nil, fmt.Errorf("game.json: %w", err)
	}
	v, _ := marshal(model, "")
	var out []byte
	for _, m := range ms {
		if m.key == "reviewModel" {
			out = append(out, data[:m.valStart]...)
			out = append(out, v...)
			return append(out, data[m.end:]...), nil
		}
	}
	at, add := closing, `"reviewModel":`+v
	if len(ms) > 0 {
		at, add = ms[len(ms)-1].end, ","+add
	}
	out = append(out, data[:at]...)
	out = append(out, add...)
	return append(out, data[at:]...), nil
}

// JSONSchemaArg is the reviewer's --json-schema: the review schema without its
// $schema line, since claude's validator knows draft-07 only and refuses a
// schema naming 2020-12 (the schema uses nothing the two drafts read
// differently).
func JSONSchemaArg() ([]byte, error) {
	data := api.ReviewSchema
	ms, _, err := topLevel(data)
	if err != nil {
		return nil, fmt.Errorf("api/review.schema.json: %w", err)
	}
	for i, m := range ms {
		if m.key != "$schema" {
			continue
		}
		var cut []byte
		if i+1 < len(ms) {
			cut = append(append(cut, data[:m.keyStart]...), data[ms[i+1].keyStart:]...)
		} else if i > 0 {
			cut = append(append(cut, data[:ms[i-1].end]...), data[m.end:]...)
		} else {
			cut = []byte("{}")
		}
		data = cut
		break
	}
	var b bytes.Buffer
	if err := json.Compact(&b, data); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Options is one review's run.
type Options struct {
	// Dir is the game's folder: game.json is read from it, and the review
	// written into it.
	Dir          string
	ClaudeBin    string
	Model        string
	MaxBudgetUSD *float64
	// Notes are a hosted game's notes, which the review must answer.
	Notes []Note
	// Timeout is how long the reviewer may take (DefaultTimeout when 0); then it
	// gets SIGTERM, and SIGKILL after KillAfter (10 s when 0).
	Timeout, KillAfter time.Duration
	Log                func(string)
}

// Result is a review written.
type Result struct {
	Review *Review
	// CostUSD is what claude said the review cost; nil when it didn't say.
	CostUSD *float64
}

func duration(d time.Duration) string {
	if d >= time.Minute {
		return fmt.Sprintf("%d min", int(math.Round(d.Minutes())))
	}
	return fmt.Sprintf("%d s", int(math.Round(d.Seconds())))
}

// Run reviews the finished game in o.Dir: runs the reviewer, writes
// review.json and review.md and sets reviewModel in game.json, keeping every
// other field. An unfinished game gets none: ErrUnfinished, nothing written.
// claude's stderr goes to claude-review.err and its answer to
// review-result.json.
func Run(ctx context.Context, o Options) (*Result, error) {
	gamePath := filepath.Join(o.Dir, "game.json")
	data, err := os.ReadFile(gamePath)
	if err != nil {
		return nil, err
	}
	g, err := ParseRecord(data)
	if err != nil {
		return nil, err
	}
	if !g.Finished {
		return nil, ErrUnfinished
	}
	log := o.Log
	if log == nil {
		log = func(l string) { fmt.Fprintln(os.Stderr, l) }
	}
	prompt, err := Prompt(g, o.Notes)
	if err != nil {
		return nil, err
	}
	schemaArg, err := JSONSchemaArg()
	if err != nil {
		return nil, err
	}
	model := o.Model
	if model == "" {
		model = DefaultModel
	}
	args := []string{
		"-p",
		"--output-format", "json",
		"--json-schema", string(schemaArg),
		"--model", model,
		"--tools", "",
		"--strict-mcp-config",
	}
	if o.MaxBudgetUSD != nil {
		args = append(args, "--max-budget-usd", strconv.FormatFloat(*o.MaxBudgetUSD, 'f', -1, 64))
	}
	timeout, killAfter := o.Timeout, o.KillAfter
	if timeout == 0 {
		timeout = DefaultTimeout
	}
	if killAfter == 0 {
		killAfter = 10 * time.Second
	}

	errFile, err := os.Create(filepath.Join(o.Dir, "claude-review.err"))
	if err != nil {
		return nil, err
	}
	defer errFile.Close()
	log("reviewing with " + model)
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, o.ClaudeBin, args...)
	cmd.Dir = o.Dir
	cmd.Stdin = strings.NewReader(prompt)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = errFile
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = killAfter
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("could not start %s: %w", o.ClaudeBin, err)
	}
	_ = cmd.Wait() // its exit code and its output say what happened
	if ctx.Err() != nil {
		return nil, fmt.Errorf("stopped the reviewer: %w", ctx.Err())
	}
	if runCtx.Err() != nil {
		return nil, fmt.Errorf("the reviewer took longer than %s: stopped it, no review", duration(timeout))
	}
	code := cmd.ProcessState.ExitCode()
	if err := os.WriteFile(filepath.Join(o.Dir, "review-result.json"), stdout.Bytes(), 0o644); err != nil {
		return nil, err
	}
	out := strings.TrimSpace(stdout.String())
	if i := strings.LastIndexByte(out, '\n'); i >= 0 {
		out = out[i+1:]
	}
	var result struct {
		StructuredOutput json.RawMessage `json:"structured_output"`
		IsError          bool            `json:"is_error"`
		Result           any             `json:"result"`
		TotalCostUSD     *float64        `json:"total_cost_usd"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		return nil, fmt.Errorf("the reviewer (exit %d) printed no JSON result; see %s", code, errFile.Name())
	}
	if result.IsError || result.StructuredOutput == nil {
		why := "no structured output"
		if result.Result != nil {
			why = fmt.Sprint(result.Result)
		}
		return nil, fmt.Errorf("the reviewer returned no review (exit %d): %s", code, why)
	}
	rv, err := Check(result.StructuredOutput)
	if err != nil {
		return nil, err
	}
	var reviewJSON bytes.Buffer
	if err := json.Indent(&reviewJSON, result.StructuredOutput, "", "  "); err != nil {
		return nil, err
	}
	reviewJSON.WriteByte('\n')
	// review.json goes last: a folder holding one counts as reviewed, so it is
	// written only once review.md and game.json's reviewModel are in place.
	if err := os.WriteFile(filepath.Join(o.Dir, "review.md"), []byte(Markdown(g, rv, model, o.Notes)), 0o644); err != nil {
		return nil, err
	}
	updated, err := setReviewModel(data, model)
	if err != nil {
		return nil, err
	}
	tmp := gamePath + ".tmp"
	if err := os.WriteFile(tmp, updated, 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, gamePath); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(o.Dir, "review.json"), reviewJSON.Bytes(), 0o644); err != nil {
		return nil, err
	}
	cost := ""
	if result.TotalCostUSD != nil {
		cost = fmt.Sprintf(" ($%.2f)", *result.TotalCostUSD)
	}
	log("review written" + cost)
	return &Result{Review: rv, CostUSD: result.TotalCostUSD}, nil
}
