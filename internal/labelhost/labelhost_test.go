// Copyright 2026 Yigit Yargili
// SPDX-License-Identifier: Apache-2.0

package labelhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func withManifest(t *testing.T, now time.Time) {
	t.Helper()
	dir := t.TempDir()
	manifestPathFunc = func() string { return filepath.Join(dir, "label_gists.json") }
	nowFunc = func() time.Time { return now }
	origRun := run
	t.Cleanup(func() {
		manifestPathFunc = defaultManifestPath
		nowFunc = time.Now
		run = origRun
	})
}

func TestRecordAndRecordedURLs(t *testing.T) {
	base := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	withManifest(t, base)

	if err := Record(Published{ID: "aaa", URL: "https://x/a/|neuroglancer-precomputed:", Kind: kindGist}); err != nil {
		t.Fatal(err)
	}
	if err := Record(Published{ID: "bbb", URL: "https://x/b/|neuroglancer-precomputed:", Kind: kindHook}); err != nil {
		t.Fatal(err)
	}

	urls := RecordedURLs()
	sort.Strings(urls)
	want := []string{"https://x/a/|neuroglancer-precomputed:", "https://x/b/|neuroglancer-precomputed:"}
	if !reflect.DeepEqual(urls, want) {
		t.Errorf("RecordedURLs = %v, want %v", urls, want)
	}
}

func TestReadManifest_MissingFile(t *testing.T) {
	withManifest(t, time.Now())
	entries, err := readManifest()
	if err != nil {
		t.Fatalf("expected nil error for missing manifest, got %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("expected no entries, got %v", entries)
	}
}

// stubRun makes the command runner succeed unless the deleted id is in failIDs,
// in which case it returns the given error text.
func stubRun(failIDs map[string]string) {
	run = func(_ []byte, name string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "gist" && contains(args, "delete") {
			id := args[len(args)-1] // gh gist delete --yes -- <id>
			if msg, bad := failIDs[id]; bad {
				return nil, &fakeErr{msg}
			}
		}
		return nil, nil
	}
}

func contains(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}

func TestGC_KeepsAllDeleteFailuresPrunesOnlyOnSuccess(t *testing.T) {
	base := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	withManifest(t, base)

	nowFunc = func() time.Time { return base.Add(-100 * time.Hour) }
	for _, id := range []string{"flaky", "dnsdown", "http404", "ok"} {
		if err := Record(Published{ID: id, Kind: kindGist}); err != nil {
			t.Fatal(err)
		}
	}

	nowFunc = func() time.Time { return base }
	// "ok" deletes cleanly; the rest fail. A 404 is treated exactly like a
	// transient error -- kept for retry -- because GitHub also returns 404 for a
	// live secret gist the current token can't access (wrong account / missing
	// `gist` scope), so a 404 never proves the gist is gone.
	stubRun(map[string]string{
		"flaky":   "dial tcp: connection refused",
		"dnsdown": `Get "https://api.github.com/gists/dnsdown": dial tcp: lookup api.github.com: could not resolve host`,
		"http404": "HTTP 404: Not Found",
	})

	if err := GC(time.Hour, ""); err != nil {
		t.Fatal(err)
	}

	entries, err := readManifest()
	if err != nil {
		t.Fatal(err)
	}
	kept := map[string]bool{}
	for _, e := range entries {
		kept[e.ID] = true
	}
	// Only "ok" (a successful delete) is pruned; every failure is retried.
	if len(entries) != 3 || !kept["flaky"] || !kept["dnsdown"] || !kept["http404"] {
		t.Errorf("remaining = %v, want flaky, dnsdown, http404 kept (only ok dropped)", entries)
	}
}

// TestGC_HookNonZeroExitKeptEvenWhenMessageLooksGone locks in the hook contract:
// a non-zero clean exit is always transient (kept for retry), even if its stderr
// happens to contain gone-looking text like "404" or "not found". Only the gist
// backend inspects error text.
func TestGC_HookNonZeroExitKeptEvenWhenMessageLooksGone(t *testing.T) {
	base := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	withManifest(t, base)

	nowFunc = func() time.Time { return base.Add(-100 * time.Hour) }
	if err := Record(Published{ID: "h1", Kind: kindHook}); err != nil {
		t.Fatal(err)
	}

	nowFunc = func() time.Time { return base }
	run = func(_ []byte, _ string, _ ...string) ([]byte, error) {
		return nil, &fakeErr{"widget 404: not found"}
	}

	if err := GC(time.Hour, "myhook"); err != nil {
		t.Fatal(err)
	}

	entries, err := readManifest()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].ID != "h1" {
		t.Errorf("hook entry must be kept for retry on non-zero exit, got %v", entries)
	}
}

func TestClean_AllIgnoresAge(t *testing.T) {
	base := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	withManifest(t, base)

	// Record at "now" so they are well within any TTL.
	if err := Record(Published{ID: "fresh1", Kind: kindGist}); err != nil {
		t.Fatal(err)
	}
	if err := Record(Published{ID: "fresh2", Kind: kindGist}); err != nil {
		t.Fatal(err)
	}
	stubRun(nil)

	deleted, kept, err := Clean(true, time.Hour, "")
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 2 || kept != 0 {
		t.Errorf("deleted=%d kept=%d, want 2/0", deleted, kept)
	}
}

func TestCleanProtectsRepublishedHookHandle(t *testing.T) {
	base := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	withManifest(t, base)
	source := hookSource("shared")
	alias := source
	alias.URL = "https://hook.example/old/|neuroglancer-precomputed:"
	recordAt(t, base.Add(-2*time.Hour), source, alias)
	recordAt(t, base, source)

	var calls []string
	run = func(_ []byte, name string, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return nil, nil
	}
	if deleted, kept, err := Clean(false, time.Hour, "hook"); err != nil || deleted != 0 || kept != 2 || len(calls) != 0 {
		t.Fatalf("fresh handle: deleted=%d kept=%d err=%v calls=%v", deleted, kept, err, calls)
	}
	nowFunc = func() time.Time { return base.Add(2 * time.Hour) }
	if _, kept, err := Clean(false, time.Hour, "hook"); err != nil || kept != 0 || !slices.Equal(calls, []string{"clean shared"}) {
		t.Fatalf("expired handle: kept=%d err=%v calls=%v", kept, err, calls)
	}
	if got := RetiredURLs(); !slices.Equal(got, []string{alias.URL, source.URL}) {
		t.Errorf("retired = %v, want both URLs in publication order", got)
	}
}

func TestCleanWarnsAboutFailedDeletesAndKeepsThemForRetry(t *testing.T) {
	base := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	withManifest(t, base)
	var warnings bytes.Buffer
	warnOut = &warnings
	t.Cleanup(func() { warnOut = os.Stderr })
	recordAt(t, base, gistSource("bad"), hookSource("hook"), gistSource("ok"))
	stubRun(map[string]string{"bad": "HTTP 502: Bad Gateway"})

	deleted, kept, err := Clean(true, 0, "")
	if err != nil || deleted != 1 || kept != 2 {
		t.Fatalf("deleted=%d kept=%d err=%v", deleted, kept, err)
	}
	for _, want := range []string{"HTTP 502", "no --labels-hook configured"} {
		if !strings.Contains(warnings.String(), want) {
			t.Errorf("warnings = %q, want %q", warnings.String(), want)
		}
	}
	if got := manifestIDs(t); !slices.Equal(got, []string{"bad", "hook"}) {
		t.Errorf("remaining = %v, want the failed gist and hook", got)
	}
}

func TestPublishHook(t *testing.T) {
	withManifest(t, time.Now())
	var gotStdin []byte
	var gotArgs []string
	run = func(stdin []byte, name string, args ...string) ([]byte, error) {
		gotStdin = stdin
		gotArgs = append([]string{name}, args...)
		return []byte(`{"url":"https://host/p/|neuroglancer-precomputed:","id":"h1"}`), nil
	}

	pub, err := Publish("python label_hook.py", []byte(`{"info":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if pub.URL != "https://host/p/|neuroglancer-precomputed:" || pub.ID != "h1" || pub.Kind != kindHook {
		t.Errorf("unexpected published: %+v", pub)
	}
	if string(gotStdin) != `{"info":true}` {
		t.Errorf("hook stdin = %q, want the info JSON", gotStdin)
	}
	if !reflect.DeepEqual(gotArgs, []string{"python", "label_hook.py", "publish"}) {
		t.Errorf("hook argv = %v, want [python label_hook.py publish]", gotArgs)
	}
}

func TestPublishHook_QuotedCommand(t *testing.T) {
	withManifest(t, time.Now())
	var gotArgs []string
	run = func(_ []byte, name string, args ...string) ([]byte, error) {
		gotArgs = append([]string{name}, args...)
		return []byte(`{"url":"https://host/p/|neuroglancer-precomputed:","id":"h1"}`), nil
	}

	_, err := Publish(`python3 "/tmp/my hook.py" --label 'two words' escaped\ space`, []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"python3", "/tmp/my hook.py", "--label", "two words", "escaped space", "publish"}
	if !reflect.DeepEqual(gotArgs, want) {
		t.Errorf("hook argv = %v, want %v", gotArgs, want)
	}
}

func TestSplitHookFields(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{"single quotes are literal", `'a\b'`, []string{`a\b`}},
		{"single quotes group words", `'two words'`, []string{"two words"}},
		{"escaped space unquoted", `escaped\ space`, []string{"escaped space"}},
		{"escaped quote in double quotes", `"a \"b\" c"`, []string{`a "b" c`}},
		{"escaped backslash in double quotes", `"a \\ b"`, []string{`a \ b`}},
		// Inside double quotes a backslash escapes only '"' or '\', so a quoted
		// Windows path keeps its separators.
		{"Windows path in double quotes", `"C:\Tools\label hook.exe" --flag`, []string{`C:\Tools\label hook.exe`, "--flag"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := splitHookFields(tt.in)
			if err != nil {
				t.Fatalf("splitHookFields(%q): %v", tt.in, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("splitHookFields(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestSplitHookFieldsUnterminatedQuote(t *testing.T) {
	// In `"abc\"` the last quote is escaped, so the field never closes.
	for _, in := range []string{`"unterminated`, `'unterminated`, `"abc\"`} {
		if _, err := splitHookFields(in); err == nil || !strings.Contains(err.Error(), "unterminated quote") {
			t.Errorf("splitHookFields(%q) error = %v, want unterminated quote", in, err)
		}
	}
}

func TestPublishHook_BadOutput(t *testing.T) {
	withManifest(t, time.Now())
	run = func([]byte, string, ...string) ([]byte, error) { return []byte("not json"), nil }
	if _, err := Publish("hook", []byte("{}")); err == nil {
		t.Fatal("expected error for non-JSON hook output")
	}
}

func TestPublishHook_EmptyID(t *testing.T) {
	withManifest(t, time.Now())
	run = func([]byte, string, ...string) ([]byte, error) {
		return []byte(`{"url":"https://host/p/|neuroglancer-precomputed:"}`), nil
	}
	_, err := Publish("hook", []byte("{}"))
	if err == nil {
		t.Fatal("expected error for empty hook id")
	}
	if !strings.Contains(err.Error(), "empty id") {
		t.Fatalf("error = %q, want empty id message", err.Error())
	}
}

func TestPublishHook_BadCommandQuoting(t *testing.T) {
	withManifest(t, time.Now())
	_, err := Publish(`python3 "/tmp/my hook.py`, []byte("{}"))
	if err == nil {
		t.Fatal("expected error for unterminated quote")
	}
	if !strings.Contains(err.Error(), "unterminated quote") {
		t.Fatalf("error = %q, want unterminated quote message", err.Error())
	}
}

// ghCall is one recorded invocation of the command runner.
type ghCall struct {
	argv  []string
	stdin []byte
}

func argvs(calls []ghCall) [][]string {
	out := make([][]string, len(calls))
	for i, c := range calls {
		out[i] = c.argv
	}
	return out
}

// stubGist answers the gist POST with out, or with createErr when it is set,
// and a gist delete with deleteErr. It returns the calls made so far.
func stubGist(t *testing.T, out string, createErr, deleteErr error) func() []ghCall {
	t.Helper()
	var calls []ghCall
	run = func(stdin []byte, name string, args ...string) ([]byte, error) {
		calls = append(calls, ghCall{argv: append([]string{name}, args...), stdin: stdin})
		switch {
		case name == "gh" && len(args) > 0 && args[0] == "api":
			if createErr != nil {
				return nil, createErr
			}
			return []byte(out), nil
		case name == "gh" && len(args) > 1 && args[0] == "gist" && args[1] == "delete":
			return nil, deleteErr
		}
		t.Errorf("unexpected command %s %q", name, args)
		return nil, errors.New("unexpected command")
	}
	return func() []ghCall { return calls }
}

var (
	createArgv = []string{"gh", "api", "--method", "POST", "gists", "--input", "-", "--jq", `{id: .id, raw_url: .files["info"].raw_url} | tojson`}
	deleteArgv = []string{"gh", "gist", "delete", "--yes", "--", "abc123"}
)

// The default backend creates the secret gist and learns its id and raw URL
// from one gh call, sending the info as the request body on stdin.
func TestPublishGistCreatesGistInOneCall(t *testing.T) {
	withManifest(t, time.Now())
	calls := stubGist(t, `{"id":"abc123","raw_url":"https://gist.githubusercontent.com/u/abc123/raw/0123/info"}`+"\n", nil, nil)
	info := []byte(`{"@type":"neuroglancer_segment_properties","inline":{"ids":["1"]}}`)

	pub, err := Publish("", info)
	if err != nil {
		t.Fatal(err)
	}
	want := Published{URL: "https://gist.githubusercontent.com/u/abc123/raw/0123/|neuroglancer-precomputed:", ID: "abc123", Kind: kindGist}
	if pub != want {
		t.Errorf("published %+v, want %+v", pub, want)
	}

	got := calls()
	if len(got) != 1 || !reflect.DeepEqual(got[0].argv, createArgv) {
		t.Fatalf("gh calls = %q, want only %q", argvs(got), createArgv)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(got[0].stdin, &body); err != nil {
		t.Fatalf("request body %q: %v", got[0].stdin, err)
	}
	wantBody := map[string]interface{}{
		"description": "crantcli labels",
		"public":      false,
		"files":       map[string]interface{}{"info": map[string]interface{}{"content": string(info)}},
	}
	if !reflect.DeepEqual(body, wantBody) {
		t.Errorf("request body = %v, want %v", body, wantBody)
	}
}

// Once gh reports a gist id, any problem with the raw URL deletes that gist
// before the error is returned, so a failed publish leaves no gist behind.
func TestPublishGistRollsBackGistWithUnusableRawURL(t *testing.T) {
	for _, tt := range []struct{ name, out, wantErr string }{
		{"no raw_url", `{"id":"abc123","raw_url":null}`, `unexpected gist raw url "" (want a .../info path)`},
		{"raw_url not an info path", `{"id":"abc123","raw_url":"https://gist.githubusercontent.com/u/abc123/raw/0123/other"}`, `unexpected gist raw url "https://gist.githubusercontent.com/u/abc123/raw/0123/other"`},
		{"raw_url not a string", `{"id":"abc123","raw_url":42}`, "reading created gist abc123 from gh output"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			withManifest(t, time.Now())
			calls := stubGist(t, tt.out, nil, nil)

			_, err := Publish("", []byte("{}"))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want %q", err, tt.wantErr)
			}
			if got := argvs(calls()); !reflect.DeepEqual(got, [][]string{createArgv, deleteArgv}) {
				t.Fatalf("gh calls = %q, want the create, then a delete of abc123", got)
			}
		})
	}
}

func TestPublishGistReportsFailedRollback(t *testing.T) {
	withManifest(t, time.Now())
	stubGist(t, `{"id":"abc123","raw_url":null}`, nil, &fakeErr{"HTTP 502: Bad Gateway"})

	_, err := Publish("", []byte("{}"))
	if err == nil {
		t.Fatal("expected an error for a gist without a raw URL")
	}
	for _, want := range []string{"unexpected gist raw url", "additionally failed to delete created gist abc123: HTTP 502: Bad Gateway"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to contain %q", err, want)
		}
	}
	if got := manifestIDs(t); !slices.Equal(got, []string{"abc123"}) {
		t.Fatalf("remaining = %v, want failed rollback tracked for retry", got)
	}
	calls := stubGist(t, "", nil, nil)
	if deleted, kept, err := Clean(true, 0, ""); err != nil || deleted != 1 || kept != 0 {
		t.Fatalf("retry: deleted=%d kept=%d err=%v", deleted, kept, err)
	}
	if got := argvs(calls()); !reflect.DeepEqual(got, [][]string{deleteArgv}) {
		t.Fatalf("retry calls = %q, want a delete of abc123", got)
	}
}

// Without a gist id there is nothing to roll back: the error carries what gh
// said and no delete runs.
func TestPublishGistFailsWithoutGistID(t *testing.T) {
	for _, tt := range []struct {
		name    string
		out     string
		err     error
		wantErr string
	}{
		{name: "gh api fails", err: &exitErr{code: 1, msg: "gh: exit status 1: gh: Validation Failed (HTTP 422)"}, wantErr: "creating gist: gh: exit status 1: gh: Validation Failed (HTTP 422)"},
		{name: "output is not JSON", out: "not json\n", wantErr: `reading created gist from gh output "not json"`},
		{name: "no output", wantErr: `reading created gist from gh output ""`},
		{name: "no id", out: `{"id":null,"raw_url":"https://gist.githubusercontent.com/u/x/raw/0/info"}`, wantErr: "could not determine gist id from gh output"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			withManifest(t, time.Now())
			calls := stubGist(t, tt.out, tt.err, nil)

			_, err := Publish("", []byte("{}"))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want %q", err, tt.wantErr)
			}
			if strings.Contains(err.Error(), "gh auth login") {
				t.Errorf("error = %q blames authentication", err)
			}
			if got := argvs(calls()); !reflect.DeepEqual(got, [][]string{createArgv}) {
				t.Fatalf("gh calls = %q, want only the create", got)
			}
		})
	}
}

// With no usable gh login, publishing is what finds out: it fails with
// 'gh auth login' guidance and keeps gh's own message.
func TestPublishGistExplainsAuthFailures(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
	}{
		{"no credentials", &exitErr{code: ghExitAuth, msg: "gh: exit status 4: To get started with GitHub CLI, please run:  gh auth login"}},
		{"token rejected", &exitErr{code: 1, msg: "gh: exit status 1: gh: Bad credentials (HTTP 401)"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			withManifest(t, time.Now())
			calls := stubGist(t, "", tt.err, nil)

			_, err := Publish("", []byte("{}"))
			if want := "gh is not authenticated; run 'gh auth login': " + tt.err.Error(); err == nil || err.Error() != want {
				t.Fatalf("error = %v, want %q", err, want)
			}
			if !errors.Is(err, tt.err) {
				t.Errorf("error %q does not wrap gh's error", err)
			}
			if got := argvs(calls()); !reflect.DeepEqual(got, [][]string{createArgv}) {
				t.Fatalf("gh calls = %q, want only the create", got)
			}
		})
	}
}

// EnsureGistAvailable only looks gh up; gh's login is checked by the publish.
func TestEnsureGistAvailableStartsNoProcess(t *testing.T) {
	withManifest(t, time.Now())
	run = func([]byte, string, ...string) ([]byte, error) {
		t.Error("EnsureGistAvailable started a process")
		return nil, errors.New("unexpected command")
	}

	dir := t.TempDir()
	name := "gh"
	if runtime.GOOS == "windows" {
		name = "gh.exe"
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if err := EnsureGistAvailable(); err != nil {
		t.Fatalf("EnsureGistAvailable with gh on PATH: %v", err)
	}

	t.Setenv("PATH", t.TempDir())
	err := EnsureGistAvailable()
	if err == nil || !strings.Contains(err.Error(), "the GitHub CLI (gh) is required") {
		t.Fatalf("EnsureGistAvailable without gh = %v, want the install guidance", err)
	}
}

// TestHelperProcessExit is not a real test. TestIsGHAuthErrorReadsExitStatus
// runs the test binary as a child that exits with LABELHOST_HELPER_EXIT.
func TestHelperProcessExit(t *testing.T) {
	code := os.Getenv("LABELHOST_HELPER_EXIT")
	if code == "" {
		return
	}
	n, err := strconv.Atoi(code)
	if err != nil {
		os.Exit(2)
	}
	fmt.Fprintln(os.Stderr, "To get started with GitHub CLI, please run:  gh auth login")
	os.Exit(n)
}

// gh's auth exit status has to survive run's error wrapping.
func TestIsGHAuthErrorReadsExitStatus(t *testing.T) {
	for _, tt := range []struct {
		code string
		want bool
	}{{strconv.Itoa(ghExitAuth), true}, {"1", false}} {
		t.Setenv("LABELHOST_HELPER_EXIT", tt.code)
		_, err := run(nil, os.Args[0], "-test.run=^TestHelperProcessExit$")
		if err == nil {
			t.Fatalf("helper exiting %s returned no error", tt.code)
		}
		if got := isGHAuthError(err); got != tt.want {
			t.Errorf("isGHAuthError(%q) = %v, want %v", err, got, tt.want)
		}
	}
}

func TestHaltsGistDeletes(t *testing.T) {
	for _, tt := range []struct {
		name        string
		err         error
		auth, halts bool
	}{
		{"no credentials", &exitErr{code: ghExitAuth, msg: "To get started with GitHub CLI, please run:  gh auth login"}, true, true},
		{"no credentials, wrapped", fmt.Errorf("gh: %w: To get started", &exitErr{code: ghExitAuth}), true, true},
		{"token rejected by gh api", &fakeErr{"gh: exit status 1: gh: Bad credentials (HTTP 401)"}, true, true},
		{"token rejected by gh gist delete", &fakeErr{"gh: exit status 1: HTTP 401: Bad credentials (https://api.github.com/gists/abc)\nTry authenticating with:  gh auth login"}, true, true},
		{"secondary rate limit", &fakeErr{"gh: exit status 1: HTTP 403: You have exceeded a secondary rate limit. Please wait a few minutes before you try again."}, false, true},
		{"primary rate limit", &fakeErr{"gh: exit status 1: HTTP 403: API rate limit exceeded for user ID 1."}, false, true},
		{"too many requests", &fakeErr{"gh: exit status 1: HTTP 429: Too Many Requests"}, false, true},
		{"not found", &fakeErr{"gh: exit status 1: HTTP 404: Not Found"}, false, false},
		{"other exit status", &exitErr{code: 1, msg: "gh: exit status 1: boom"}, false, false},
		{"network", &fakeErr{"dial tcp: connection refused"}, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := isGHAuthError(tt.err); got != tt.auth {
				t.Errorf("isGHAuthError = %v, want %v", got, tt.auth)
			}
			if got := haltsGistDeletes(tt.err); got != tt.halts {
				t.Errorf("haltsGistDeletes = %v, want %v", got, tt.halts)
			}
		})
	}
}

type fakeErr struct{ msg string }

func (e *fakeErr) Error() string { return e.msg }

// exitErr is a failed command's error with an exit status, like
// *exec.ExitError.
type exitErr struct {
	code int
	msg  string
}

func (e *exitErr) Error() string { return e.msg }
func (e *exitErr) ExitCode() int { return e.code }

// SEC-004 regression: cleaning with nothing tracked (or nothing deleted) must
// not create or rewrite the manifest file.
func TestCleanNoopWritesNothing(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "label_gists.json")
	manifestPathFunc = func() string { return manifest }
	t.Cleanup(func() { manifestPathFunc = defaultManifestPath })

	deleted, kept, err := Clean(true, time.Hour, "")
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	if deleted != 0 || kept != 0 {
		t.Fatalf("deleted=%d kept=%d, want 0/0", deleted, kept)
	}
	if _, err := os.Stat(manifest); !os.IsNotExist(err) {
		t.Fatalf("manifest was written by a no-op clean")
	}
}

// When deletions fail, the manifest content must stay byte-identical.
func TestCleanAllFailuresWritesNothing(t *testing.T) {
	base := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	manifest := filepath.Join(dir, "label_gists.json")
	manifestPathFunc = func() string { return manifest }
	nowFunc = func() time.Time { return base }
	origRun := run
	t.Cleanup(func() {
		manifestPathFunc = defaultManifestPath
		nowFunc = time.Now
		run = origRun
	})

	if err := Record(Published{ID: "flaky", Kind: kindGist}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}

	stubRun(map[string]string{"flaky": "boom"})
	deleted, kept, err := Clean(true, time.Hour, "")
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	if deleted != 0 || kept != 1 {
		t.Fatalf("deleted=%d kept=%d, want 0/1", deleted, kept)
	}
	after, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("manifest rewritten despite no deletions:\nbefore: %s\nafter: %s", before, after)
	}
}

// TestCleanRetiresDeletedURLs covers both cleanup paths: only a source that was
// actually deleted, and has a URL, moves to the retired ledger. Failed deletes
// and fresh sources stay tracked and are not retired.
func TestCleanRetiresDeletedURLs(t *testing.T) {
	base := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name  string
		clean func() error
	}{
		{"GC", func() error { return GC(time.Hour, "") }},
		{"Clean", func() error { _, _, err := Clean(false, time.Hour, ""); return err }},
	} {
		t.Run(test.name, func(t *testing.T) {
			withManifest(t, base.Add(-100*time.Hour))
			for _, id := range []string{"ok", "bad", "nourl"} {
				url := "https://hook.example/" + id + "/|neuroglancer-precomputed:"
				if id == "nourl" {
					url = ""
				}
				if err := Record(Published{ID: id, URL: url, Kind: kindGist}); err != nil {
					t.Fatal(err)
				}
			}
			nowFunc = func() time.Time { return base }
			fresh := "https://hook.example/fresh/|neuroglancer-precomputed:"
			if err := Record(Published{ID: "fresh", URL: fresh, Kind: kindGist}); err != nil {
				t.Fatal(err)
			}
			stubRun(map[string]string{"bad": "HTTP 404: Not Found"})

			if err := test.clean(); err != nil {
				t.Fatal(err)
			}

			retired, err := readRetired()
			if err != nil {
				t.Fatal(err)
			}
			want := []retiredEntry{{URL: "https://hook.example/ok/|neuroglancer-precomputed:", RetiredAt: base}}
			if !reflect.DeepEqual(retired, want) {
				t.Errorf("retired = %v, want %v", retired, want)
			}
			if got := RetiredURLs(); !reflect.DeepEqual(got, []string{want[0].URL}) {
				t.Errorf("RetiredURLs = %v, want %v", got, []string{want[0].URL})
			}
			recorded := RecordedURLs()
			sort.Strings(recorded)
			if wantRecorded := []string{"https://hook.example/bad/|neuroglancer-precomputed:", fresh}; !reflect.DeepEqual(recorded, wantRecorded) {
				t.Errorf("RecordedURLs = %v, want %v", recorded, wantRecorded)
			}
		})
	}
}

// A cleanup that deletes nothing must not create the retired ledger either.
func TestCleanWithoutDeletionsWritesNoRetiredLedger(t *testing.T) {
	for _, test := range []struct {
		name   string
		record bool
	}{
		{name: "nothing tracked"},
		{name: "every delete fails", record: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			withManifest(t, time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC))
			if test.record {
				if err := Record(Published{ID: "flaky", URL: "https://hook.example/flaky/", Kind: kindGist}); err != nil {
					t.Fatal(err)
				}
			}
			stubRun(map[string]string{"flaky": "boom"})

			if _, _, err := Clean(true, time.Hour, ""); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(retiredPath()); !os.IsNotExist(err) {
				t.Fatalf("retired ledger written by a cleanup that deleted nothing (stat err %v)", err)
			}
		})
	}
}

func TestRetireKeepsNewestURLs(t *testing.T) {
	base := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	withManifest(t, base)
	old := make([]retiredEntry, maxRetired)
	for i := range old {
		old[i] = retiredEntry{URL: fmt.Sprintf("https://hook.example/old-%d/", i), RetiredAt: base.Add(-time.Hour)}
	}
	if err := writeList(retiredPath(), old); err != nil {
		t.Fatal(err)
	}

	// Retiring a URL that is already in the ledger moves it to the end rather
	// than listing it twice; the oldest entries make room for the new ones.
	again := old[5].URL
	if err := retire([]entry{{URL: "https://hook.example/new/"}, {URL: again}, {URL: ""}}); err != nil {
		t.Fatal(err)
	}

	retired, err := readRetired()
	if err != nil {
		t.Fatal(err)
	}
	if len(retired) != maxRetired {
		t.Fatalf("ledger holds %d URLs, want %d", len(retired), maxRetired)
	}
	if got, want := retired[0].URL, old[1].URL; got != want {
		t.Errorf("oldest kept = %q, want %q (only old-0 dropped)", got, want)
	}
	tail := []retiredEntry{{URL: "https://hook.example/new/", RetiredAt: base}, {URL: again, RetiredAt: base}}
	if got := retired[len(retired)-2:]; !reflect.DeepEqual(got, tail) {
		t.Errorf("newest = %v, want %v", got, tail)
	}
	for _, r := range retired[:len(retired)-2] {
		if r.URL == again {
			t.Fatalf("%q is listed twice", again)
		}
	}
}

func TestRetireKeepsLastOccurrenceWithinCleanup(t *testing.T) {
	withManifest(t, time.Now())
	deleted := make([]entry, maxRetired+2)
	for i := range deleted {
		deleted[i].URL = fmt.Sprintf("https://hook.example/%d/", i)
	}
	deleted[maxRetired+1].URL = deleted[0].URL
	if err := retire(deleted); err != nil {
		t.Fatal(err)
	}
	got := retiredLedgerURLs(t)
	if len(got) != maxRetired || got[0] != deleted[2].URL || got[len(got)-1] != deleted[0].URL {
		t.Fatal("a reused URL must displace the oldest other URL, not be forgotten")
	}
}

// A hook may publish every run to the same URL. Once published again, that URL
// is live, and the retired ledger must not make commands drop it.
func TestRetiredURLsSkipsRepublishedURL(t *testing.T) {
	withManifest(t, time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC))
	url := "https://hook.example/fixed/|neuroglancer-precomputed:"
	if err := retire([]entry{{URL: url}}); err != nil {
		t.Fatal(err)
	}
	if got := RetiredURLs(); !reflect.DeepEqual(got, []string{url}) {
		t.Fatalf("RetiredURLs = %v, want %v", got, []string{url})
	}

	if err := Record(Published{ID: "fixed", URL: url, Kind: kindHook}); err != nil {
		t.Fatal(err)
	}
	if got := RetiredURLs(); len(got) != 0 {
		t.Fatalf("RetiredURLs = %v, want the republished URL left out", got)
	}
}

// The sources are gone by the time the ledger is written, so failing to write
// it warns but neither fails the cleanup nor keeps the deleted entries tracked.
func TestCleanWarnsWhenRetiredLedgerFails(t *testing.T) {
	withManifest(t, time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC))
	var warnings bytes.Buffer
	warnOut = &warnings
	t.Cleanup(func() { warnOut = os.Stderr })
	if err := Record(Published{ID: "ok", URL: "https://hook.example/ok/", Kind: kindGist}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(retiredPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	stubRun(nil)

	deleted, kept, err := Clean(true, time.Hour, "")
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	if deleted != 1 || kept != 0 {
		t.Fatalf("deleted=%d kept=%d, want 1/0", deleted, kept)
	}
	if entries, err := readManifest(); err != nil || len(entries) != 0 {
		t.Fatalf("manifest = %v (err %v), want the deleted entry gone", entries, err)
	}
	if !strings.Contains(warnings.String(), "Warning: could not record deleted label sources") {
		t.Fatalf("warnings = %q, want the ledger failure reported", warnings.String())
	}
}

// recordAt records sources as created at the given time.
func recordAt(t *testing.T, at time.Time, sources ...Published) {
	t.Helper()
	nowFunc = func() time.Time { return at }
	for _, p := range sources {
		if err := Record(p); err != nil {
			t.Fatal(err)
		}
	}
}

func gistSource(id string) Published {
	return Published{ID: id, URL: "https://gist.example/" + id + "/|neuroglancer-precomputed:", Kind: kindGist}
}

func hookSource(id string) Published {
	return Published{ID: id, URL: "https://hook.example/" + id + "/|neuroglancer-precomputed:", Kind: kindHook}
}

func manifestIDs(t *testing.T) []string {
	t.Helper()
	entries, err := readManifest()
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(entries))
	for i, e := range entries {
		ids[i] = e.ID
	}
	return ids
}

func retiredLedgerURLs(t *testing.T) []string {
	t.Helper()
	retired, err := readRetired()
	if err != nil {
		t.Fatal(err)
	}
	urls := make([]string, len(retired))
	for i, r := range retired {
		urls[i] = r.URL
	}
	return urls
}

// storeMax raises m to n when n is larger.
func storeMax(m *atomic.Int32, n int32) {
	for {
		cur := m.Load()
		if n <= cur || m.CompareAndSwap(cur, n) {
			return
		}
	}
}

// Gist deletes overlap, but never more than gistDeleteWorkers at once, and that
// bound stays small. Each delete is held until that many are in flight and a
// moment longer, so a bigger pool starts further deletes and is caught, and
// serial deletes fail the test instead of passing it slowly.
func TestCleanDeletesGistsConcurrentlyWithinBound(t *testing.T) {
	// Concurrent, yet few enough gh processes to stay clear of GitHub's
	// secondary rate limits.
	if gistDeleteWorkers < 2 || gistDeleteWorkers > 6 {
		t.Fatalf("gistDeleteWorkers = %d, want 2 to 6", gistDeleteWorkers)
	}
	base := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	withManifest(t, base)
	n := 3 * gistDeleteWorkers
	for i := range n {
		recordAt(t, base, gistSource(fmt.Sprintf("g%d", i)))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	release := make(chan struct{})
	var releaseOnce sync.Once
	var inFlight, maxInFlight, calls atomic.Int32
	run = func(_ []byte, name string, args ...string) ([]byte, error) {
		calls.Add(1)
		cur := inFlight.Add(1)
		defer inFlight.Add(-1)
		storeMax(&maxInFlight, cur)
		if cur == gistDeleteWorkers {
			// Every worker is busy. A pool with more workers would start
			// further deletes while these are held.
			time.AfterFunc(100*time.Millisecond, func() { releaseOnce.Do(func() { close(release) }) })
		}
		select {
		case <-release:
			return nil, nil
		case <-ctx.Done():
			return nil, &fakeErr{"gist deletes never overlapped"}
		}
	}

	deleted, kept, err := Clean(true, time.Hour, "")
	if err != nil {
		t.Fatal(err)
	}
	if deleted != n || kept != 0 {
		t.Fatalf("deleted=%d kept=%d, want %d/0", deleted, kept, n)
	}
	if got := calls.Load(); got != int32(n) {
		t.Errorf("ran %d deletes, want %d", got, n)
	}
	if got := maxInFlight.Load(); got != gistDeleteWorkers {
		t.Errorf("at most %d deletes ran at once, want %d", got, gistDeleteWorkers)
	}
}

// Gist deletes finish in whatever order the network allows. The manifest and
// the retired ledger still list entries in manifest order, a failed delete
// keeps only its own entry, and fresh entries stay where they were.
func TestCleanKeepsManifestOrderWhenGistDeletesFinishOutOfOrder(t *testing.T) {
	base := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	withManifest(t, base)
	old := base.Add(-100 * time.Hour)
	// As many expired gists as workers, so all their deletes are in flight at
	// once, interleaved with fresh entries the cleanup must leave in place.
	ids := make([]string, gistDeleteWorkers)
	for i := range ids {
		ids[i] = fmt.Sprintf("g%d", i)
		recordAt(t, old, gistSource(ids[i]))
		if i%2 == 0 {
			recordAt(t, base, gistSource(fmt.Sprintf("fresh%d", i)))
		}
	}
	failing := ids[1]

	entries, err := readManifest()
	if err != nil {
		t.Fatal(err)
	}
	var wantKept, wantRetired []string
	for _, e := range entries {
		if strings.HasPrefix(e.ID, "fresh") || e.ID == failing {
			wantKept = append(wantKept, e.ID)
		} else {
			wantRetired = append(wantRetired, e.URL)
		}
	}

	// Every delete waits for all of them to start, then for the delete of the
	// next gist in the manifest to finish, so they finish in reverse order.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	allStarted := make(chan struct{})
	var started atomic.Int32
	finished := make(map[string]chan struct{}, len(ids))
	nextID := make(map[string]string, len(ids))
	for i, id := range ids {
		finished[id] = make(chan struct{})
		if i+1 < len(ids) {
			nextID[id] = ids[i+1]
		}
	}
	var mu sync.Mutex
	var finishOrder []string
	run = func(_ []byte, name string, args ...string) ([]byte, error) {
		id := args[len(args)-1]
		if started.Add(1) == int32(len(ids)) {
			close(allStarted)
		}
		wait := []<-chan struct{}{allStarted}
		if next, ok := nextID[id]; ok {
			wait = append(wait, finished[next])
		}
		for _, ch := range wait {
			select {
			case <-ch:
			case <-ctx.Done():
				return nil, &fakeErr{"deletes did not all start"}
			}
		}
		defer close(finished[id])
		mu.Lock()
		finishOrder = append(finishOrder, id)
		mu.Unlock()
		if id == failing {
			return nil, &fakeErr{"HTTP 502: Bad Gateway"}
		}
		return nil, nil
	}

	nowFunc = func() time.Time { return base }
	deleted, kept, err := Clean(false, time.Hour, "")
	if err != nil {
		t.Fatal(err)
	}
	if deleted != len(wantRetired) || kept != len(wantKept) {
		t.Fatalf("deleted=%d kept=%d, want %d/%d", deleted, kept, len(wantRetired), len(wantKept))
	}
	reversed := slices.Clone(ids)
	slices.Reverse(reversed)
	if !reflect.DeepEqual(finishOrder, reversed) {
		t.Fatalf("deletes finished in order %v, want %v (the test must finish them out of manifest order)", finishOrder, reversed)
	}
	if got := manifestIDs(t); !reflect.DeepEqual(got, wantKept) {
		t.Errorf("manifest = %v, want %v", got, wantKept)
	}
	if got := retiredLedgerURLs(t); !reflect.DeepEqual(got, wantRetired) {
		t.Errorf("retired ledger = %v, want %v", got, wantRetired)
	}
}

// Hook cleanups still run one at a time, in manifest order, beside the gist
// deletes. A hook's failure never stops the later hooks, whatever it prints.
func TestCleanRunsHookDeletesSerially(t *testing.T) {
	base := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	withManifest(t, base)
	var sources []Published
	for i := range 3 {
		sources = append(sources, hookSource(fmt.Sprintf("h%d", i)), gistSource(fmt.Sprintf("g%d", i)))
	}
	recordAt(t, base.Add(-100*time.Hour), sources...)

	var hooksInFlight, maxHooksInFlight atomic.Int32
	var mu sync.Mutex
	var hookOrder []string
	run = func(_ []byte, name string, args ...string) ([]byte, error) {
		if name == "gh" {
			return nil, nil
		}
		if name != "myhook" || len(args) != 2 || args[0] != "clean" {
			t.Errorf("unexpected command %s %q", name, args)
			return nil, errors.New("unexpected command")
		}
		storeMax(&maxHooksInFlight, hooksInFlight.Add(1))
		defer hooksInFlight.Add(-1)
		mu.Lock()
		hookOrder = append(hookOrder, args[1])
		mu.Unlock()
		// Long enough for concurrent hook calls to overlap.
		time.Sleep(20 * time.Millisecond)
		if args[1] == "h1" {
			return nil, &fakeErr{"HTTP 401: rate limit exceeded"}
		}
		return nil, nil
	}

	nowFunc = func() time.Time { return base }
	deleted, kept, err := Clean(false, time.Hour, "myhook")
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 5 || kept != 1 {
		t.Fatalf("deleted=%d kept=%d, want 5/1", deleted, kept)
	}
	if want := []string{"h0", "h1", "h2"}; !reflect.DeepEqual(hookOrder, want) {
		t.Errorf("hook cleanups ran in order %v, want %v", hookOrder, want)
	}
	if got := maxHooksInFlight.Load(); got != 1 {
		t.Errorf("%d hook cleanups ran at once, want 1", got)
	}
	if got := manifestIDs(t); !reflect.DeepEqual(got, []string{"h1"}) {
		t.Errorf("manifest = %v, want only the failed hook entry", got)
	}
	var wantRetired []string
	for _, p := range sources {
		if p.ID != "h1" {
			wantRetired = append(wantRetired, p.URL)
		}
	}
	if got := retiredLedgerURLs(t); !reflect.DeepEqual(got, wantRetired) {
		t.Errorf("retired ledger = %v, want %v", got, wantRetired)
	}
}

// When a gist delete shows that gh has no usable login, or that GitHub is rate
// limiting the account, the deletes not yet started are skipped: at most one
// per worker runs, every entry stays tracked, and nothing is written. Other
// failures do not stop the rest.
func TestCleanStopsGistDeletesThatWouldAllFail(t *testing.T) {
	for _, tt := range []struct {
		name  string
		err   error
		halts bool
	}{
		{"gh has no credentials", &exitErr{code: ghExitAuth, msg: "gh: exit status 4: To get started with GitHub CLI, please run:  gh auth login"}, true},
		{"gh token rejected", &fakeErr{"gh: exit status 1: HTTP 401: Bad credentials (https://api.github.com/gists/x)"}, true},
		{"secondary rate limit", &fakeErr{"gh: exit status 1: HTTP 403: You have exceeded a secondary rate limit. Please wait a few minutes before you try again."}, true},
		{"gist not visible", &fakeErr{"gh: exit status 1: HTTP 404: Not Found"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			base := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
			withManifest(t, base)
			n := 3 * gistDeleteWorkers
			for i := range n {
				recordAt(t, base, gistSource(fmt.Sprintf("g%d", i)))
			}
			before, err := os.ReadFile(manifestPathFunc())
			if err != nil {
				t.Fatal(err)
			}
			var calls atomic.Int32
			run = func([]byte, string, ...string) ([]byte, error) {
				calls.Add(1)
				return nil, tt.err
			}

			deleted, kept, err := Clean(true, time.Hour, "")
			if err != nil {
				t.Fatal(err)
			}
			if deleted != 0 || kept != n {
				t.Fatalf("deleted=%d kept=%d, want 0/%d", deleted, kept, n)
			}
			got := calls.Load()
			if tt.halts && got > gistDeleteWorkers {
				t.Errorf("ran %d deletes, want at most %d after a failure every delete shares", got, gistDeleteWorkers)
			}
			if !tt.halts && got != int32(n) {
				t.Errorf("ran %d deletes, want all %d", got, n)
			}
			after, err := os.ReadFile(manifestPathFunc())
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("manifest rewritten by a cleanup that deleted nothing")
			}
			if _, err := os.Stat(retiredPath()); !os.IsNotExist(err) {
				t.Errorf("retired ledger written by a cleanup that deleted nothing (stat err %v)", err)
			}
		})
	}
}
