# Changelog

## v0.23.2 - 2026-12-28

### Fixed

- `ask` now loads the local model on Windows instead of failing to open the
  model file path.

## v0.23.1 - 2026-12-28

### Fixed

- `doctor` no longer migrates credentials, removes old token files, or
  changes permissions, including with `--online`.
- Preserve large numeric IDs exactly when editing scenes. Limit state files
  to 64 MiB like piped JSON, and protect existing regular files from
  incomplete writes.
- Reject negative label cleanup ages, protect republished hook sources, and
  warn about failed deletions while keeping them tracked for retry.
- `ask` treats interrupted prompts as a refusal and rejects empty model files
  and directories. Installing a model leaves newer versions, other downloads,
  and unrelated files alone.

### Changed

- The documentation site now uses Zensical. Existing page URLs are unchanged,
  and long command examples wrap on narrow screens.

## v0.23.0 - 2026-12-09

### Changed

- `--labels` with the default GitHub gist backend publishes with one `gh api`
  call instead of three gh processes (`gh auth status`, `gh gist create`, and a
  lookup of the gist's raw URL), and no longer writes the labels to a temp
  file. A missing or rejected `gh` login is reported by that call, still with
  `run 'gh auth login'` guidance, and the note that labels go to an unlisted
  gist now prints once the gist exists.
- `labels --clean` and the `--labels-ttl` cleanup delete expired gists four at
  a time instead of one by one, and stop early when a failure would repeat for
  every remaining gist (no usable `gh` login, or a GitHub rate limit). Sources
  that were not deleted stay tracked for the next run, and hook-published
  sources are still cleaned one at a time.

### Removed

- Remove `crantcli state-transfer`, deprecated in v0.22.4. Invoking it now
  fails with `unknown command "state-transfer" for "crantcli"`. Use
  `crantcli add --clipboard-ids` instead (pass `--replace` to replace existing
  layer segments rather than appending; with a `--state` file or piped JSON and
  no `--output`, `add` writes JSON to stdout rather than copying a URL to the
  clipboard).
- Remove `crantcli lookup-column`, deprecated in v0.22.4. Invoking it now fails
  with `unknown command "lookup-column" for "crantcli"`. Use
  `crantcli root-info <root_id>` or `crantcli root-info --pos x,y,z` instead
  (with `--json` for machine-readable output).

## v0.22.4 - 2026-11-23

### Added

- Look up the nearest EPG/PEG column for a position with
  `crantcli root-info --pos x,y,z`. It prints only the `nearest_column`
  section, in text or with `--json`, omits the side fields that only a
  root-ID lookup has, and rejects the root-ID-only `--history-limit` and
  `--unfiltered` flags. `root-info` now takes exactly one of a root ID or
  `--pos`.
- Read root IDs from the clipboard and inject them with
  `crantcli add --clipboard-ids`, which replaces `state-transfer`. It appends
  to the layer by default; pass `--replace` for the old replace behavior, and
  it needs no SeaTable token unless `--labels` looks metadata up. The base
  state comes from `--state`, piped JSON, or the default template; the
  clipboard is read only as IDs.
- Print the embedded default scene with `crantcli change-def-state --builtin`,
  which replaces `generate`.
- Delete tracked label sources with `crantcli labels --clean`, which replaces
  `labels clean`. `--all`, `--older-than`, and `--labels-hook` work only with
  `--clean`.
- Run `crantcli doctor` to report the configured token sources, the
  default-state source, and the ask model, and with `--online` to check
  SeaTable and CAVE reachability, skipping a check whose token is not
  configured. It prints no token values.
- `crantcli update` prints the `CHANGELOG.md` sections released since the
  version it replaced, or a link to the release page when the changelog
  cannot be read.

### Changed

- `crantcli update` installs the newest release, release candidates
  included: it moves v0.22.3 to v0.22.4-rc1, and v0.22.4-rc1 to v0.22.4 once
  that is published. `install.sh` and `install.ps1` still install the latest
  final release. Tags that are not crantcli versions, such as the `raider-vN`
  model releases, are skipped.

- Deprecate `crantcli lookup-column`; use `crantcli root-info` with a root ID
  or `--pos x,y,z` instead. `lookup-column` still runs but is hidden from
  `--help`, and it will be removed in v0.25.0.
- Deprecate `crantcli generate`, `crantcli state-transfer`, and
  `crantcli labels clean`; use `crantcli change-def-state --builtin`,
  `crantcli add --clipboard-ids`, and `crantcli labels --clean` instead. They
  still run but are hidden from `--help`, and they will be removed in
  v0.25.0. Deprecated `state-transfer` keeps its old behavior: it always
  replaces the layer's segments and writes a URL to the clipboard without
  `--output`.
- `change-def-state` shows its JSON argument as optional in its usage line
  (`crantcli change-def-state [json-state]`), since `--builtin`, `--show`, and
  `--reset` take no argument, and its no-argument error names those flags too.
- `ask` only suggests command lines the CLI accepts: it no longer emits bare
  `root-info` or combines a root ID with `--pos`, no longer emits bare
  `change-def-state` or two of `--builtin`/`--show`/`--reset`, and never names
  a deprecated command.
- `ask`'s cleanup suggestions follow the request's wording: clean, delete,
  remove, prune, wipe, erase, and purge count, a negated mention ("don't
  clean") does not, and `--all` needs an explicit all or every indication. Its
  cleanup suggestions always include `--clean`, which `labels` needs before
  `--all` or `--older-than`.

### Fixed

- `add --color` with repeated `--cell-class`, `--cell-type`, or
  `--cell-subtype` flags no longer gives colors to a query group whose every
  neuron an earlier group already matched, such as a `--cell-type` inside a
  `--cell-class` given beside it. The other groups are colored as though that
  flag had not been given, and add reports the group as not colored, as
  `--color-by group` already did.
- `add` runs a `--cell-class`, `--cell-type`, or `--cell-subtype` value given
  more than once as one query group. A repeat no longer queries SeaTable a
  second time, reports its count twice, or shows up as an uncolored group.
- `add --clipboard-ids` validates the clipboard instead of injecting whatever
  it holds. A Neuroglancer state URL is rejected with an explanation: add
  copies its output URL back to the clipboard by default, so a second run
  finds that URL instead of root IDs. An entry that is not a decimal root ID
  is named in the error rather than passed through as a segment ID.
- Deprecated `state-transfer --labels` reports a missing SeaTable token with
  the same message the other SeaTable commands use.
- `doctor` warns without failing when the custom default state cannot be read
  or is not a JSON object, saying crantcli ignores it and uses the built-in
  template. It also reports a model named by `CRANTCLI_ASK_MODEL`, and names
  the SeaTable and CAVE token sources consistently.
- `root-info`'s full report prints display names for `side` and
  `nearest_column.side` in both text and `--json` instead of the raw SeaTable
  select-option IDs, and `side_relation` compares those resolved names.
  `root-info --pos` still omits both side fields.
- `root-info --pos ""` and `--pos=` fail with
  `--pos requires a position as x,y,z` instead of a root-ID error.
- Label sources that `labels --clean` or the `--labels-ttl` cleanup deleted no
  longer persist in states that still reference them. crantcli remembers the
  URLs it deleted (the newest 1,000, in
  `~/.crantcli/label_sources_retired.json`). The next `--labels` run replaces
  such a source instead of keeping it beside the new one, and `add --replace`
  drops it even without `--labels`. `add --replace` also drops the label
  source the built-in template ships for its own segments. Sources crantcli
  never published stay, and an `add` run without `--replace` or `--labels`
  leaves the layer's sources as they are. Sources deleted before this release
  are not remembered.

### Security

- Update golang.org/x/net to v0.62.0, which fixes two advisories in its `html`
  package (GO-2026-6860 and GO-2026-6866). crantcli does not import that
  package, so earlier releases were not affected.

## v0.22.3 - 2026-10-22

### Added

- Load the state a Neuroglancer Share link points to, whether the link is in
  the clipboard or passed with `--state`, and also when its fragment was
  percent-encoded. crantcli fetches it from the state server and carries on as
  with a URL that embeds the state, and the URL it writes still embeds it.
  Each token goes only to the exact host of the auth server that issued it,
  over https on the default port: the CAVE token to `proofreading.zetta.ai`,
  and a new optional global CAVE token to `global.daf-apis.com`, where
  Spelunker's Share button stores states. A link whose host is not ASCII is
  refused, since it can imitate another host, and an error never repeats a
  token the state server echoes back.
- Store the global CAVE token with `crantcli setup`, or set
  `CAVE_GLOBAL_TOKEN` or `CAVE_GLOBAL_TOKEN_FILE`. Without them, crantcli
  reads the token caveclient saved in
  `~/.cloudvolume/secrets/global.daf-apis.com-cave-secret.json`, and never
  writes that file. When a token is missing, the error lists where crantcli
  looked; when a server rejects one, it names where that token came from.

### Fixed

- Name the Neuroglancer Share link (`#!middleauth+https://…`) in the clipboard
  when `add`, `inspect`, or `check-cave` cannot load its state, and say how to
  get a URL that carries the state. These commands failed with
  `invalid character 'm' looking for beginning of value` and kept failing until
  something else was copied.
- Skip a blank or whitespace-only `CRANTTABLE_TOKEN`, `CAVE_TOKEN`, token file,
  or stored credential and keep looking for a token. A CI variable holding a
  space hid the `*_TOKEN_FILE` variable, and the command reported no token.
- Stop passing CRANT, CAVE, and GitHub tokens to the installer that
  `crantcli update` runs. It now keeps only `CRANTCLI_GITHUB_TOKEN`, which it
  downloads with, as the docs promise for every program crantcli starts.
- Move a CAVE token saved in `~/.crantinject/cave_credentials` into the
  credential manager, as the docs promise, instead of ignoring it and leaving
  the secret file on disk. Early 0.6.0 builds stored it there.
- Read credential files in `~/.crantinject/` and `~/.crant_type_look/` only
  when the keyring holds no token. With the Linux file fallback, a file left
  by an older version replaced a newer token in Secret Service.
- Read `CRANTTABLE_TOKEN_FILE` and `CAVE_TOKEN_FILE` only when they name a
  regular file of at most 64 KiB. A FIFO hung the command, and a huge file was
  read entirely into memory; any other file now draws a warning that names the
  path.

## v0.22.2 - 2026-10-21

### Security

- Build releases with Go 1.26.10, which fixes CVE-2026-111943. Its certificate
  verifier rejects TLS chains through the compromised eMudhra intermediate CAs
  on Linux, macOS, and Windows, even where the system trust store still
  contains the emSign roots. Release binaries built with Go 1.26.9 accepted
  those chains.

## v0.22.1 - 2026-10-17

### Changed

- Exit with status 2 when `check-cave` fails or cannot check a root, so
  scripts can tell an incomplete check from stale roots (status 1 with
  `--quiet`). A root that could not be checked, for example because CAVE
  rejected the token, now fails the command instead of exiting with 0.
- Read the state and find the layer before `check-cave --refresh-state`
  queries anything, and stop with an error when `--state`, piped input, and
  the clipboard provide no state instead of refreshing the default scene.

### Fixed

- Report a supervoxel that CAVE cannot resolve as an error in `check-cave`.
  With more than 10 neurons, CAVE's `0` answer read as a stale root, so
  `--mapping` printed `0` and `--refresh-state` replaced the neuron with
  segment 0.
- Replace a split root with all of its current roots in
  `check-cave --refresh-state`; only one was kept. Root ID arguments now check
  every row stored under the root, in one query.
- Match stored root IDs that carry surrounding whitespace or leading zeros in
  `check-cave --mapping` and `--refresh-state`, and accept supervoxel IDs with
  surrounding whitespace, as `root-info` does.
- Write the unchanged state when `check-cave --refresh-state` matches no
  neurons; it wrote nothing.
- Keep the color of a stale segment that is missing from the segment list by
  moving it to the current root.
- Match a `--layer` name that differs only in surrounding spaces, such as the
  built-in scene's `proofreadable seg `, and list the segmentation layers when
  none matches.
- Reject an empty filter value in `check-cave`; with `--all` it checked every
  neuron.
- Neutralize control characters in `check-cave` error lines, which echoed root
  IDs from SeaTable unescaped.
- Read an existing path given to `--state` as a JSON file before trying it as
  a Neuroglancer URL, as documented.
- Repair legacy `graphene://middleauth https://` sources in state URLs when
  the layer source is an object or a list, as in the built-in CRANT scene.
- Replace stale hidden segments (`!<root_id>`) in
  `check-cave --refresh-state` and keep them hidden; they were left unchanged.
- Restrict an existing `--output` file or custom default state to owner-only
  permissions (0600) when overwriting it, as already done for new files.
  crantcli warns when a file's permissions cannot be changed.
- Reject a JSON `null` state in `change-def-state`, `--state`, and piped
  input. A stored `null` default now falls back to the built-in scene.
- Reject an empty `--cell-class`, `--cell-type`, or `--cell-subtype` value in
  `add`; it queried every neuron.
- Reject `NaN` and infinite coordinates in `lookup-column --pos`.
- Keep backslashes in a double-quoted `--labels-hook` command unless they
  escape a quote or a backslash, so quoted Windows paths such as
  `"C:\Tools\hook.exe"` work.
- Accept `ask` suggestions whose values contain an apostrophe, such as a
  layer named `Bob's layer`.
- Stop `ask` from suggesting `cave-history` without a root ID, which the
  command requires.

## v0.22.0 - 2026-10-13

### Added

- Add an experimental `crantcli ask` command. It turns a plain-English
  request into a crantcli command with raider, a small model we fine-tuned
  for crantcli that runs locally, prints the command, and asks before
  running it. `crantcli setup` and the first `ask` offer to download the
  model (about 145 MB). The download is encrypted and unlocks only with a
  SeaTable token for the CRANT base. Release binaries grow to about 40 MB,
  and the Intel and AMD builds now need an x86-64-v2 CPU.

### Changed

- Update Go dependencies: `golang.org/x/crypto` to v0.58.0,
  `google.golang.org/grpc` to v1.84.0, the Sigstore verification
  stack to `sigstore` v1.10.9 and `rekor` v1.5.4, the OpenAPI
  modules, OpenTelemetry to v1.47.0, and the direct dependencies
  `golang.design/x/clipboard` to v0.11.0, `golang.org/x/mod` to
  v0.42.0, `golang.org/x/term` to v0.47.0, and
  `github.com/godbus/dbus/v5` to v5.2.3. Refresh the bundled
  third-party version notices.
- Build releases with Go 1.26.9. Newer `sigstore` and
  `timestamp-authority` releases require Go 1.27, which drops macOS 12
  Monterey, so they stay at v1.10.9 and v2.1.3.

### Fixed

- Suggest `crantcli setup` only after a fresh install. `crantcli update` and
  reinstalls over an existing binary no longer print the setup hint.

## v0.21.0 - 2026-09-30

### Added

- Open or save a Neuroglancer edit-history state with `cave-history --open`
  or `--output`. The default compact view lists historical roots in one 3D
  layer with individual visibility toggles and consistent colors. Use
  `--compact=false` for separate before/after layers with 2D segmentation.
- Add `cave-history --labels` for operation, editor, and UTC-time labels,
  using the existing gist or hook publisher and cleanup options.
- Select how many edits appear in the viewer with `--history-limit`: the
  latest 10 per queried root by default, or `0` for all edits. Table and JSON
  history output remain unchanged.

### Fixed

- Remove Windows update backups in the background after the updater exits,
  and use unique backup names so a locked previous executable does not block
  another update.
- Trim surrounding whitespace from CAVE tokens and reject embedded whitespace
  or control characters with a clear error before sending a request.

## v0.20.2 - 2026-09-24

### Security

- Update google.golang.org/grpc to v1.83.2 and golang.org/x/crypto to v0.55.0,
  including upstream fixes for a gRPC server panic and SSH source-address
  restriction enforcement. The vulnerability scan found no affected call
  paths in crantcli.

### Changed

- Update golang.org/x/mod to v0.41.0, golang.org/x/term to v0.46.0, and related
  Go dependencies. Refresh the bundled third-party version notices.
- Update the Codecov CI action to v7.1.1.

## v0.20.1 - 2026-09-08

### Security

- Build releases against google.golang.org/grpc v1.83.1, which carries the
  upstream fixes for HTTP/2 control-frame flooding and for xDS RBAC deny rules
  that failed open. crantcli reaches grpc only through the Sigstore verifier
  behind `update` and calls none of the affected code; the bump keeps the
  shipped binary on a fixed version.

## v0.20.0 - 2026-09-01

### Removed

- Remove `--color-sub`, deprecated in v0.18.0 and warned about since. Passing it
  now fails with `unknown flag: --color-sub` rather than being silently ignored,
  which is the outcome a deprecation cycle exists to produce.
  `--color-by group,cell_subtype` has reproduced it exactly since v0.18.0, for
  every kind of query group and not only `cell_type` ones; under a named family,
  ask for the field directly with `--color blue --color-by cell_subtype`. Three
  behaviors did not survive the move, each of them dropping something that
  carried no meaning: neurons without a `cell_subtype` share the `(empty)`
  group's own tone instead of keeping whatever base tone their position in the
  group happened to give them, a query group holding no root IDs of its own no
  longer reserves a color family and is named in the output, and tones under a
  named family are assigned once across the whole result rather than restarting
  inside every group.

## v0.19.0 - 2026-08-31

### Added

- Choose the field the published labels carry with `--label-by`, on both `add`
  and `state-transfer`. A comma-separated list falls back field by field, so
  `--label-by cell_subtype,cell_type` labels a neuron by its subtype where one
  is annotated and by its cell type otherwise. The default is unchanged:
  `cell_type` falling back to `cell_class`.
- Choose the filterable tag chips with `--label-tags`, which takes the same
  fields and also `none`, publishing labels with no tags at all. The default is
  unchanged: `cell_class`, `cell_instance`, `side`, and `super_class`. Both
  flags accept `super_class`, `cell_class`, `cell_type`, `cell_subtype`,
  `cell_instance`, `side`, `region`, `tract`, `nerve`, `hemilineage`, and
  `proofread`, and complete their lists in the shell, offering only the fields
  a list does not already name.
- Tag each of a neuron's regions separately. `region` is the one multi-select
  field, so a neuron annotated to both LX and LW is tagged `region_lx` and
  `region_lw` and either one filters it. The full annotated set is published
  even when the query matched on a single region, since a neuron shown because
  it matched LX is still in LW.
- Reject an unknown, empty, or repeated field before the query runs, so a typo
  costs a message rather than a scene labeled with blanks.

### Changed

- Describe the labels by the field they carry rather than as cell types, in the
  `--labels` help, the `labels` command, the note printed before publishing,
  and the gist's own description. Passing no `--label-by` still produces
  cell-type labels.
- Postpone the removal of `--color-sub` to v0.20.0, which v0.18.0 had named for
  v0.19.0. The flag still works and still warns, and
  `--color-by group,cell_subtype` remains the replacement.

## v0.18.0 - 2026-08-25

### Added

- Nest `--color-by` two levels deep: two comma-separated fields let the first
  choose each group's color family and the second vary the tone within it, as
  in `--color-by cell_type,cell_subtype`. Two levels need several families, so
  this form requires `--color colored`, which is the default when `--color` is
  omitted; a named family or a hex color warns and colors by the second field
  alone.
- Add `--color-by group`, which colors by the query group a neuron matched
  rather than by any value on its row. It is the one partition no metadata
  field describes: a mixed union draws its groups from different columns, and
  `--intersect` builds a `value1/value2` cross-product. Because the query
  groups are the outer level by construction, `group` can only be the first
  field.
- Add continuous `--color-by pos_x`, `pos_y`, and `pos_z`, which spread the
  matched neurons along a ramp taken from the soma position rather than sorting
  them into groups — viridis under `colored`, dark to light under a named
  family. Neurons whose `position` is empty or malformed take a neutral gray
  and are counted on their own line.
- Add `--color-by root_id` for one color per neuron, reported as a total rather
  than one line per group.
- Complete the new `--color-by` fields in both level positions.

### Changed

- Deprecate `--color-sub`, which still works, warns on use, and will be removed
  in v0.19.0. `--color-by group,cell_subtype` is the exact replacement under
  `--color colored`; for a named family, ask for the field directly with
  `--color blue --color-by cell_subtype`. Three behaviors do not survive the
  move, each of them dropping something that carried no meaning: neurons
  without a `cell_subtype` now share the `(empty)` group's own tone instead of
  keeping whatever base tone their position in the group happened to give them,
  a query group holding no root IDs of its own no longer reserves a color
  family and is now named in the output, and tones under a named family are
  assigned once across the whole result rather than restarting inside every
  group.
- Report Linux X11 clipboard read failures instead of reading them as an empty
  clipboard, and return immediately when no application owns the selection
  rather than blocking for the full read deadline.

### Fixed

- Publish a release only after every binary, signature, installer, and
  `checksums.txt` is uploaded. `install.sh` and `install.ps1` resolve
  `releases/latest`, so an install started during a release run could fail for
  minutes with `curl: (22) The requested URL returned error: 404`; it now gets
  the previous complete release until the new one is ready.

### Security

- Build releases with Go 1.26.7. Go 1.25 reached the end of its support window,
  and 1.26 is the last line that still runs on macOS 12 Monterey.

## v0.17.2 - 2026-08-20

### Fixed

- Retry transient GitHub release-asset downloads in the Unix and Windows
  installers (connection resets, truncated transfers, 503s) instead of
  failing on the first attempt.

### Security

- Build releases with Go 1.25.14.

## v0.17.1 - 2026-07-31

### Fixed

- Authenticate release installers and binaries with the production-ready
  Sigstore Go verifier built into crantcli, removing the external Cosign
  dependency from updates. Transitional legacy bundles remain published so
  v0.17.0 clients can still reach this release.

## v0.17.0 - 2026-07-31

### Added

- Add built-in native Wayland/X11 clipboard support with external helper
  fallbacks.
- Add XDG desktop portal browser handoff.

### Changed

- Report clipboard and browser delivery independently so one desktop failure
  cannot suppress another. A clipboard failure warns and prints the URL to
  standard output rather than failing the command; only a result that reached no
  destination at all is an error.
- Warn when clipboard state input is unavailable or holds a bare viewer URL
  with no state fragment, then fall back to the default state; a clipboard URL
  whose fragment holds malformed state is an explicit error instead of a silent
  switch to the default.

### Fixed

- Fix `Error parsing state: URI malformed` in the viewer for any scene holding a
  literal `%` — a layer named `100% confidence`, a shader, an annotation. The
  viewer percent-decodes the fragment, so a bare `%` was read as a broken escape
  sequence. `%` is now escaped as `%25`; nothing else is, so every scene without
  a `%` produces a byte-identical URL to before.
- Decode state URLs the way the viewer does, and fall back to reading the
  fragment as raw JSON when it holds a bare `%`. Previously such a URL was
  rejected outright by `url.Parse`, and via `--state` it surfaced as a confusing
  "reading state file: no such file".
- Fix `--open` on Windows and macOS for large scenes. Both passed the whole
  state URL as a command-line argument, which exceeds the Windows 32767-character
  limit for any realistic scene; oversized URLs now go through the same private
  redirect file already used on Linux.
- Fix `Error parsing state: Expected property name or '}'` in the viewer for
  every `--open` on Windows. Windows takes a single command line rather than an
  argument vector, so the quotes in a state URL were escaped as `\"` and
  rundll32 handed that escaping to the browser unchanged. Any URL the command
  line cannot carry intact now goes through the redirect file, whatever its
  size.
- Fix Linux clipboard reads returning nothing for selections that offer no text
  target, where the external helper fallback was never tried.

## v0.16.2 - 2026-07-28

### Added

- Add crantcli update for securely updating an installed binary to the latest
  compatible release.
- Refresh the built-in Neuroglancer scene and add project status badges.

### Changed

- Improve documentation, site loading, and release installation guidance.

### Security

- Require verified, keylessly signed release installers and binaries before an
  update is installed.
- Harden Unix and Windows installers and extend cross-platform installer checks.
