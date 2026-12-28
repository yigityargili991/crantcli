# Work with Neuroglancer states

State-editing commands accept Neuroglancer URLs, JSON files, piped JSON, and clipboard URLs.

## Use an explicit URL or file

```bash
crantcli add --cell-type ER --state state.json --output result.json
crantcli add --cell-type ER --state "https://spelunker.cave-explorer.org/#!..."
```

An existing file takes precedence even if its filename contains URL-like text.
State files and piped JSON are limited to 64 MiB, including whitespace.

A link from the viewer's **Share** button works too, in the clipboard or with
`--state`: crantcli fetches the state it points to.
[Share links](../concepts/state-resolution.md#share-links) explains which
state servers it can sign in to.

## Pipe a state

```bash
crantcli change-def-state --builtin \
  | crantcli add --cell-type ER \
  > er-state.json
```

Piped JSON is read before the clipboard.

## Inspect a state

```bash
crantcli inspect --state result.json
```

`inspect` reports each layer’s name, type, and source, plus segment and color-entry counts for segmentation layers.

## Transfer known IDs from the clipboard

Copy root IDs separated by spaces, commas, or newlines, then run:

```bash
crantcli add --clipboard-ids
```

The IDs are deduplicated and appended to the target segmentation layer. Pass
`--replace` to replace the layer’s existing segment list instead.

!!! warning "`state-transfer` was removed in v0.23.0"
    `crantcli state-transfer` was deprecated in v0.22.4 and removed in v0.23.0,
    so invoking it now fails with `unknown command "state-transfer" for "crantcli"`.
    Use `crantcli add --clipboard-ids` instead:

    ```bash
    # before
    crantcli state-transfer --state base.json --labels

    # now (add --replace for the old replace-segments behavior)
    crantcli add --clipboard-ids --replace --state base.json --labels
    ```

    Two differences from `state-transfer`: `add --clipboard-ids` appends to the
    layer unless `--replace` is given, and when given a `--state` file or piped
    JSON without `--output` it writes formatted JSON to standard output rather
    than copying a URL to the clipboard.

`--clipboard-ids` only changes where the IDs come from. The base state is
resolved as usual: `--state`, then piped JSON, then the configured or built-in
template. The clipboard is never decoded as a state in this mode; its contents
are the IDs. Choose the base state and output explicitly when needed:

```bash
crantcli add --clipboard-ids \
  --state base.json \
  --output result.json \
  --layer "proofreadable seg" \
  --color turquoise
```

Piping JSON supplies the base state while the clipboard supplies the IDs; a
file or piped base state writes the result to standard output:

```bash
crantcli add --clipboard-ids < base.json > result.json
```

!!! warning
    `add --clipboard-ids --replace` replaces the selected layer’s existing
    segment list. Keep a copy of the base state if you may need that selection
    later.

## Configure a reusable default

```bash
crantcli change-def-state /path/to/preferred-state.json
crantcli change-def-state --show
crantcli change-def-state --reset
```

The configured JSON is stored at `~/.crantcli/default_state.json`.

## Generate the built-in state

Write the embedded CRANT scene to a file:

```bash
crantcli change-def-state --builtin > crant-scene.json
```

## Understand output behavior

With `--output`, the result is JSON written to that file. For regular files,
crantcli writes the complete result before replacing the destination. This
requires write access to the containing directory and space for the new file.
Other hard links to the old file still show its previous contents.

Without `--output`:

| Input source | Default output |
| --- | --- |
| Clipboard URL, explicit URL, or template | Neuroglancer URL copied to the clipboard |
| File or piped JSON | Formatted JSON on standard output |

If clipboard writing fails, crantcli warns and prints the URL to standard
output. The command still succeeds, because the URL reached you; it fails only
if no destination could be written at all.

`add --clipboard-ids` follows these output rules. The template (no `--state` and
no piped JSON) or a URL passed to `--state` copies the resulting URL to the
clipboard; a `--state` file or piped JSON writes JSON to standard output unless
`--output` is given. Linux Wayland/X11 clipboard support is built into the
binary; external clipboard tools are compatibility fallbacks only.

[Learn the full resolution order](../concepts/state-resolution.md)
