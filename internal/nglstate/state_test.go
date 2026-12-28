// Copyright 2026 Yigit Yargili
// SPDX-License-Identifier: Apache-2.0

package nglstate

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEmbeddedDefaultScene(t *testing.T) {
	var scene struct {
		Layers []json.RawMessage `json:"layers"`
		Layout struct {
			Type string `json:"type"`
		} `json:"layout"`
	}
	if err := json.Unmarshal(DefaultScene, &scene); err != nil {
		t.Fatalf("embedded default scene is invalid JSON: %v", err)
	}
	if got, want := len(scene.Layers), 23; got != want {
		t.Fatalf("embedded default scene has %d layers, want %d", got, want)
	}
	if got, want := scene.Layout.Type, "3d"; got != want {
		t.Fatalf("embedded default scene layout = %q, want %q", got, want)
	}
}

func TestLoadState_PrefersExistingFileEvenIfNameLooksLikeURL(t *testing.T) {
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "neuroglancer_state.json")
	if err := os.WriteFile(statePath, []byte(`{"layers":[]}`), 0o600); err != nil {
		t.Fatalf("failed to write test state file: %v", err)
	}

	result, err := LoadState(statePath, false)
	if err != nil {
		t.Fatalf("LoadState failed: %v", err)
	}

	if result.Source != SourceFile {
		t.Fatalf("expected SourceFile, got %v", result.Source)
	}
	if result.State == nil {
		t.Fatal("expected non-nil state")
	}
	if _, ok := result.State["layers"]; !ok {
		t.Fatal("expected state to contain layers key")
	}
}

func TestLoadState_PrefersExistingPathSpelledAsURL(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot represent a relative path containing ':' and '//'")
	}

	root := t.TempDir()
	statePath := filepath.Join(root, "https:", "neuroglancer", "state.json")
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		t.Fatalf("create fixture directory: %v", err)
	}
	if err := os.WriteFile(statePath, []byte(`{"from":"file"}`), 0o600); err != nil {
		t.Fatalf("write fixture state: %v", err)
	}
	t.Chdir(root)

	result, err := LoadState("https://neuroglancer/state.json", false)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if result.Source != SourceFile {
		t.Fatalf("source = %q, want %q", result.Source, SourceFile)
	}
	if got := result.State["from"]; got != "file" {
		t.Fatalf("state from = %#v, want file", got)
	}
}

func TestLoadStateFromURL(t *testing.T) {
	const stateURL = `https://example.org/#!{"layers":[],"position":[1,2,3]}`

	result, err := LoadState(stateURL, false)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if result.Source != SourceURL {
		t.Fatalf("source = %q, want %q", result.Source, SourceURL)
	}
	if result.OriginalURL != stateURL {
		t.Fatalf("original URL = %q, want %q", result.OriginalURL, stateURL)
	}
	if _, ok := result.State["position"]; !ok {
		t.Fatal("decoded state is missing position")
	}
}

func TestLoadStateFromLongURL(t *testing.T) {
	// A path component longer than the filesystem allows fails the file read
	// with ENAMETOOLONG, not "not exist"; the URL must still be decoded.
	stateURL := `https://example.org/#!{"from":"url","padding":"` + strings.Repeat("a", 300) + `"}`

	result, err := LoadState(stateURL, false)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if result.Source != SourceURL {
		t.Fatalf("source = %q, want %q", result.Source, SourceURL)
	}
	if got := result.State["from"]; got != "url" {
		t.Fatalf("state from = %#v, want url", got)
	}
}

func TestLoadStateFromStdin(t *testing.T) {
	replaceStdin(t, `{"layers":[],"from":"stdin"}`)

	result, err := LoadState("", true)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if result.Source != SourceStdin {
		t.Fatalf("source = %q, want %q", result.Source, SourceStdin)
	}
	if got := result.State["from"]; got != "stdin" {
		t.Fatalf("state from = %#v, want stdin", got)
	}
}

func TestLoadStateClipboardDiagnostics(t *testing.T) {
	previousRead := stateClipboardRead
	previousWarnings := stateWarningWriter
	previousCachePath := testCachePath
	var warnings bytes.Buffer
	stateWarningWriter = &warnings
	testCachePath = t.TempDir()
	replaceStdin(t, "")
	t.Cleanup(func() {
		stateClipboardRead = previousRead
		stateWarningWriter = previousWarnings
		testCachePath = previousCachePath
	})

	t.Run("unavailable falls back with warning", func(t *testing.T) {
		warnings.Reset()
		stateClipboardRead = func() (string, error) { return "", errors.New("no desktop") }
		result, err := LoadState("", false)
		if err != nil {
			t.Fatalf("LoadState: %v", err)
		}
		if result.Source != SourceTemplate {
			t.Fatalf("source = %q, want template", result.Source)
		}
		if !strings.Contains(warnings.String(), "clipboard input unavailable") || !strings.Contains(warnings.String(), "no desktop") {
			t.Fatalf("warning = %q", warnings.String())
		}
	})

	t.Run("viewer URL without a state fragment falls back with warning", func(t *testing.T) {
		warnings.Reset()
		stateClipboardRead = func() (string, error) {
			return "https://spelunker.cave-explorer.org/", nil
		}
		result, err := LoadState("", false)
		if err != nil {
			t.Fatalf("LoadState: %v", err)
		}
		if result.Source != SourceTemplate {
			t.Fatalf("source = %q, want template", result.Source)
		}
		if !strings.Contains(warnings.String(), "without a state fragment") {
			t.Fatalf("warning = %q", warnings.String())
		}
	})

	t.Run("malformed state URL fails", func(t *testing.T) {
		warnings.Reset()
		stateClipboardRead = func() (string, error) {
			return "https://spelunker.cave-explorer.org/#!not-json", nil
		}
		_, err := LoadState("", false)
		if err == nil || !strings.Contains(err.Error(), "decoding clipboard URL") {
			t.Fatalf("LoadState error = %v, want clipboard decode error", err)
		}
	})

	t.Run("Share link fails naming the link", func(t *testing.T) {
		warnings.Reset()
		stateClipboardRead = func() (string, error) {
			return "https://spelunker.cave-explorer.org/#!middleauth+https://global.daf-apis.com/nglstate/api/v1/5195345298243584", nil
		}
		_, err := LoadState("", false)
		if err == nil || !strings.Contains(err.Error(), "the clipboard holds a Neuroglancer Share link") ||
			!strings.Contains(err.Error(), "nglstate/api/v1/5195345298243584") {
			t.Fatalf("LoadState error = %v, want a Share link error", err)
		}
		if warnings.Len() != 0 {
			t.Fatalf("unexpected warning %q", warnings.String())
		}
	})

	t.Run("valid state URL loads", func(t *testing.T) {
		warnings.Reset()
		stateClipboardRead = func() (string, error) {
			return "https://spelunker.cave-explorer.org/#!%7B%22layers%22:[]%7D", nil
		}
		result, err := LoadState("", false)
		if err != nil {
			t.Fatalf("LoadState: %v", err)
		}
		if result.Source != SourceClipboard {
			t.Fatalf("source = %q, want clipboard", result.Source)
		}
		if warnings.Len() != 0 {
			t.Fatalf("unexpected warning %q", warnings.String())
		}
	})
}

func TestLoadInputStateRefusesDefaults(t *testing.T) {
	previousRead := stateClipboardRead
	previousWarnings := stateWarningWriter
	previousCachePath := testCachePath
	var warnings bytes.Buffer
	stateWarningWriter = &warnings
	testCachePath = t.TempDir()
	replaceStdin(t, "")
	t.Cleanup(func() {
		stateClipboardRead = previousRead
		stateWarningWriter = previousWarnings
		testCachePath = previousCachePath
	})
	// A configured default must not stand in for the user's state either.
	if err := WriteDefaultState([]byte(`{"layers":[],"custom":true}`)); err != nil {
		t.Fatalf("WriteDefaultState: %v", err)
	}

	tests := []struct {
		name, clip string
		clipErr    error
		wantErr    string
	}{
		{"clipboard without a URL", "576460752669867599", nil, "no state given"},
		{"clipboard unavailable", "", errors.New("no desktop"), "clipboard input unavailable: no desktop"},
		{"viewer URL without a state fragment", "https://spelunker.cave-explorer.org/", nil, "without a state fragment"},
		{"Share link", "https://spelunker.cave-explorer.org/#!middleauth+https://global.daf-apis.com/nglstate/api/v1/5195345298243584", nil, "Neuroglancer Share link"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			warnings.Reset()
			stateClipboardRead = func() (string, error) { return tt.clip, tt.clipErr }
			result, err := LoadInputState("")
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("LoadInputState() = %+v, %v; want error containing %q", result, err, tt.wantErr)
			}
			if warnings.Len() != 0 {
				t.Errorf("unexpected warning %q", warnings.String())
			}
		})
	}

	t.Run("clipboard state loads", func(t *testing.T) {
		stateClipboardRead = func() (string, error) {
			return "https://spelunker.cave-explorer.org/#!%7B%22layers%22:[]%7D", nil
		}
		result, err := LoadInputState("")
		if err != nil || result.Source != SourceClipboard {
			t.Fatalf("LoadInputState() = %+v, %v; want clipboard state", result, err)
		}
	})
}

func TestLoadStateUsesCustomDefault(t *testing.T) {
	previousCachePath := testCachePath
	testCachePath = t.TempDir()
	t.Cleanup(func() {
		testCachePath = previousCachePath
	})
	replaceStdin(t, "")

	if err := WriteDefaultState([]byte(`{"layers":[],"custom":true}`)); err != nil {
		t.Fatalf("WriteDefaultState: %v", err)
	}
	result, err := LoadState("", true)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if result.Source != SourceTemplate {
		t.Fatalf("source = %q, want %q", result.Source, SourceTemplate)
	}
	if got := result.State["custom"]; got != true {
		t.Fatalf("custom = %#v, want true", got)
	}
}

func TestLoadStateIgnoresNullCustomDefault(t *testing.T) {
	previousCachePath := testCachePath
	previousWarnings := stateWarningWriter
	var warnings bytes.Buffer
	stateWarningWriter = &warnings
	testCachePath = t.TempDir()
	t.Cleanup(func() {
		testCachePath = previousCachePath
		stateWarningWriter = previousWarnings
	})
	replaceStdin(t, "")

	// Older change-def-state versions could store "null"; it must not stand
	// in for the built-in scene.
	if err := WriteDefaultState([]byte("null\n")); err != nil {
		t.Fatalf("WriteDefaultState: %v", err)
	}
	result, err := LoadState("", true)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if result.Source != SourceTemplate {
		t.Fatalf("source = %q, want %q", result.Source, SourceTemplate)
	}
	if _, ok := result.State["layers"]; !ok {
		t.Fatal("LoadState did not fall back to the built-in scene")
	}
	if !strings.Contains(warnings.String(), "invalid custom default state") {
		t.Fatalf("missing warning about ignored custom state: %q", warnings.String())
	}
}

func TestLoadStatePreservesNumericIDsThroughEdit(t *testing.T) {
	const id = "576460752669867599"
	replaceStdin(t, `{"layers":[{"type":"segmentation","segments":[`+id+`]}],"annotation":`+id+`}`)
	result, err := LoadState("", true)
	if err != nil {
		t.Fatal(err)
	}
	layer, _, err := FindSegmentationLayer(result.State, "")
	if err != nil {
		t.Fatal(err)
	}
	AddSegments(layer, []string{id, "42"}, false)
	url, err := EncodeURL(result.State, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(url, `"segments":["`+id+`","42"]`) || !strings.Contains(url, `"annotation":`+id) {
		t.Fatalf("numeric ID was changed or duplicated: %s", url)
	}
}

func TestLoadStateRejectsTrailingData(t *testing.T) {
	replaceStdin(t, `{"layers":[]} {"layers":[]}`)
	if _, err := LoadState("", true); err == nil || !strings.Contains(err.Error(), "parsing stdin") {
		t.Fatalf("LoadState error = %v, want multiple JSON documents rejected", err)
	}
}

func TestLoadStateRejectsOversizedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large.json")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, maxStateBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadState(path, false); err == nil || !strings.Contains(err.Error(), "state exceeds") {
		t.Fatalf("LoadState error = %v, want size limit error before JSON parsing", err)
	}
}

func TestLoadStateRejectsNullStdin(t *testing.T) {
	replaceStdin(t, "null\n")

	_, err := LoadState("", true)
	if err == nil || !strings.Contains(err.Error(), "parsing stdin") {
		t.Fatalf("LoadState() error = %v, want parsing stdin error", err)
	}
}

func TestLoadStateExplicitInputErrors(t *testing.T) {
	t.Run("invalid file JSON", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "state.json")
		if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
			t.Fatalf("write state: %v", err)
		}

		_, err := LoadState(path, false)
		if err == nil || !strings.Contains(err.Error(), "parsing state file") {
			t.Fatalf("LoadState() error = %v, want parsing state file error", err)
		}
	})

	t.Run("null file state", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "state.json")
		if err := os.WriteFile(path, []byte("null\n"), 0o600); err != nil {
			t.Fatalf("write state: %v", err)
		}

		_, err := LoadState(path, false)
		if err == nil || !strings.Contains(err.Error(), "parsing state file") {
			t.Fatalf("LoadState() error = %v, want parsing state file error", err)
		}
	})

	t.Run("missing file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "missing.json")

		_, err := LoadState(path, false)
		if err == nil || !strings.Contains(err.Error(), "reading state file") {
			t.Fatalf("LoadState() error = %v, want reading state file error", err)
		}
	})

	t.Run("invalid URL state", func(t *testing.T) {
		_, err := LoadState("https://example.org/#!not-json", false)
		if err == nil || !strings.Contains(err.Error(), "decoding URL") {
			t.Fatalf("LoadState() error = %v, want decoding URL error", err)
		}
	})
}

func TestWriteStateToFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	result := &LoadResult{
		State: map[string]interface{}{
			"layers": []interface{}{},
			"zoom":   float64(4),
		},
		Source: SourceStdin,
	}

	if err := WriteState(result, path); err != nil {
		t.Fatalf("WriteState: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read output state: %v", err)
	}
	if !strings.HasSuffix(string(data), "\n") {
		t.Fatal("output state does not end with a newline")
	}
	var got map[string]interface{}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("output is not valid JSON: %v", err)
	}
	if got["zoom"] != float64(4) {
		t.Fatalf("zoom = %#v, want 4", got["zoom"])
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat output state: %v", err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("output state permissions = 0o%o, want 0600", perm)
		}
	}
}

func replaceStdin(t *testing.T, content string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write stdin fixture: %v", err)
	}
	input, err := os.Open(path)
	if err != nil {
		t.Fatalf("open stdin fixture: %v", err)
	}

	previousStdin := os.Stdin
	os.Stdin = input
	t.Cleanup(func() {
		os.Stdin = previousStdin
		_ = input.Close()
	})
}
