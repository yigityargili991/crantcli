// Copyright 2026 Yigit Yargili
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeGHScript stands in for gh. It logs the arguments of every call to
// $FAKE_GH_LOG, fails the way gh does without credentials when
// $FAKE_GH_UNAUTHENTICATED is set, and otherwise answers the gist POST with a
// created gist.
const fakeGHScript = `#!/bin/sh
printf '%s\n' "$*" >>"$FAKE_GH_LOG"
if [ -n "${FAKE_GH_UNAUTHENTICATED:-}" ]; then
  echo 'To get started with GitHub CLI, please run:  gh auth login' >&2
  exit 4
fi
case "$1" in
  api)
    cat >/dev/null
    printf '%s\n' '{"id":"g1","raw_url":"https://gist.githubusercontent.com/u/g1/raw/0123/info"}'
    ;;
  *)
    exit 1
    ;;
esac
`

// installFakeGH puts fakeGHScript first on PATH as gh, points HOME at a fresh
// directory for the label manifest, and returns the home directory and the
// path of the call log.
func installFakeGH(t *testing.T) (home, log string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake gh is a POSIX shell script")
	}
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(fakeGHScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	log = filepath.Join(t.TempDir(), "gh.log")
	t.Setenv("FAKE_GH_LOG", log)
	return home, log
}

// fakeGHCalls returns the logged arguments of each gh call.
func fakeGHCalls(t *testing.T, log string) []string {
	t.Helper()
	data, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

const gistNote = "Note: --labels publishes the queried root IDs"

// The default backend publishes with one gh call and no auth preflight, and
// says a gist was published only once it exists.
func TestAttachLabelsViaGistMakesOneGHCall(t *testing.T) {
	_, log := installFakeGH(t)

	layer := map[string]interface{}{"source": []interface{}{"graphene://x"}}
	var errOut bytes.Buffer
	if err := attachSegmentPropertyLabels(&errOut, []map[string]interface{}{layer}, []byte(`{}`), "cell_type", time.Hour, ""); err != nil {
		t.Fatal(err)
	}

	calls := fakeGHCalls(t, log)
	if len(calls) != 1 || !strings.HasPrefix(calls[0], "api --method POST gists --input - --jq ") {
		t.Fatalf("gh calls = %q, want only the gist POST", calls)
	}
	want := []interface{}{"graphene://x", map[string]interface{}{"url": "https://gist.githubusercontent.com/u/g1/raw/0123/|neuroglancer-precomputed:"}}
	if got := layer["source"]; !reflect.DeepEqual(got, want) {
		t.Errorf("source = %#v, want %#v", got, want)
	}
	out := errOut.String()
	note, attached := strings.Index(out, gistNote), strings.Index(out, "Attached cell_type labels (gist g1)")
	if note < 0 || attached < note {
		t.Errorf("stderr = %q, want the gist note, then the attach line", out)
	}
}

// Without a gh login the run fails with 'gh auth login' guidance and never
// claims a gist was published. The cleanup that runs first changes nothing:
// expired gists stay tracked and no file is written.
func TestAttachLabelsViaGistWithoutGHLogin(t *testing.T) {
	home, log := installFakeGH(t)
	t.Setenv("FAKE_GH_UNAUTHENTICATED", "1")

	manifestDir := filepath.Join(home, ".crantcli")
	if err := os.MkdirAll(manifestDir, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(manifestDir, "label_gists.json")
	tracked := []byte(`[
  {"id": "old1", "url": "https://gist.example/old1/|neuroglancer-precomputed:", "kind": "gist", "created_at": "2000-01-01T00:00:00Z"},
  {"id": "old2", "url": "https://gist.example/old2/|neuroglancer-precomputed:", "kind": "gist", "created_at": "2000-01-01T00:00:00Z"}
]
`)
	if err := os.WriteFile(manifest, tracked, 0o600); err != nil {
		t.Fatal(err)
	}

	layer := map[string]interface{}{"source": []interface{}{"graphene://x"}}
	var errOut bytes.Buffer
	err := attachSegmentPropertyLabels(&errOut, []map[string]interface{}{layer}, []byte(`{}`), "cell_type", time.Hour, "")
	if err == nil || !strings.Contains(err.Error(), "gh is not authenticated; run 'gh auth login'") {
		t.Fatalf("error = %v, want 'gh auth login' guidance", err)
	}
	if out := errOut.String(); strings.Contains(out, gistNote) || strings.Contains(out, "Attached") {
		t.Errorf("stderr = %q, want no claim that labels were published", out)
	}

	calls := fakeGHCalls(t, log)
	if len(calls) == 0 || !strings.HasPrefix(calls[len(calls)-1], "api --method POST gists ") {
		t.Fatalf("gh calls = %q, want the gist POST last", calls)
	}
	for _, call := range calls[:len(calls)-1] {
		if !strings.HasPrefix(call, "gist delete --yes -- old") {
			t.Errorf("gh calls = %q, want only expired-gist deletes before the POST", calls)
		}
	}
	if after, err := os.ReadFile(manifest); err != nil || !bytes.Equal(after, tracked) {
		t.Errorf("manifest = %q (err %v), want it untouched", after, err)
	}
	if _, err := os.Stat(filepath.Join(manifestDir, "label_sources_retired.json")); !os.IsNotExist(err) {
		t.Errorf("retired ledger written although nothing was deleted (stat err %v)", err)
	}
	if want := []interface{}{"graphene://x"}; !reflect.DeepEqual(layer["source"], want) {
		t.Errorf("source = %#v, want it unchanged", layer["source"])
	}
}
