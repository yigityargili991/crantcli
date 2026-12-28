# Troubleshooting

## `crantcli: command not found`

Confirm the install directory is on `PATH`:

```bash
command -v crantcli
echo "$PATH"
```

The install script uses `~/.local/bin` by default. Add it to your shell profile if needed:

```bash
export PATH="$HOME/.local/bin:$PATH"
```

## macOS blocks the binary

For a manually downloaded release:

```bash
xattr -d com.apple.quarantine "$(which crantcli)"
```

## Windows reports `Access is denied`

On managed Windows, an install that reported success can still fail on first
run:

```
Program 'crantcli.exe' failed to run: Access is denied
```

The file is present and readable, and your account owns it. The block comes
from the Microsoft Defender Attack Surface Reduction rule *Block executable
files from running unless they meet a prevalence, age, or trusted list
criterion* (`c1db55ab-c21a-4637-bb3f-a12568109d35`), which organisations
commonly enforce. Released binaries are unsigned and have too little download
volume to earn a cloud reputation, so they fail the rule's criteria.

Confirm it by looking for a matching block event:

```powershell
Get-WinEvent -FilterHashtable @{
  LogName   = 'Microsoft-Windows-Windows Defender/Operational'
  Id        = 1121
  StartTime = (Get-Date).AddHours(-1)
} | Select-Object -First 5 TimeCreated, Message
```

An event naming `crantcli.exe` and rule ID `C1DB55AB-...` confirms the
diagnosis. To check whether your organisation enforces the rule, where `1`
means block and `0` means off:

```powershell
Get-ItemProperty 'HKLM:\SOFTWARE\Policies\Microsoft\Windows Defender\Windows Defender Exploit Guard\ASR\Rules'
```

The block attaches to the downloaded file itself, not to a directory, so
reinstalling, moving the binary, or setting `CRANTCLI_INSTALL_DIR` will not
help. Two things do:

**Build from source.** Locally compiled binaries are not subject to the rule
and run normally, including from the standard install directory. See
[Build from source](../getting-started/install.md#build-from-source).

**Ask for an exclusion.** Because the rule is applied by policy, your IT
administrators have to exclude the install path. With local administrator
rights you can try it yourself:

```powershell
Add-MpPreference -AttackSurfaceReductionOnlyExclusions "$env:LOCALAPPDATA\Programs\crantcli\crantcli.exe"
```

Policy settings can be configured to ignore locally added exclusions, in which
case only an administrator-side change works.

!!! note "Multiple installed copies"
    If an older crantcli is still on `PATH`, a blocked new install can be
    masked by the old binary running instead — `crantcli --version` then
    reports a stale version rather than failing. List every copy with
    `Get-Command crantcli -All`.

## No SeaTable token is configured

Run interactive setup:

```bash
crantcli setup
```

For a non-interactive shell:

```bash
export CRANTTABLE_TOKEN="..."
```

Credentials written by `setup` take precedence over `CRANTTABLE_TOKEN`.

## The system credential store is unavailable

On macOS, unlock Keychain. On Windows, confirm Credential Manager is available.
On Linux desktops, unlock or start a Secret Service provider such as GNOME
Keyring or KWallet.

Headless Linux systems automatically use an owner-only credential file. macOS
and Windows fail closed instead; use a mounted secret file when interactive
credential storage is unavailable:

```bash
export CRANTTABLE_TOKEN_FILE="/run/secrets/cranttable"
export CAVE_TOKEN_FILE="/run/secrets/cave"
```

## CAVE commands report a missing token

Run `crantcli setup` again and enter the optional CAVE token, or set:

```bash
export CAVE_TOKEN="..."
```

`check-cave` and `root-info <root_id>` also query SeaTable, so they require
both services. `root-info --pos x,y,z` needs only SeaTable.

## Clipboard or browser delivery fails on Linux

The release binary has built-in Wayland and X11 clipboard support. It also uses
`wl-copy`/`wl-paste`, `xclip`, or `xsel` as compatibility fallbacks when they
are already installed. A failure normally means the process has no usable
graphical session—for example, a headless shell with neither
`WAYLAND_DISPLAY` nor `DISPLAY`.

Delivery failures are explicit but not fatal on their own. If clipboard delivery
fails for a URL-producing command, crantcli warns and prints the completed URL
to standard output, and the command still succeeds. Only a result that reached
no destination at all is reported as a failure.

File-based workflows avoid desktop integration entirely:

```bash
crantcli add --cell-type ER --state input.json --output result.json
```

On Linux, `--open` first uses the XDG desktop portal and then `xdg-open` or
`gio`. The desktop may open a tab in an existing browser window without moving
that window between workspaces; crantcli can verify the handoff, but the window
manager controls focus.

Every platform caps the length of a command-line argument, and Neuroglancer
states routinely exceed the tightest of those caps (32767 characters on
Windows). When a URL is too long to pass as an argument, crantcli stages it in a
private redirect file under the user cache directory and opens that instead; the
browser lands on the real viewer URL. Staged files are readable only by you and
are swept after 24 hours.

## The wrong segmentation layer was changed

Without `--layer`, `crantcli` uses the first segmentation layer. Inspect the state and choose explicitly:

```bash
crantcli inspect --state scene.json
crantcli add --cell-type ER --state scene.json --layer "proofreadable seg — SP inputs colored"
```

## `--labels` cannot find or authenticate `gh`

Install the [GitHub CLI](https://cli.github.com/), then authenticate:

```bash
gh auth login
gh auth status
```

Alternatively, provide a [custom label publisher](../guides/labels.md#use-a-custom-publisher).

## Labels disappeared from a saved state

The hosted label source was probably cleaned up. Cleaning a gist or custom source leaves segment IDs intact but makes referenced labels unavailable. Re-run the query with `--labels` to publish and attach a new source.

## `check-cave --quiet` exits with status 1

This is expected when stale root IDs are found. Quiet mode is designed for scripts,
and uses status `2` when the check fails or a root cannot be checked:

```bash
crantcli check-cave --all --quiet
case $? in
  0) echo "All checked roots are current" ;;
  1) echo "At least one checked root is stale" ;;
  *) echo "The check failed or is incomplete" ;;
esac
```

## A piped command ignores the clipboard or `--generate`

Non-empty piped JSON has the highest priority when `--state` is absent. Remove the pipe or provide `--state` explicitly.

## A Neuroglancer Share link does not load

The viewer's **Share** button copies a short link such as
`https://spelunker.cave-explorer.org/#!middleauth+https://global.daf-apis.com/nglstate/api/v1/<id>`,
which points to a state stored on a state server instead of carrying it.
crantcli fetches that state when the link is in the clipboard or passed with
`--state`. A state server requires a token from the auth server it trusts, and
crantcli sends each token only to the host of the auth server that issued it,
on the default https port:

- Links stored on `global.daf-apis.com`, where Spelunker's **Share** button
  stores them, need the global CAVE token. crantcli looks in its credential
  store (`crantcli setup`), then `CAVE_GLOBAL_TOKEN`, then
  `CAVE_GLOBAL_TOKEN_FILE`, and last in the file caveclient saves the token
  to, `~/.cloudvolume/secrets/global.daf-apis.com-cave-secret.json`, which it
  reads but never changes. Copy a token from
  <https://global.daf-apis.com/sticky_auth/settings/tokens>.
- Links stored on `proofreading.zetta.ai` need the CAVE token, from
  `crantcli setup` or `CAVE_TOKEN`.
- States stored anywhere other than `https://`, such as `gs://`, are not
  fetched.
- A link whose host contains non-ASCII characters is refused, because such a
  name can imitate another server's. The error spells the characters out, as
  in `"global.daf-ap\u0130s.com"`. Write an internationalized host name in its
  ASCII `xn--` form.

Without a token, the error lists every place crantcli looked:
`this state server needs the global CAVE token, which is not configured
(checked crantcli's credential store, CAVE_GLOBAL_TOKEN, ...)`. When the server
refuses a token, the error names where that token came from, as in `the state
server rejected the global CAVE token from CAVE_GLOBAL_TOKEN (HTTP 401)`, so
you know which one to replace. The token stored by `crantcli setup` takes
precedence over the environment variables and caveclient's file, so replace a
rejected stored token by running `crantcli setup` again.

To use the view anyway, copy the URL from the browser's address bar instead of
using **Share**; that URL carries the state. To start from the default scene,
ignore the clipboard:

```bash
crantcli add --cell-type vDelta --generate --open
```

Earlier versions could not load any Share link: `add`, `inspect`, and
`check-cave` failed with `decoding clipboard URL: decoding state JSON from URL
fragment: invalid character 'm' looking for beginning of value` until something
else was copied.
