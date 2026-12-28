// Copyright 2026 Yigit Yargili
// SPDX-License-Identifier: Apache-2.0

// Package labelhost publishes segment_properties "info" files to somewhere the
// browser can fetch them — a secret GitHub gist by default, or a user-supplied
// publish/cleanup hook command — and tracks them in a local manifest so they can
// be garbage-collected later. The URLs of deleted sources move to a retired
// ledger, so states that still reference them can be cleaned up as well.
//
// Hook contract (when a hook command is configured):
//   - Publish:  `<hook> publish`  — receives the info JSON on stdin, must print
//     a single JSON object {"url": "<source url>", "id": "<handle>"} to stdout.
//     `url` is embedded verbatim as a Neuroglancer layer source; `id` is an
//     opaque handle passed back for cleanup.
//   - Clean:    `<hook> clean <id>` — must exit 0 if the resource was removed or
//     is already gone; a non-zero exit is treated as a transient failure and the
//     entry is kept for a later retry.
package labelhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"crantcli/internal/procenv"
)

const (
	manifestDir  = ".crantcli"
	manifestFile = "label_gists.json" // legacy name; also holds hook-published entries
	retiredFile  = "label_sources_retired.json"

	// maxRetired bounds the retired ledger. When a cleanup would grow it past
	// this many URLs, the oldest ones are forgotten.
	maxRetired = 1000

	kindGist = "gist"
	kindHook = "hook"

	gistDescription = "crantcli labels"
	gistFileName    = "info"

	// gistCreatedFields reduces gh's answer to the gist POST to the two fields
	// crantcli reads, encoded as one JSON string. gh prints a string result
	// raw, so the line stays plain JSON even when CLICOLOR_FORCE or
	// GH_FORCE_TTY make gh colorize JSON written to a pipe (which would leave
	// the new gist's id unreadable, so it could not be rolled back), and gh
	// does not echo the whole info file back.
	gistCreatedFields = `{id: .id, raw_url: .files["` + gistFileName + `"].raw_url} | tojson`

	// gistDeleteWorkers bounds the gh processes deleting gists at once: enough
	// to overlap their network latency, few enough that a large cleanup neither
	// fans out without limit nor trips GitHub's secondary rate limits.
	gistDeleteWorkers = 4

	// ghExitAuth is the exit status gh documents (`gh help exit-codes`) for a
	// command that needs authentication when none is configured. gh decides it
	// locally, before sending any request.
	ghExitAuth = 4
)

// Published describes a hosted segment_properties info file.
type Published struct {
	URL  string // full source URL to embed in the Neuroglancer state
	ID   string // opaque handle used to delete the resource later
	Kind string // kindGist or kindHook
}

// runTimeout bounds every helper subprocess (gh, hook commands) so a hung
// child cannot block the CLI forever.
const runTimeout = 60 * time.Second

// run executes a command (with optional stdin) and returns stdout. Overridable
// in tests.
var run = func(stdin []byte, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	if strings.EqualFold(strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)), "gh") {
		cmd.Env = procenv.Sanitized(
			"GH_TOKEN",
			"GITHUB_TOKEN",
			"GH_ENTERPRISE_TOKEN",
			"GITHUB_ENTERPRISE_TOKEN",
		)
	} else {
		cmd.Env = procenv.Sanitized()
	}
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("%s: timed out after %s", name, runTimeout)
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg != "" {
			return nil, fmt.Errorf("%s: %w: %s", name, err, msg)
		}
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return stdout.Bytes(), nil
}

// Seams overridable in tests.
var (
	nowFunc          = time.Now
	manifestPathFunc = defaultManifestPath
	// warnOut receives problems that must not fail a cleanup whose deletions
	// already happened.
	warnOut io.Writer = os.Stderr
)

// Publish hosts the info bytes. If hookCmd is non-empty it is used; otherwise a
// secret GitHub gist is created via the gh CLI.
func Publish(hookCmd string, info []byte) (Published, error) {
	if hookCmd != "" {
		return publishHook(hookCmd, info)
	}
	return publishGist(info)
}

// EnsureGistAvailable verifies the gh CLI is installed. Only the default (gist)
// backend needs it.
//
// It starts no process. gh checks its own credentials on every call and, when
// it has none, exits with ghExitAuth before sending any request, so the gist
// publish doubles as the authentication check. A `gh auth status` preflight
// would add a process and a round trip to GitHub per configured account to
// every --labels run, only to repeat that check. Publish reports a missing or
// rejected login with 'gh auth login' guidance, and a cleanup stops deleting
// gists at the first such failure and keeps every entry, so an unauthenticated
// gh changes no state. Callers should print anything that says a gist was
// published only once Publish has succeeded.
func EnsureGistAvailable() error {
	if _, err := exec.LookPath("gh"); err != nil {
		return fmt.Errorf("the GitHub CLI (gh) is required for --labels without --labels-hook; install it from https://cli.github.com and run 'gh auth login'")
	}
	return nil
}

// gistRequest is the body of the POST that creates a secret gist.
type gistRequest struct {
	Description string              `json:"description"`
	Public      bool                `json:"public"`
	Files       map[string]gistFile `json:"files"`
}

type gistFile struct {
	Content string `json:"content"`
}

// createdGist holds the fields gistCreatedFields selects.
type createdGist struct {
	ID     string `json:"id"`
	RawURL string `json:"raw_url"`
}

func publishGist(info []byte) (Published, error) {
	body, err := json.Marshal(gistRequest{
		Description: gistDescription,
		Public:      false,
		Files:       map[string]gistFile{gistFileName: {Content: string(info)}},
	})
	if err != nil {
		return Published{}, fmt.Errorf("encoding gist request: %w", err)
	}

	// One POST creates the gist and answers with its id and raw URL, so the
	// info needs no temp file and the raw URL no second API call.
	out, err := run(body, "gh", "api", "--method", "POST", "gists", "--input", "-", "--jq", gistCreatedFields)
	if err != nil {
		if isGHAuthError(err) {
			return Published{}, fmt.Errorf("gh is not authenticated; run 'gh auth login': %w", err)
		}
		return Published{}, fmt.Errorf("creating gist: %w", err)
	}

	var created createdGist
	decodeErr := json.Unmarshal(out, &created)
	if created.ID == "" {
		// Without an id there is no gist to roll back.
		if decodeErr != nil {
			return Published{}, fmt.Errorf("reading created gist from gh output %q: %w", strings.TrimSpace(string(out)), decodeErr)
		}
		return Published{}, fmt.Errorf("could not determine gist id from gh output: %q", strings.TrimSpace(string(out)))
	}
	if decodeErr != nil {
		return Published{}, cleanupCreatedGist(created.ID, fmt.Errorf("reading created gist %s from gh output: %w", created.ID, decodeErr))
	}
	if !strings.HasSuffix(created.RawURL, "/"+gistFileName) {
		return Published{}, cleanupCreatedGist(created.ID, fmt.Errorf("unexpected gist raw url %q (want a .../%s path)", created.RawURL, gistFileName))
	}
	base := strings.TrimSuffix(created.RawURL, gistFileName)
	return Published{URL: base + "|neuroglancer-precomputed:", ID: created.ID, Kind: kindGist}, nil
}

// isGHAuthError reports whether a gh call failed because gh has no usable
// credentials: none are configured (gh exits with ghExitAuth), or GitHub
// rejected the configured token as invalid, expired or revoked (HTTP 401,
// which gh reports with exit status 1).
func isGHAuthError(err error) bool {
	var exit interface{ ExitCode() int }
	if errors.As(err, &exit) && exit.ExitCode() == ghExitAuth {
		return true
	}
	return strings.Contains(err.Error(), "HTTP 401")
}

// isGHRateLimited reports whether GitHub refused a gh call under its primary or
// secondary rate limits.
func isGHRateLimited(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "rate limit") || strings.Contains(msg, "http 429")
}

// haltsGistDeletes reports whether a failed gist delete means the deletes not
// yet started would fail the same way: gh has no usable credentials, or GitHub
// is rate limiting the account, and more requests would only extend the limit.
func haltsGistDeletes(err error) bool {
	return isGHAuthError(err) || isGHRateLimited(err)
}

func cleanupCreatedGist(id string, cause error) error {
	if err := deleteGist(id); err != nil {
		cause = fmt.Errorf("%w; additionally failed to delete created gist %s: %v", cause, id, err)
		// A failed publish never reaches the caller's Record step. The id
		// alone is enough for a later cleanup to retry this deletion.
		if err := Record(Published{ID: id, Kind: kindGist}); err != nil {
			return fmt.Errorf("%w; could not record it for cleanup: %v", cause, err)
		}
		return fmt.Errorf("%w; recorded it for cleanup", cause)
	}
	return cause
}

func deleteGist(id string) error {
	// "--" keeps a manifest-sourced id from being parsed as flags.
	_, err := run(nil, "gh", "gist", "delete", "--yes", "--", id)
	return err
}

// hookResult is the JSON a publish hook prints to stdout.
type hookResult struct {
	URL string `json:"url"`
	ID  string `json:"id"`
}

func publishHook(hookCmd string, info []byte) (Published, error) {
	name, args, err := splitHook(hookCmd)
	if err != nil {
		return Published{}, err
	}
	if name == "" {
		return Published{}, fmt.Errorf("empty --labels-hook command")
	}
	out, err := run(info, name, append(args, "publish")...)
	if err != nil {
		return Published{}, fmt.Errorf("publish hook failed: %w", err)
	}
	var res hookResult
	if err := json.Unmarshal(bytes.TrimSpace(out), &res); err != nil {
		return Published{}, fmt.Errorf("publish hook must print JSON {\"url\",\"id\"} to stdout; got %q: %w", strings.TrimSpace(string(out)), err)
	}
	if res.URL == "" {
		return Published{}, fmt.Errorf("publish hook returned an empty url")
	}
	if res.ID == "" {
		return Published{}, fmt.Errorf("publish hook returned an empty id")
	}
	return Published{URL: res.URL, ID: res.ID, Kind: kindHook}, nil
}

func deleteHook(hookCmd, id string) error {
	name, args, err := splitHook(hookCmd)
	if err != nil {
		return err
	}
	if name == "" {
		return fmt.Errorf("no --labels-hook configured to clean hook-published source %q", id)
	}
	_, err = run(nil, name, append(args, "clean", id)...)
	return err
}

// splitHook splits a hook command string into its executable and arguments,
// honoring shell-style quotes and returning a fresh args slice so callers can
// safely append.
func splitHook(hookCmd string) (string, []string, error) {
	fields, err := splitHookFields(hookCmd)
	if err != nil {
		return "", nil, fmt.Errorf("parsing --labels-hook: %w", err)
	}
	if len(fields) == 0 {
		return "", nil, nil
	}
	return fields[0], append([]string{}, fields[1:]...), nil
}

func splitHookFields(s string) ([]string, error) {
	var fields []string
	var current strings.Builder
	var quote rune
	escaped := false
	haveField := false

	flush := func() {
		fields = append(fields, current.String())
		current.Reset()
		haveField = false
	}

	runes := []rune(s)
	for i, r := range runes {
		if escaped {
			current.WriteRune(r)
			haveField = true
			escaped = false
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
				continue
			}
			if quote == '"' && r == '\\' {
				var next rune
				if i+1 < len(runes) {
					next = runes[i+1]
				}
				if next == '"' || next == '\\' {
					escaped = true
					continue
				}
			}
			current.WriteRune(r)
			haveField = true
			continue
		}

		switch {
		case r == '\\':
			escaped = true
			haveField = true
		case r == '\'' || r == '"':
			quote = r
			haveField = true
		case unicode.IsSpace(r):
			if haveField {
				flush()
			}
		default:
			current.WriteRune(r)
			haveField = true
		}
	}

	if escaped {
		return nil, fmt.Errorf("dangling escape")
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated quote")
	}
	if haveField {
		flush()
	}
	return fields, nil
}

type entry struct {
	ID        string    `json:"id"`
	URL       string    `json:"url,omitempty"`
	Kind      string    `json:"kind,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// kind returns the entry's backend, defaulting to gist for legacy entries
// written before the field existed.
func (e entry) kind() string {
	if e.Kind == "" {
		return kindGist
	}
	return e.Kind
}

func defaultManifestPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, manifestDir, manifestFile)
}

func readManifest() ([]entry, error) {
	var entries []entry
	if err := readList(manifestPathFunc(), "label manifest", &entries); err != nil {
		return nil, err
	}
	return entries, nil
}

func writeManifest(entries []entry) error {
	return writeList(manifestPathFunc(), entries)
}

// retiredEntry is a label source crantcli deleted. States saved while it was
// live still reference it, so commands that rewrite a layer remove it there.
type retiredEntry struct {
	URL       string    `json:"url"`
	RetiredAt time.Time `json:"retired_at"`
}

// retiredPath keeps the retired ledger next to the manifest. It is a separate
// file so the manifest keeps the format older crantcli versions read.
func retiredPath() string {
	manifest := manifestPathFunc()
	if manifest == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(manifest), retiredFile)
}

func readRetired() ([]retiredEntry, error) {
	var retired []retiredEntry
	if err := readList(retiredPath(), "retired label sources", &retired); err != nil {
		return nil, err
	}
	return retired, nil
}

// retire records the URLs of deleted entries in the retired ledger, newest
// last. A URL retired again moves to the end, and the ledger keeps at most
// maxRetired URLs.
func retire(deleted []entry) error {
	// Keep the last occurrence even when a hook reused a URL within this
	// batch, so truncation never discards it ahead of older URLs.
	added := make(map[string]bool, len(deleted))
	var urls []string
	for i := len(deleted) - 1; i >= 0 && len(urls) < maxRetired; i-- {
		url := deleted[i].URL
		if url != "" && !added[url] {
			added[url] = true
			urls = append(urls, url)
		}
	}
	slices.Reverse(urls)
	if len(urls) == 0 {
		return nil
	}

	existing, err := readRetired()
	if err != nil {
		return err
	}
	ledger := make([]retiredEntry, 0, len(existing)+len(urls))
	for _, r := range existing {
		if !added[r.URL] {
			ledger = append(ledger, r)
		}
	}
	now := nowFunc()
	for _, u := range urls {
		ledger = append(ledger, retiredEntry{URL: u, RetiredAt: now})
	}
	if len(ledger) > maxRetired {
		ledger = ledger[len(ledger)-maxRetired:]
	}
	return writeList(retiredPath(), ledger)
}

// readList reads a JSON array file into list. A missing or empty file leaves
// list empty.
func readList(path, name string, list interface{}) error {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, list); err != nil {
		return fmt.Errorf("parsing %s: %w", name, err)
	}
	return nil
}

// writeList writes list as a JSON array file only the user can read.
func writeList(path string, list interface{}) error {
	if path == "" {
		return fmt.Errorf("could not determine home directory")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("creating manifest directory: %w", err)
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	// Do not truncate the previous manifest or ledger if the write fails.
	temp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err := temp.Write(append(data, '\n')); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

// Record tracks a published source for later cleanup. Republishing the same
// hook source refreshes its lifetime instead of adding another delete.
func Record(p Published) error {
	entries, err := readManifest()
	if err != nil {
		return err
	}
	if p.Kind == kindHook {
		entries = slices.DeleteFunc(entries, func(e entry) bool {
			return e.Kind == kindHook && e.ID == p.ID && e.URL == p.URL
		})
	}
	entries = append(entries, entry{ID: p.ID, URL: p.URL, Kind: p.Kind, CreatedAt: nowFunc()})
	return writeManifest(entries)
}

// RecordedURLs returns the source URLs of all tracked label sources, so prior
// ones can be removed from a state before a new one is attached.
func RecordedURLs() []string {
	entries, _ := readManifest()
	urls := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.URL != "" {
			urls = append(urls, e.URL)
		}
	}
	return urls
}

// RetiredURLs returns the source URLs of label sources crantcli deleted and has
// not published again, so layers that still carry them can drop them.
func RetiredURLs() []string {
	retired, _ := readRetired()
	live := make(map[string]bool)
	for _, u := range RecordedURLs() {
		live[u] = true
	}
	urls := make([]string, 0, len(retired))
	for _, r := range retired {
		if r.URL != "" && !live[r.URL] {
			urls = append(urls, r.URL)
		}
	}
	return urls
}

// GC deletes tracked sources older than ttl and prunes the manifest. hookCmd is
// used to clean hook-published entries.
func GC(ttl time.Duration, hookCmd string) error {
	_, _, err := clean(false, ttl, hookCmd)
	return err
}

// Clean deletes tracked sources. When all is true, every tracked source is
// removed regardless of age; otherwise only those older than olderThan. It
// returns the number deleted and the number still tracked.
func Clean(all bool, olderThan time.Duration, hookCmd string) (deleted, kept int, err error) {
	return clean(all, olderThan, hookCmd)
}

func clean(all bool, age time.Duration, hookCmd string) (int, int, error) {
	entries, err := readManifest()
	if err != nil {
		return 0, 0, err
	}
	// Nothing tracked: stay strictly read-only (no manifest write).
	if len(entries) == 0 {
		return 0, 0, nil
	}

	cutoff := nowFunc().Add(-age)
	// Only a successful delete proves the resource is gone. Every failure -- a
	// transient network error, or an ambiguous HTTP 404 (which GitHub also
	// returns for a still-existing secret gist when the current token can't
	// access it, e.g. after an account switch or a lost `gist` scope) -- keeps
	// the entry so a later run can retry. Dropping on a 404 would orphan a live
	// gist we simply can't see right now. Hook cleanups follow the same rule via
	// their documented exit-code contract.
	gone := deleteEntries(entries, all, cutoff, hookCmd)

	// Split in manifest order, whatever order the deletes finished in, so the
	// manifest and the retired ledger stay deterministic.
	kept := make([]entry, 0, len(entries))
	var deleted []entry
	for i, e := range entries {
		if gone[i] {
			deleted = append(deleted, e)
		} else {
			kept = append(kept, e)
		}
	}

	// Only rewrite the manifest when the tracked set actually changed.
	if len(deleted) == 0 {
		return 0, len(kept), nil
	}
	// Retire the deleted URLs before the manifest forgets them. The sources are
	// already gone, so failing to record them is a warning, not an error.
	if err := retire(deleted); err != nil {
		fmt.Fprintf(warnOut, "Warning: could not record deleted label sources: %v\n", err)
	}
	if err := writeManifest(kept); err != nil {
		return len(deleted), len(kept), err
	}
	return len(deleted), len(kept), nil
}

// deleteEntries deletes the expired entries and reports, by
// index, which deletes succeeded. Gist deletes run on up to gistDeleteWorkers
// gh processes at once. Hook deletes stay one at a time, in manifest order,
// since a user-supplied hook may keep local state that concurrent calls would
// race on; they overlap only with the gist deletes.
func deleteEntries(entries []entry, all bool, cutoff time.Time, hookCmd string) []bool {
	gone := make([]bool, len(entries))
	var gists, hooks []int
	// clean receives only the handle, not the URL. A fresh publication
	// protects that handle even if an older record uses a different URL.
	hookGone := make(map[string]bool)
	for i, e := range entries {
		if !all && e.CreatedAt.After(cutoff) {
			if e.kind() == kindHook {
				hookGone[e.ID] = false
			}
			continue
		}
		if e.kind() == kindHook {
			hooks = append(hooks, i)
		} else {
			gists = append(gists, i)
		}
	}

	var wg sync.WaitGroup
	var gistErr, hookErr error
	if len(gists) > 0 {
		queue := make(chan int, len(gists))
		for _, i := range gists {
			queue <- i
		}
		close(queue)
		// Once one delete fails in a way every other would share, the deletes
		// not yet started are skipped; their entries stay tracked like any
		// other failure.
		var halted atomic.Bool
		var firstFailure sync.Once
		for range min(gistDeleteWorkers, len(gists)) {
			wg.Go(func() {
				for i := range queue {
					if halted.Load() {
						continue
					}
					err := deleteGist(entries[i].ID)
					if err == nil {
						gone[i] = true
						continue
					}
					if haltsGistDeletes(err) {
						halted.Store(true)
					}
					firstFailure.Do(func() { gistErr = err })
				}
			})
		}
	}
	for _, i := range hooks {
		id := entries[i].ID
		if deleted, known := hookGone[id]; known {
			gone[i] = deleted
			continue
		}
		err := deleteHook(hookCmd, id)
		if err != nil && hookErr == nil {
			hookErr = err
		}
		gone[i] = err == nil
		hookGone[id] = gone[i]
	}
	wg.Wait()
	// Report at most one failure per backend, including when every delete
	// failed and the manifest stays untouched.
	if gistErr != nil {
		fmt.Fprintf(warnOut, "Warning: undeleted label gists remain tracked for retry: %v\n", gistErr)
	}
	if hookErr != nil {
		fmt.Fprintf(warnOut, "Warning: undeleted hook label sources remain tracked for retry: %v\n", hookErr)
	}
	return gone
}
