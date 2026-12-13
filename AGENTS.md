# Sermon Companion: guidance for future agents

## Project purpose and status

Sermon Companion is a maintainable, standalone companion for OBS. It continuously
records a church service as lossless audio, lets an operator mark useful
segments in an OBS Custom Browser Dock, provides post-service waveform editing
and auditioning, levels the included segments together by label, and produces a
single MP3.

Production deployment targets Windows and an HDMI capture-audio device. The
primary backend uses miniaudio through `malgo`; synthetic `lavfi` input remains
available for deterministic development. The precise miniaudio device ID,
simultaneous access by OBS and the companion, channel layout, and a complete
service-length recording still require validation on the church computer. If
the device is exclusive, add an OBS raw-mix source feeding the existing PCM
queue rather than redesigning the session, editing, or mastering layers.

Read `README.md`, `docs/ARCHITECTURE.md`, and `docs/WINDOWS-SETUP.md` before
changing user-visible behaviour or deployment. The README is the end user's
introduction and quick start, and stays short: detail belongs in
`docs/USER-GUIDE.md` (using the application), `docs/CONFIGURATION.md` (every
setting, uploading, and the preaching programme), or `docs/WINDOWS-SETUP.md`
(the operator notes shipped in the release ZIP as `README.txt`, which cannot
link to the other documents), and is signposted from the README.
`CONTRIBUTING.md` covers building, checks, and releases.

## Non-negotiable product invariants

- Preserve the complete source recording. Never edit, trim, normalise, or
  overwrite `audio.flac` in place. The configured retention period is the sole
  exception, and it deletes a whole session rather than altering a recording.
- Recording is continuous. Dock actions create generic markers and segments;
  they do not pause the underlying capture.
- Audio-frame positions are canonical for live segments and markers. Never
  replace them with wall-clock elapsed time; seconds are a derived UI value.
  This binds the fallback FFmpeg backend too: it anchors the same frame clock to
  the position FFmpeg reports through `-progress`, because elapsed wall time
  since the process was spawned includes the device start-up latency and placed
  every mark about half a second ahead of the matching audio.
- The native callback must only copy into its preallocated bounded queue and
  advance the frame clock. Never perform disk, process, or metadata I/O there.
- Queue overflow or an accepted/written frame mismatch is a capture failure.
  Never hide missing samples or publish an apparently complete FLAC.
- `Reading`, `Sermon`, and `Q&A` are configurable presets, not special backend
  types. Keep the marker and segment model generic and extensible.
- The ordinary interface exposes the user-facing segment `label`. The backend
  retains `kind` for presets and future integrations; manually created kinds
  are derived from labels unless explicitly supplied through the API.
- Metadata updates must remain non-destructive and auditable. Append and flush
  an event in `events.jsonl` before atomically replacing `session.json`.
- Segment removal is archival and reversible. Do not delete its history.
- Retention deletes an expired session directory outright, exports included.
  A service is roughly 500 MB, and the published MP3's copy of record is the
  church website, not this machine. Log each deletion, because the session's own
  journal goes with it, and never apply retention to an active recording.
- Complete, non-archived segments may touch but must never overlap, including
  segments excluded from export. Enforce this in the browser interaction, the
  HTTP API, and immediately before mastering. Whole-segment dragging is clamped
  between its current neighbours and must not jump over or reorder them.
- Browser times are displayed to tenths of a second. Snap values within 0.051 s
  of a neighbouring boundary before strict overlap validation so an unchanged,
  rounded value remains saveable.
- Any segment edit, and any change to what goes into the MP3 (the service
  title and church written into it, and the gap between segments), makes an
  existing export stale. The talk's website details in the session's `talk`
  record are not in the MP3 and never do: they are filled in on the upload page
  while the MP3 is being made, so an export checks before publishing that its
  own inputs are unchanged, not that the session's revision is.
- Master each included segment separately with two-pass FFmpeg `loudnorm`, then
  concatenate the resulting lossless files and encode MP3 once. Do not add
  implicit crossfades.
- Publish exports atomically. Re-exporting retains the preceding MP3 beneath
  `exports/previous`.
- The current MP3 name is `YYYY-MM-DD-Church-Name.mp3`, using the session's
  church normalised to a safe, space-free filename. A new session takes its
  church from configuration, and the review page no longer edits it. The file
  uploaded to the website is named the same way from the talk's own date and
  church, which the operator may have corrected on the upload page.
- Keep the server loopback-only by default and suitable for OBS's embedded
  Chromium browser. Loopback does not keep out a web page open on the same
  computer, so `internal/app/guard.go` refuses a request that changes
  something when its `Origin` is another site's, and any request addressed to
  a name other than an IP address, `localhost`, or the `listen` host. Every
  route goes through it; do not add one that bypasses `Handler`. There is deliberately no cloud service or OBS WebSocket
  dependency. The only outgoing connections are to the configured church
  website and the church channel's public YouTube feed, and only when
  `config.json` has a `publish` section; without it nothing is sent anywhere.
- A session's `publish` record is the only record of what an upload created on
  the website, and it is how a failed upload resumes without creating anything
  twice. Never clear or rewrite it except through the upload itself, and keep
  recording each ID the site gives in the journal as soon as it is given.
- A capture-device selection is refused unless that device is present, so
  `config.json` can never come to name a device that will fail to open during a
  service. The interface's test for a device that has gone missing must mirror
  the capture backend's own lookup, including its case-insensitive comparison of
  identifiers, or the two will disagree about what will happen on Sunday.
  Starting a recording against a missing device fails; it never falls back to
  another one, with one opt-in exception: when `capture.deviceMatch` is set,
  the single present device whose name contains it replaces a missing saved
  device, and is saved, at start-up, when the dock lists devices, or as a
  recording starts, never during one. No match, or more than one, still fails.
- The application runs without a window or a console. Anything the operator has
  to be told must reach the dock, the review pages, or the log page. Never add
  something whose only output is a console line, and never let a start-up
  failure be silent. The shell does not wait for a windowless process, so the
  application deliberately does not attach to a console: output written to an
  interactive prompt arrives after that prompt has been redrawn and lands on top
  of it. Redirected output still works and is what the release workflow checks.
- Start every child process through `internal/proc`, never `os/exec` directly.
  A console program spawned by a windowless application gets a console window of
  its own on Windows, which put an empty terminal in front of the operator at the
  start of a recording and stopped the recording when they closed it. The
  exception is the windowed shell launcher that opens a folder or a page, whose
  window is the point of running it.
- Standard error is not connected on Windows. Never place it first in an
  `io.MultiWriter` with the log, or ahead of anything that matters: that writer
  stops at its first failure, which silently cost the log every message it
  exists to keep. `applog.Tee` is the way to write to both.
- Closing the application is signalled by the tray's own action and by returning
  from `runTray`, and the signal must be safe to raise more than once. Do not
  make it depend on systray's exit callback: Windows invokes that from its quit,
  but macOS quits by stopping the run loop, where the callback runs only if the
  process is genuinely terminating. Depending on it left the application alive
  with a dead icon.
- Keep the operator workflow understandable to people who know basic OBS but
  are not technical users. Prefer clear controls and recoverable actions over
  exposing implementation detail.
- `POST /api/stop-recording` stops whatever is being recorded without the
  dock's confirmation question. It exists for automatic stops; the dock's own
  Stop button keeps its question.
- The dock shares a narrow, short column with other OBS docks. Before recording
  it shows the device list, Start Recording, and Review Recordings, and nothing
  else; the recording controls replace them once a service is under way. Weigh
  every new dock element against the vertical space it costs, and prefer putting
  information on an existing control over adding a line.
- The review page saves as it goes. A field or control there must apply its own
  change rather than waiting for a save button, and must show the value the next
  MP3 would actually use if a change is rejected. The upload page does the same
  for the talk's details, showing what would be published, and sends its saves
  one at a time so that each carries the revision the previous one produced.

## Architecture and important files

The project is a Go 1.23 module with pinned `malgo`/miniaudio bindings. Native
capture requires cgo and a C compiler at build time. The browser assets are
embedded in the application binary; FFmpeg and FFprobe are the only external
runtime dependencies.

The project uses Semantic Versioning, beginning at `0.1.0`; `VERSION` is the
single source of the release version. While the project remains below 1.0,
increment MINOR for new functionality or intentionally incompatible session/API
changes, and PATCH for compatible corrections. A release tag is `v` followed
by the exact `VERSION` value. Release builds inject that value into the binary;
ordinary development builds identify themselves as `dev`. The version is read
from the log page, and from `--version` when its output is redirected.

- `cmd/sermon-companion/main.go`: flags, platform data directory, application
  assembly, local server lifecycle, bundled-FFmpeg discovery, logging set-up,
  and the single-instance check that binding the listening socket performs.
  Alongside it, `tray.go` shows the notification-area icon, `icon.go` draws that
  icon in code.
- `internal/config`: configuration defaults, create-on-first-run behaviour, and
  the live settings the dock writes a chosen device back through.
- `internal/applog`: rolling log file and the bounded tail the log page shows.
- `internal/capture`: miniaudio source, bounded PCM buffering, audio-frame clock,
  FLAC encoder lifecycle, device enumeration, and explicit FFmpeg fallback.
- `internal/proc`: child-process start-up, hiding the console window Windows
  would otherwise give FFmpeg and FFprobe.
- `internal/store`: versioned session model, atomic snapshot persistence,
  append-only event journal, and segment invariants.
- `internal/app`: loopback HTTP API and embedded dock/manager UI. The package
  comment in `server.go` maps its files; handlers are grouped by what they act
  on (sessions, segments, export, talk, upload, publish, devices).
- `internal/waveform`: cached compact waveform envelope for long recordings.
- `internal/master`: segment extraction, two-pass normalisation measured per
  label so that one talk cut into pieces keeps a single volume, concatenation,
  MP3 publication, and export history.
- `cmd/wp-probe`: read-only reconnaissance of a WordPress site's REST API,
  used while designing automatic sermon upload. It is a design instrument rather
  than part of the application, and it never writes to a site. See
  `docs/SERMON-UPLOAD-DESIGN.md` for the design it serves and its open questions.
- `internal/publish`: the WordPress client and upload sequence for automatic
  sermon upload: term lists and name matching, Bible passage parsing, the
  review of a talk against the site's lists, the site and YouTube lookups that
  fill a talk in, read-only session loading, and a resumable draft, upload, and
  publish sequence. The application's upload page (`internal/app/publish.go`
  and `upload.go`) and the standalone `cmd/sermon-publish` both use it. Uploads to Emmanuel Bristol depend on a
  WPCode snippet on the site that makes application passwords work alongside
  Defender; if it is removed, every authenticated request is answered
  `rest_not_logged_in`, which says nothing about the snippet. See
  `docs/SERMON-UPLOAD-DESIGN.md`.
- `internal/programme`: the preaching programme spreadsheet, `.xlsx` read
  with the standard library or `.csv` in either of Excel's encodings, with
  columns found by heading and the row for a service chosen by date and
  service time.
- `obs/sermon-companion.lua`: an OBS script that starts recording when OBS
  starts streaming (or recording, if chosen) and stops when it stops. It talks
  to the loopback API through LuaJIT's FFI, so it needs no OBS WebSocket and no
  library. Its tests in `obs/` run it under LuaJIT against a stand-in server and
  are skipped when `luajit` is absent; the Linux CI job installs it so that they
  run there.
- `scripts/build-windows.ps1`: distributable Windows folder builder.
- `scripts/Start Sermon Companion.cmd`: non-technical Windows launcher.
- `.github/workflows/release-windows.yml`: tag-driven, cgo-enabled Windows
  testing, packaging, checksums, and GitHub release publication.

Session data belongs outside Git. A session directory contains the immutable
source, capture and mastering logs, event journal, current snapshot, cached
waveform, and exports. The platform defaults are `%LOCALAPPDATA%\Sermon
Companion` on Windows and `~/Library/Application Support/Sermon Companion` on
macOS. Development and browser-test data should go under the ignored `work/`
directory. `work/publish-state/` is the exception to treating `work/` as
scratch: it records what each `cmd/sermon-publish` upload created on the
website, which is how a failed upload resumes and how `sermon-publish -delete`
finds what to remove. It cannot be regenerated, so do not clear it. The
application itself keeps that record in each session's `publish` field and
journal instead. Beside the sessions, `website-lists.json` is a copy of the
site's lists, read again hourly, and can be deleted freely.

The default local pages are:

- Manager: `http://127.0.0.1:8765/`
- OBS dock: `http://127.0.0.1:8765/dock`
- Log: `http://127.0.0.1:8765/log`
- Upload: `http://127.0.0.1:8765/upload?session=<id>`, reached from the review
  page's Upload MP3

The application log sits beside the sessions, under `logs/`.

The principal configuration fields are `listen`, `ffmpeg`, `ffprobe`, `church`,
`capture`, `presets`, `mastering`, `retentionDays`, and the optional `publish`.
The website's application password is never in `config.json`: it is read, when
needed, from `website-password.txt` beside it, and must never be logged,
returned by the API, or committed. The application creates `config.json` on
first launch and rewrites it when the operator chooses a capture device, so a
change to the file's shape has to survive being written back as well as read. Do not add a hand-maintained sample configuration that can drift
from `internal/config/config.go` without a specific reason and a consistency
test.

## Development and verification

Use the repository's standard commands:

```sh
make test
make run-demo
go test -race ./... -count=1
go vet ./...
node --check internal/app/static/common.js
node --check internal/app/static/review.js
node --check internal/app/static/dock.js
node --check internal/app/static/log.js
node --check internal/app/static/upload.js
git diff --check
```

`make run-demo` records a real-time synthetic tone under `work/demo-data`. It
requires `ffmpeg` and `ffprobe` on `PATH`. Integration tests that exercise media
processing likewise require those executables; understand any skip rather than
assuming the full path was tested.

For changes affecting browser behaviour, run the demo and inspect both the
manager and dock in a browser. Exercise the user-visible path, check the browser
console, and test a service long enough to cover the changed interaction. For
segment editing, verify edge dragging, whole-segment dragging, typed times,
manual addition, removal/restoration, per-segment playback, zoom/pan, and export
staleness as relevant. Browser automation may not support synthetic pointer
events, so supplement UI inspection with focused JavaScript review and API/store
tests; state any interaction that could not be automated.

Before calling a release build complete, run `scripts/build-windows.ps1` with a
Windows-capable C compiler. A pure-Go cross-build compiles only the no-cgo stub
and is not a usable miniaudio release. Hardware-dependent WASAPI behaviour
cannot be certified on macOS; report this boundary explicitly. The same applies
to the Windows shell: the absence of a console under `-H=windowsgui`, the
notification-area icon, and the message box shown for a start-up failure are
reasoned from the API contracts and cannot be verified from macOS. Say so rather
than implying they were tested. The release workflow does compile and run the
cgo-enabled tests on Windows and checks `--version` through redirected output,
so those two are covered; nothing in it clicks anything.

The canonical automated release environment is the pinned `windows-2025`
GitHub runner with MSYS2 UCRT64 GCC. A tag matching `v*.*.*` starts the workflow,
but publication proceeds only if it is valid SemVer and exactly matches
`VERSION`. The workflow runs the Go tests with cgo enabled, builds the executable,
checks its embedded version, creates an application ZIP and SHA-256 manifest,
and creates or updates the corresponding GitHub release. The automatic package
does not redistribute FFmpeg; users add trusted `ffmpeg.exe` and `ffprobe.exe`
files beside the application. The manual PowerShell builder can still bundle a
supplied FFmpeg directory for a local self-contained package. A manual workflow
dispatch performs the same Windows test and build without publishing a release;
use it to validate a release commit before tagging.

## Code and persistence practices

- Keep dependencies minimal. Prefer the Go standard library and native browser
  APIs unless a dependency has a clear maintenance benefit. The exceptions are
  `malgo` for miniaudio and `fyne.io/systray` for the notification-area icon,
  which the standard library cannot provide and which the application needs
  because it has no window of its own. Draw or generate assets in code rather
  than committing binary files for them.
- Keep platform-specific capture concerns behind `internal/capture`. Do not let
  CoreAudio or WASAPI assumptions leak into the store, API, UI, waveform, or
  mastering packages.
- Validate data at every trust boundary. UI constraints are usability features,
  not substitutes for API and mastering validation.
- Use atomic writes and explicit error handling for recordings, metadata, and
  exports. A power loss or forced restart must leave recoverable source audio
  and intelligible session state.
- Add focused unit tests for pure rules and the PCM queue, HTTP tests for API
  behaviour, and FFmpeg-backed integration tests for encoding, waveform, and
  mastering paths. Real miniaudio device tests require a normal host process
  with audio permission and cannot be claimed from a sandbox exposing only a
  null device.
- Use British English in UI text and documentation.
- Keep `README.md`, the user guide, the settings reference, architecture
  notes, and Windows operator instructions in step with user-visible or
  deployment changes. `internal/config/docs_test.go` fails if
  `docs/CONFIGURATION.md` does not name every field of `config.json`, or if a
  JSON example in it or in the README is refused by the application.

## Git and deliverables

- Commit each substantive, verified step with a message explaining what changed
  and why. Preserve unrelated user changes and never override `.gitignore`.
- Do not commit recordings, generated waveforms, session data, binaries,
  packaged distributions, or other reproducible build artefacts. `work/`,
  `sessions/`, `dist/`, and `outputs/` are intentionally ignored.
- User-facing deliverables for this Codex workspace belong in `outputs/`, even
  though that directory is ignored. Rebuild local prototypes, source archives,
  and setup text after changes that affect them, and link only those local
  deliverables in the final response. Tagged Windows binaries are built and
  retained by GitHub Actions rather than committed or copied back into Git.
- A source archive must contain committed source, not local recordings,
  temporary test data, or Git metadata. Confirm the working tree is clean and
  report the commit identifier used for the build.
- For a release, update and commit `VERSION`, create an annotated `vVERSION`
  tag on that commit, and push the branch before the tag. Never move or reuse a
  published version tag; make a new patch release instead.

## Current design choices, not accidental limitations

- Segments preserve chronological order and cannot jump across neighbours.
- Excluded, non-archived segments still reserve their interval, preventing an
  overlap if they are later re-enabled.
- Archived segments do not constrain the active timeline, but restoration is
  validated against current segments.
- The compact waveform cache uses 20 peaks per second and the browser renders
  only the visible range, supporting roughly 75-minute services with zoom and
  pan.
- The default lossless capture format is stereo, 48 kHz, signed 16-bit PCM
  encoded to FLAC. Session metadata records the actual capture format and frame
  counts.
- Default mastering targets are -19 LUFS integrated loudness, following the
  Apple Podcasts recommendation for spoken word, 11 LU loudness range,
  -1.5 dBTP true peak, a -1 dBFS limiter ceiling after normalisation, two
  seconds of silence between parts, a mono downmix taken before the loudness is
  measured because -19 LUFS is the mono figure, and LAME variable bitrate at
  quality 5. A service is speech with
  pauses, so a constant bitrate spends bits on silence.
- Opening the MP3 folder is a local operating-system action initiated by the
  manager; keep the action visibly separate from creating the MP3.
