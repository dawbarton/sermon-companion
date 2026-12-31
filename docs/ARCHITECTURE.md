# Architecture and data format

## Process boundary

The application has no window. It runs in the background behind a notification-
area icon on Windows and a menu-bar icon on macOS, serving the dock and review
pages over loopback. Clicking the icon opens the review page; its menu also
reaches the log page and closes the application, stopping any recording safely
first. The Windows executable is linked with `-H=windowsgui` so that no console
window appears.

Having no console of its own means a child console program is given one: without
a request to the contrary Windows creates a console window for FFmpeg, so an
empty black window appeared whenever a recording started, and closing it ended
the recording. Helper programs are therefore started through `internal/proc`,
which adds `CREATE_NO_WINDOW`. The shell launchers that open a folder or a page
are windowed programs and are deliberately left alone.

A windowless process is not waited for by the shell that started it, so writing
to an interactive prompt lands on top of a prompt that has already been redrawn.
The application therefore does not attach itself to a console. `--version` and
`--list-devices` still write to output that has been redirected, which is what a
script and the release workflow's version check use, and the version is shown on
the log page for anyone reading it directly. For the same reason nothing may
depend on standard error: it is not connected, and the log tee keeps the log
even when writing to it fails, where an `io.MultiWriter` would stop at that
failure and lose every message.

OBS reaches the application in two ways, both over the same loopback API: the
Custom Browser Dock, and `obs/sermon-companion.lua`, an OBS script that starts
the recording when OBS starts streaming and calls `POST /api/stop-recording`
when it stops. OBS sends its stream events only to Browser Sources and to
scripts, not to docks, which is why the script exists. It is Lua, built into
OBS, rather than Python, which OBS would need installed separately, and it makes
its requests through LuaJIT's FFI to the platform's sockets rather than by
running curl, which would show a console window on Windows. Neither uses OBS
WebSocket.

Binding the listening socket is what detects a second copy: rather than failing
invisibly, it opens the review page of the copy already running and exits. A
failure that stops the application before it can serve anything is shown in a
message box, because there is no console to print it to.

```text
HDMI audio device                         OBS custom browser dock
        |                                           |
        v                                           v
miniaudio callback --------> audio-frame clock <---- local HTTP server
        |                         |
        v                         v
bounded PCM queue             session.json + events.jsonl
        |
        v
FFmpeg raw-PCM FLAC encoder ---> audio.part.flac
        |                                  |
        +--------------------------> review and marker adjustment
                                             |
                                             v
                                two-pass loudnorm per segment
                                             |
                                             v
                                        final MP3
```

Sermon Companion links miniaudio through the pinned `malgo` Go bindings. The
primary source uses CoreAudio on macOS and shared-mode WASAPI on Windows. Its
callback copies signed 16-bit PCM into a preallocated, bounded queue; a separate
goroutine feeds FFmpeg's raw PCM input and produces FLAC. The callback never
performs disk or process I/O.

| Backend | Use | Timing |
| --- | --- | --- |
| `miniaudio` | Primary macOS and Windows device capture | Accepted audio frames |
| `ffmpeg` + `lavfi` | Deterministic demo and integration tests | Reported encoded position |
| `ffmpeg` + device/custom driver | Explicit diagnostic fallback | Reported encoded position |

The default recording format is stereo, 48 kHz, signed 16-bit PCM encoded to
FLAC. A future OBS raw-mix source can feed the same queue and frame clock without
altering session storage, the UI, or mastering. This is the preferred fallback
if OBS and the companion cannot share the HDMI device.

## Audio clock and buffering

The audio callback records cumulative accepted frames alongside monotonic local
times. When the operator starts or stops a segment, the server waits briefly for
the callback following the button event and interpolates between the surrounding
frame anchors. The stored frame number is canonical; seconds are derived for the
browser. Device-clock drift therefore cannot accumulate between a marker and the
recorded file.

Review edits are converted to frames at the recording's sample rate before
snapping, bounds checks, ordering, and overlap validation. The displayed seconds
are then regenerated from those frames. This prevents two intervals that only
appear to touch after decimal rounding from overlapping by one or more samples.

The fallback FFmpeg backend has no callback, so it anchors the same clock to the
audio position FFmpeg reports through `-progress` every 200 ms. Device start-up
latency and encoder pacing therefore stay out of the marker positions; an
elapsed wall-clock estimate placed every mark about half a second ahead of the
matching audio. This needs FFmpeg 4.4 or later for `-stats_period`.

The fallback is not reported as started until FFmpeg has supplied its first
valid audio position and the `capture.started` transaction is durable. A final
FFprobe check is part of capture integrity: an unreadable output is a failed
capture, not a successful recording with an estimated duration.

The PCM queue defaults to ten seconds. If it fills, capture stops and the session
is marked failed rather than silently dropping samples. A completed capture is
published only when all accepted frames were written to the encoder. Session
metadata records accepted and written frames, dropped frames, callback count,
queue high-water level, wall and audio durations, and their drift in parts per
million.

## Configuration and device selection

`config.json` was read once at start-up. The capture device is now chosen in the
dock, so `internal/config` holds the live configuration behind a lock and
replaces the file atomically when it changes. Values the application resolves for
itself, such as an FFmpeg found beside the executable, are applied over the saved
configuration rather than into it: writing a resolved absolute path back to
`config.json` would leave it wrong as soon as the application folder moved.

Everything else in the file is still edited by hand, and the application has no
window from which to offer it, so the review page links to it beside the log
link and `POST /api/open-config-file` hands the path to an editor. Windows is
sent to Notepad by name rather than through the `.json` association, which
belongs to whichever developer tool was installed last or to nothing at all;
macOS uses `open -t` for the same reason. An external edit is read at the next
start-up, so the page says to restart after saving.

The saved configuration is decoded strictly and validated before retention or
capture is allowed to run. Unknown fields are errors, which is particularly
important for `retentionDays`: a misspelt request to keep every recording must
not silently reinstate the default deletion period. Capture sizes and retention
are bounded before they can overflow an allocation or duration calculation.

The dock lists devices through `capture.Available`, which is structured only for
the miniaudio backend; the FFmpeg backends describe their devices as prose meant
for a person, and the interface says so rather than offering a list that could
disagree with what FFmpeg would open. A selection is refused unless the device is
present, so `config.json` cannot come to name a device that will fail to open
during a service. The check for a device that has gone missing mirrors the
capture backend's own lookup, including its case-insensitive comparison of
identifiers, so the dock's judgement and the recording's cannot diverge. That
check now lives in `capture.DevicePresent`, which the dock calls. A missing
device is reported in the dock before the service rather than as a failure to
start recording, and starting against one still fails rather than silently
recording something else.

The one exception is opt-in. Windows sometimes gives a device a new identifier
while keeping the name given to it in the Sound settings, so when
`capture.deviceMatch` is set, `Manager.RecoverDevice` replaces a missing saved
device with the one present device whose name contains it, and saves the
change. It runs at start-up, when the dock lists devices, and inside `Start`
before the configuration snapshot is taken, under the same lock, and never
while a recording runs. A present device is never replaced, and no match or
more than one leaves the saved device alone, so the recording fails as before:
two capture cards of the same model differ only by their names, and guessing
between them could record the wrong one. A device chosen in the dock while the
replacement is being worked out also stands.

## Logging

Without a console, the messages that used to scroll past need somewhere to live.
`internal/applog` writes them to a size-capped rolling file under the data
directory, keeping one previous file, and holds the most recent lines in memory
for the log page to show. It is also an `io.Writer` for the standard logger,
teed with standard error so that a terminal run is unchanged. A log file that
cannot be opened is not fatal: the in-memory tail still works, because losing
the messages entirely is worse than losing the file copy of them.

## Generic segment model

A session stores the service title and church alongside its recording state.
A new session's title is the date and its church the top-level `church` setting
in `config.json`; the API can still change both, and the change is journalled,
but the review page no longer shows them. The talk's own title and church live
in the session's `talk` record instead (see "Uploading to the church website"),
which is not part of the MP3.

A segment has a stable ID, free-form `kind`, user-facing `label`, canonical start
and end frames, derived times in seconds, an `include` flag, and an optional
`archived` flag. Removing a
segment archives it from the active editor and mastering pipeline; restoring it
clears that flag. The event journal retains both operations. The three dock
presets are configuration:

```json
[
  {"kind": "reading", "label": "Reading"},
  {"kind": "sermon", "label": "Sermon"},
  {"kind": "questions", "label": "Q&A"}
]
```

They have no special meaning to the storage or mastering layers. A marker is
likewise generic, but represents a point rather than an interval.

The ordinary review UI exposes only labels. For a manually added segment or
marker, the server derives a lower-case, hyphenated kind from its label. The API
retains an optional explicit kind for future integrations.

Splitting is one revision-checked store transaction: the original segment keeps
its ID and becomes the left half, while a new right half inherits its kind,
label, and inclusion state. The browser enables the operation only when its
playback cursor is at least 0.1 seconds inside both edges. The API independently
converts that time to an exact frame and enforces the same minimum.

## Durability

The data directory is `%LOCALAPPDATA%\Sermon Companion` on Windows and
`~/Library/Application Support/Sermon Companion` on macOS. A service is roughly
500 MB, so on Windows this is deliberately the local profile rather than the
roaming one that `os.UserConfigDir` reports. Beneath it, the application log sits
alongside the sessions, and each session is an independent directory:

```text
config.json

logs/
  sermon-companion.log       current messages, rotated at one megabyte
  sermon-companion.log.1     the previous file

sessions/SESSION-ID/
  audio.flac                 immutable source after a clean stop
  capture.log
  events.jsonl               append-only metadata journal
  session.json               atomically replaced current snapshot
  waveform-20pps.json        cached compact peak envelope
  exports/
    mastering.log
    YYYY-MM-DD-Church-Name.mp3
    previous/                  superseded exports retained here
```

The complete candidate snapshot is written and flushed first, but remains under
a private name. Its event is then appended and flushed before the candidate
atomically replaces the previous snapshot. On restart, a candidate with a
matching journal event is published, while one without an event is discarded.
A truncated final journal record is preserved separately before it is removed;
malformed records or inconsistent revisions are reported rather than silently
ignored. Adjusting a segment records its previous value, the request, and the
canonical value that was committed. Exports are first written under a private
work directory and renamed
only after FFmpeg succeeds. Successful intermediate files are then removed;
failed intermediates and the mastering log remain for diagnosis.

Schema-1 snapshots stored segment and marker positions only as seconds. On
first read they are converted transactionally to schema 2 audio frames using
the legacy 48 kHz recording format, and a `session.schema_migrated` event records
both schema versions and that sample-rate assumption. Invalid legacy timelines
are reported rather than partially converted. Schema 3 only added the `talk` and
`publish` records, so a schema-2 snapshot gains them unchanged, with its own
`session.schema_migrated` event.

Start-up recovery checks both the published `audio.flac` and the staging
`audio.part.flac`. It retains whichever valid recording exists, repairs the
snapshot's filename and duration, and reports missing or unmeasurable audio
explicitly rather than inventing a wall-clock duration.

Measuring that duration takes two steps, because a FLAC written by an
interrupted encoder never received the total sample count that is recorded when
the file is closed: FFprobe reports its length as `N/A`. The container query is
tried first, being instant and exact for a recording that was closed normally,
and a recording it cannot answer for is decoded with `ffmpeg -f null` and
measured from the position reported through `-progress`. The decode tolerates
the torn final frame and whatever exit status follows it, and is bounded so that
a damaged file cannot hold up start-up.

The frame counts in a snapshot describe a finished capture, so a recording that
has only just started records none: the miniaudio backend returns only once the
first audio callback has run, and persisting its counters there would describe a
fraction of a second of audio as though it were the whole service. Recovery
replaces them with the measured ones whatever the measurement found, zero
included. Zero means the length is unknown rather than nil, and an unknown
length is treated as unbounded, so segment editing stays open against the
waveform, which is decoded from the audio itself. The frame clock runs a little
ahead of the encoder, so recovery also closes any segment left open at the
measured end, trims an end that overruns it, and archives, reversibly, a segment
that begins beyond the audio that survived.

A service recovered by an earlier version, before an unclosed FLAC could be
measured, kept the frame count written when its recording began and so rejected
every segment the operator had marked. Start-up measures such a service again
and records the result as a `capture.length_remeasured` event.

A lossless recording is roughly 500 MB for a service, so the application applies
a retention period at start-up: a session directory is deleted outright once the
service is older than `retentionDays`, defaulting to 60. This takes the exports
with it. The MP3 is produced for the church website and the copy of record lives
there, so nothing on this machine is intended to be permanent. A deletion is
logged when it happens, because the session's own journal goes with it. A
service whose upload stopped part-way also takes with it the only record of
the draft talk, file, and names that upload left on the website, so the log
line lists their IDs. Setting
`retentionDays` to zero keeps every service indefinitely.

The current MP3 name is deterministic from the local service date and a
filesystem-safe, space-free form of the session's church. Re-exporting first
copies the preceding file into `exports/previous`, then atomically replaces the
current file, so a crash cannot leave the current pathname empty between two
renames. The manager asks the operating system to reveal `exports` when the
operator clicks "Open MP3 folder".

## Mastering

Export preflight is synchronous: the source, segments, and timeline are checked
and `export.started` is committed before the API accepts the job. Segment,
marker, and service edits are refused until it finishes. Immediately before
publication, everything that goes into the MP3 (the segments, the gap, the
title and church written into it, and the source) is compared with what it was
when the export began; a changed service cannot replace the current MP3. The
talk's website details are deliberately not compared: they are filled in on the
upload page while the MP3 is being made. On shutdown the server cancels and waits for FFmpeg,
then records the export failure for the next start-up.

If a service has never had any segments, mastering treats its complete recording
as one synthetic segment and measures its loudness as a whole. This default does
not override an operator deliberately excluding, removing, or leaving incomplete
segments. Otherwise, included, complete segments are sorted chronologically.
FFmpeg trims each one by
its exact start and end sample and, by default, folds it to a single channel
before it is processed with
the FFmpeg `loudnorm` filter in two passes using the configured integrated
loudness, loudness range, and true-peak targets. The second pass renders a
normalised FLAC.

The measuring pass is per label, not per segment. Segments carrying the same
label, compared without regard to capitals or surrounding spaces, are joined
inside the filter graph with `asplit` and `concat` and measured as one piece of
speech, and every segment in the group is then rendered with that group's
measured values. A sermon cut in two to drop something from the middle
therefore keeps one volume across the cut, where levelling each piece to the
target would have equalised the halves and left a step. Grouping costs nothing:
one pass reading to the end of the last segment replaces one pass per segment,
each of which read from the beginning of the file. These homogeneous files are concatenated and encoded once with
LAME. The defaults are `-19 LUFS`, `11 LU`, `-1.5 dBTP`, and LAME variable
bitrate at quality 5.

The downmix precedes the loudness measurement in both passes. Two identical
channels measure about 3 LU louder than the one channel they carry, so
normalising the stereo pair and folding afterwards would deliver a file below
the target. A service is one speaker through one mix, so the fold costs nothing
audible, and the -19 LUFS target assumes a mono file: Apple's spoken-word
recommendation is -16 LUFS in stereo and -19 LUFS in mono. The saving in bytes
is not the reason, and is small; LAME's joint stereo already spends almost
nothing on a side channel that is silent. `mastering.mono` turns the fold off
for a genuinely stereo source. The lossless recording is untouched.

`loudnorm` aims at a true peak but does not guarantee one once its 192 kHz
working audio is resampled, so `alimiter` holds the rendered segment below a
configured ceiling, `-1 dBFS` by default, with its own auto-levelling disabled
so that it cannot undo the loudness normalisation. Silence is appended to every
segment but the last, which spaces the parts in the MP3 without a pause before
the first or after the last. It is added after the loudness pass, so a gap
cannot pull the measured level of the speech about, and the length comes from
the service where the operator has set one and from `mastering.gapSeconds`
otherwise. Both are export-only: the recording and the reviewed times are
unchanged. A service is speech with pauses, so a variable bitrate
spends far less than a constant 128 kbit/s on it without sounding worse.

There is deliberately no crossfade: the exported boundary should match the
operator's reviewed times. A future UI may offer short, explicit fades to avoid
clicks at non-zero crossings.

## Waveform and review interaction

FFmpeg decodes the source to mono, 8 kHz signed PCM once. The backend retains
the maximum absolute amplitude for each 50 ms interval and stores it as one
unsigned byte, base64-encoded in the cache. At 20 points per second, a 75-minute
service has 90,000 peaks. The browser draws only the peaks in the current view,
so zooming and panning do not require the full decoded audio in memory.

The overview spans the complete service. The view can be zoomed to ten seconds
and panned chronologically. Clicking seeks the lossless audio; dragging a block
moves a segment without changing its duration; dragging an edge changes only
the corresponding timestamp. A drag is written through the same audited
`segment.adjusted` API as the text fields. Per-segment playback seeks to the
start and pauses automatically at the end.

Segments preserve their chronological order during waveform editing. A whole
segment is confined to the free interval between its current neighbours, while
each edge stops at the adjacent boundary. Touching endpoints are valid, but
overlap is rejected by the API for additions, adjustments, and restoration, and
is checked again before mastering. Segments do not jump across one another; an
explicit reorder operation can be added later if a genuine use case emerges.

Manual additions use the same generic model and appear immediately on the
waveform. Removal is deliberately reversible: the current snapshot marks a
segment as archived, while `events.jsonl` retains its complete prior value.
Adding, editing, removing, or restoring a segment marks any earlier MP3 as
stale, so the interface prompts for a new export rather than presenting an old
file as current.

## Local API

The UI uses a small JSON API beneath `/api`. It supports session start and stop
(a named session from the dock, or whatever is recording from the OBS script),
generic segment start, stop, and adjustment, point markers, session history,
lossless playback, waveform-envelope generation, and asynchronous export. It also
reports and records the chosen capture device, and serves the running log. It can
ask the operating system to open the MP3 folder, the log folder, or the review
page, because the dock runs inside OBS's embedded browser where an ordinary link
would open in the dock panel itself. The server listens on loopback by
default and sets a restrictive content-security policy.

Listening on loopback keeps other computers out, but not a web page open in a
browser on this one, which can send a form-style POST to `127.0.0.1` without
asking first: enough to stop a recording or change the capture device during a
service. A request that changes something and names the page that sent it in
`Origin` must therefore come from a page this server served; the dock and
review pages send their own origin, and the OBS script sends none. Every
request must also be addressed, in `Host`, to an IP address, `localhost`, or
the host in the `listen` setting, so that a page whose own name is made to
resolve to `127.0.0.1` after it has loaded (DNS rebinding) cannot read or change
anything either. It has no OBS
WebSocket dependency, and makes no outgoing connection unless uploading to the
church website is configured. Live status includes the audio-frame position and capture
health statistics.

Finished-session mutations use the snapshot's monotonically increasing
`revision` as an HTTP precondition. The browser sends it in `If-Match`; a
missing precondition receives 428, and a stale one receives 409 without running
the mutation. On a conflict, the review page reloads the current snapshot.
Responses are adopted only when their revision is at least as new as the one
already displayed, so a slow request cannot roll the interface backwards. Live
dock actions use the capture manager's serial frame clock and do not require an
`If-Match` header.

## Uploading to the church website

With a `publish` section in `config.json`, the review page's Upload MP3 opens
`/upload`, where the talk's details for the website are filled in, checked, and
published. Session schema version 3 added two records for this:

- `talk`: title, date, church, speakers, series, passage, podcast choice, video
  address, image reference or the choice of no image, which new speakers or series the operator has
  confirmed, and a sentence saying where the details were first filled in from.
  It is created by `POST /api/sessions/{id}/talk/prefill` (`talk.prefilled`)
  and edited field by field through `PATCH /api/sessions/{id}/talk`
  (`talk.updated`). Neither makes the export stale.
- `publish`: the upload's status, the site, which MP3 was uploaded, the error if
  it failed, and its progress: every term, post, and attachment ID the site has
  given, recorded as `publish.progress` as soon as it is given.

The raised schema version makes an older application refuse a session rather
than drop the record of what is on the website when it next saves.

Filling in reads, in order of precedence: the preaching programme
(`internal/programme`, an `.xlsx` or `.csv` read with the standard library and
matched by date and service time), the site (names spelt as the site spells
them, and the church's latest series, unless the programme's row leaves its Series
blank), and the channel's public YouTube feed
(the first video published within a window around the recording). The site's
lists of churches, speakers, series, and books, and its latest hundred talks,
are kept in `website-lists.json` beside the sessions and read again after an
hour, so the page still works from the copy when the site cannot be reached.
`GET /api/sessions/{id}/talk/check` reviews the talk against those lists with
`publish.ReviewTalk`, and adds what only the site can say: the image a reference
names or the series uses, and any talk already filed for the church and service
date, compared by the site's Date field rather than the post date.

`POST /api/sessions/{id}/publish` runs the upload in the background, beside the
export jobs: the MP3 cannot be made again, nor the service deleted, while it
runs. `internal/publish` prepares it against the site's current lists, then
creates new terms, a draft talk, the attachment (parented to the talk and given
its title), and finally sends every detail again with the audio and the final
status. Resuming first checks what an earlier attempt made: a talk or file
deleted since is made again, and a file uploaded before the MP3 was made again
is deleted and replaced, since the talk is still a draft until the last step.
A talk already filed for the same church and day stops the upload, before
anything is created, until the operator confirms it. An upload interrupted by
the application stopping is marked failed at start-up with its progress kept.

The application password is read from `website-password.txt` beside
`config.json` when it is needed, never stored in the configuration or returned
by the API. `cmd/sermon-publish` is the same upload as a standalone command,
which reads a session folder without writing to it and keeps its own progress
records under `work/publish-state`.

## Repository map

```text
cmd/sermon-companion/   application entry point, tray icon, and drawn icon
cmd/sermon-publish/     the upload as a standalone command
cmd/wp-probe/           read-only reconnaissance of a WordPress site
obs/                    OBS script that records with the stream, and its tests
internal/app/           local HTTP API and embedded browser UI
internal/applog/        rolling log file and the tail the log page shows
internal/capture/       miniaudio source, audio-frame clock, buffering, and fallback
internal/config/        configuration defaults and create-on-first-run behaviour
internal/master/        per-label two-pass loudness normalisation and MP3
internal/programme/     preaching programme spreadsheet reader
internal/publish/       WordPress client, talk review, and resumable upload
internal/store/         versioned session model and append-only event journal
internal/waveform/      cached compact peak envelope
docs/                   deployment and architecture notes
scripts/                Windows packaging and launch helpers
```

## Validation boundary

The buffering, recovery, editing, retention, and mastering paths have automated
tests. The native capture path additionally needs a normal host process with
audio permission, which a sandbox cannot provide. Before routine use, confirm on
the church Windows computer: the exact miniaudio HDMI device identifier, access
by OBS and Sermon Companion at the same time, the channel layout, and one
complete service-length recording. Some drivers allow only one application to
open a device. If the HDMI device turns out to be exclusive, the intended
fallback is a thin OBS raw-mix adapter feeding the same PCM recorder and sample
clock, rather than a second device capture.
