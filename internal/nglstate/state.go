// Copyright 2026 Yigit Yargili
// SPDX-License-Identifier: Apache-2.0

package nglstate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"crantcli/internal/clipboard"
)

// StateSource describes where the state was loaded from.
type StateSource string

// maxStateBytes bounds state documents read from stdin and files; legitimate
// Neuroglancer scenes are a few MiB at most.
const maxStateBytes = 64 << 20

var (
	stateClipboardRead           = clipboard.Read
	stateWarningWriter io.Writer = os.Stderr
)

const (
	SourceURL       StateSource = "url"
	SourceFile      StateSource = "file"
	SourceStdin     StateSource = "stdin"
	SourceClipboard StateSource = "clipboard"
	SourceTemplate  StateSource = "template"
)

// LoadResult holds a loaded state and its source.
type LoadResult struct {
	State  map[string]interface{}
	Source StateSource
	// OriginalURL is set when the state was read from a URL: decoded from
	// its fragment or, for a Share link, fetched from where it is stored.
	OriginalURL string
	// Remote is set when OriginalURL is a Share link whose state was fetched.
	Remote *RemoteState
	// OutputURL is set when state output is written as a Neuroglancer URL.
	OutputURL string
}

// SourceDescription says where the state came from, as in "State loaded
// from clipboard". For a Share link it also names the stored state, since
// the link the user copied does not contain it.
func (r *LoadResult) SourceDescription() string {
	if r.Remote == nil {
		return string(r.Source)
	}
	return fmt.Sprintf("%s (resolved Share link %q)", r.Source, r.Remote.Location)
}

// errNoInputState reports that neither --state, stdin, nor the clipboard
// supplied a state.
var errNoInputState = errors.New("no state given: pass --state, pipe state JSON on stdin, or copy a Neuroglancer URL")

// LoadState loads a Neuroglancer state using smart resolution:
// 1. If stateArg is an existing file path, read it
// 2. If stateArg is a Neuroglancer URL, decode it (fetching a Share link's state)
// 3. If stateArg is empty, try stdin (if not a terminal)
// 4. If stdin is empty, try clipboard for a Neuroglancer URL or Share link
// 5. If generate is true or nothing found, use default template
func LoadState(stateArg string, generate bool) (*LoadResult, error) {
	return loadState(stateArg, generate, true)
}

// LoadInputState resolves a state the way LoadState does without generate,
// but returns an error instead of falling back to a default state. Commands
// that update the user's own state use it, since editing a default scene
// would not do what was asked.
func LoadInputState(stateArg string) (*LoadResult, error) {
	return loadState(stateArg, false, false)
}

func loadState(stateArg string, generate, useDefault bool) (*LoadResult, error) {
	// Explicit --state argument
	if stateArg != "" {
		// Prefer existing files, even if the filename contains URL-like substrings
		// such as "neuroglancer".
		data, readErr := ReadStateFile(stateArg)
		if readErr == nil {
			state, err := parseJSON(data)
			if err != nil {
				return nil, fmt.Errorf("parsing state file %q: %w", stateArg, err)
			}
			return &LoadResult{State: state, Source: SourceFile}, nil
		}
		// Fall back to URL decoding only when the argument does not name an
		// existing path. Very long URLs are not valid paths (ReadFile may return
		// ENAMETOOLONG), so os.Stat also fails and they still decode as URLs.
		if IsNeuroglancerURL(stateArg) {
			if _, statErr := os.Stat(stateArg); statErr != nil && !os.IsPermission(statErr) {
				state, remote, err := decodeStateURL(stateArg)
				if err != nil {
					return nil, fmt.Errorf("decoding URL: %w", err)
				}
				return &LoadResult{State: state, Source: SourceURL, OriginalURL: stateArg, Remote: remote}, nil
			}
		}

		return nil, fmt.Errorf("reading state file %q: %w", stateArg, readErr)
	}

	// Try stdin if it's not a terminal
	if !isTerminal(os.Stdin) {
		data, err := readStateBytes(os.Stdin)
		if err != nil {
			return nil, fmt.Errorf("reading stdin: %w", err)
		}
		if len(bytes.TrimSpace(data)) > 0 {
			state, err := parseJSON(data)
			if err != nil {
				return nil, fmt.Errorf("parsing stdin: %w", err)
			}
			return &LoadResult{State: state, Source: SourceStdin}, nil
		}
	}

	// Try clipboard. An unavailable optional clipboard still permits the
	// documented default-state fallback, but it must not be silent. A value
	// that identifies itself as a Neuroglancer URL without a state fragment is
	// just the bare viewer link, so it also falls back with a warning. A
	// fragment that will not decode is treated as intentional; malformed state
	// is therefore an error rather than a quiet switch to an unrelated
	// template. A Share link is intentional too: its state is fetched from
	// where the link says it is stored, and when that is not possible the
	// error names the link and the way around it, since the user may not know
	// the clipboard is being read at all.
	if !generate {
		clip, clipErr := stateClipboardRead()
		if clipErr != nil {
			if !useDefault {
				return nil, fmt.Errorf("%w (clipboard input unavailable: %v)", errNoInputState, clipErr)
			}
			fmt.Fprintf(stateWarningWriter, "Warning: clipboard input unavailable; using the default state: %v\n", clipErr)
		} else if IsNeuroglancerURL(clip) {
			state, remote, err := decodeStateURL(clip)
			var stored *remoteStateError
			var fetchErr *remoteFetchError
			if errors.Is(err, errNoFragment) {
				if !useDefault {
					return nil, fmt.Errorf("%w (the clipboard holds a Neuroglancer viewer URL without a state fragment)", errNoInputState)
				}
				fmt.Fprintln(stateWarningWriter, "Warning: clipboard holds a Neuroglancer viewer URL without a state fragment; using the default state")
			} else if errors.As(err, &stored) {
				return nil, fmt.Errorf("the clipboard holds a Neuroglancer Share link to %q, whose state crantcli cannot load; copy the URL from the viewer's address bar instead, or pass --state", stored.location)
			} else if errors.As(err, &fetchErr) {
				return nil, fmt.Errorf("the clipboard holds a Neuroglancer Share link, but %w; to load the view without fetching it, copy the URL from the viewer's address bar instead", err)
			} else if err != nil {
				return nil, fmt.Errorf("decoding clipboard URL: %w", err)
			} else {
				return &LoadResult{State: state, Source: SourceClipboard, OriginalURL: clip, Remote: remote}, nil
			}
		}
	}

	if !useDefault {
		return nil, errNoInputState
	}

	// A broken custom default still falls back, but tell the user which
	// scene they are about to edit.
	if data, err := ReadDefaultState(); err != nil {
		fmt.Fprintf(stateWarningWriter, "Warning: cannot read custom default state; using the built-in template: %v\n", err)
	} else if data != nil {
		state, err := parseJSON(data)
		if err == nil {
			return &LoadResult{State: state, Source: SourceTemplate}, nil
		}
		fmt.Fprintf(stateWarningWriter, "Warning: invalid custom default state; using the built-in template: %v\n", err)
	}

	// Fallback: generate from embedded template
	state, err := parseJSON(DefaultScene)
	if err != nil {
		return nil, fmt.Errorf("parsing default template: %w", err)
	}
	return &LoadResult{State: state, Source: SourceTemplate}, nil
}

// WriteState preserves the legacy no-browser API for state-editing commands.
// New callers that also need a browser handoff should use DeliverState so all
// destinations are attempted independently.
func WriteState(result *LoadResult, outputFile string) error {
	return DeliverState(result, DeliveryOptions{OutputFile: outputFile})
}

// ReadStateFile reads a scene without allowing a large file or unbounded
// stream to exhaust memory.
func ReadStateFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > maxStateBytes {
		return nil, fmt.Errorf("state exceeds %d bytes", maxStateBytes)
	}
	// The size may change after Stat, or be unknown for a pipe or device.
	return readStateBytes(f)
}

func readStateBytes(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxStateBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxStateBytes {
		return nil, fmt.Errorf("state exceeds %d bytes", maxStateBytes)
	}
	return data, nil
}

func parseJSON(data []byte) (map[string]interface{}, error) {
	// Numeric root IDs can exceed float64's exact integer range. Keep their
	// decimal spelling for segment matching and for untouched scene fields.
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var state map[string]interface{}
	if err := dec.Decode(&state); err != nil {
		return nil, err
	}
	if len(bytes.Trim(data[dec.InputOffset():], " \t\r\n")) != 0 {
		return nil, errors.New("unexpected data after state JSON")
	}
	// "null" unmarshals into a nil map without an error.
	if state == nil {
		return nil, errors.New("expected a JSON object, got null")
	}
	return state, nil
}

func writeToFile(state map[string]interface{}, path string) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling state: %w", err)
	}
	// 0600: states can embed capability URLs (e.g. unlisted-gist label sources).
	if err := writeFile0600(path, append(data, '\n')); err != nil {
		return fmt.Errorf("writing file %q: %w", path, err)
	}
	fmt.Fprintf(os.Stderr, "Wrote state to %s\n", path)
	return nil
}

// writeFile0600 stages regular files beside their destination so a failed
// write never truncates the input scene or the previous custom default.
func writeFile0600(path string, data []byte) error {
	// Pretty-printing can make a valid input too large to read back.
	if len(data) > maxStateBytes {
		return fmt.Errorf("formatted state exceeds %d bytes", maxStateBytes)
	}
	entry, err := os.Lstat(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if entry != nil {
		// Check writability even when directory permissions alone would
		// allow a rename. O_CREATE also follows a dangling symlink.
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0o600)
		if err != nil {
			return err
		}
		target, err := f.Stat()
		if err != nil {
			f.Close()
			return err
		}
		if !target.Mode().IsRegular() {
			// Devices and pipes must be written in place.
			_, err := f.Write(data)
			return errors.Join(err, f.Close())
		}
		if err := f.Close(); err != nil {
			return err
		}
		if entry.Mode()&os.ModeSymlink != 0 {
			path, err = filepath.EvalSymlinks(path)
			if err != nil {
				return err
			}
		}
	}
	return replaceStateFile(path, bytes.NewReader(data))
}

func replaceStateFile(path string, data io.Reader) error {
	// CreateTemp uses 0600, including when replacing a less private file.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".crantcli-state-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := io.Copy(tmp, data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func writeStateJSON(w io.Writer, state map[string]interface{}) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling state: %w", err)
	}
	_, err = w.Write(append(data, '\n'))
	return err
}

func isTerminal(f *os.File) bool {
	stat, err := f.Stat()
	if err != nil {
		return true
	}
	return (stat.Mode() & os.ModeCharDevice) != 0
}
