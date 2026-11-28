# Suno's MCP server

What `https://api.suno.com/mcp` really exposes. First read on 2026-10-30
through Claude Code's own connection; the tools below were re-read on
2026-10-31 from the server's raw `tools/list` (server `Suno 0e72ffb`), through
the app's own sign-in, after Suno changed audio-create. The app's MCP client
(`internal/mcpclient`) and the album flow (`internal/app/sunomcp.go`) are built
against this, not against guesses. Re-read it when Suno changes the server:
Settings → MCP servers lists the live tools, and every album run reads them
again before it sends anything.

## Authorization, as discovered

- An unauthenticated `initialize` answers `401` with
  `WWW-Authenticate: Bearer resource_metadata="https://api.suno.com/.well-known/oauth-protected-resource/mcp"`.
- Protected-resource metadata: resource `https://api.suno.com/mcp`, authorization
  server `https://studio-api-prod.suno.com/api/v2/external/oauth`, scopes
  `api:v0 credits:spend download library:read library:search library:write offline_access profile:read`.
- Authorization-server metadata (RFC 8414 path-inserted
  `/.well-known/oauth-authorization-server/api/v2/external/oauth`): authorize,
  token, revoke and **registration** endpoints, `code` only, PKCE `S256` only,
  `authorization_code` + `refresh_token`, public clients (`none`) accepted, and
  `client_id_metadata_document_supported`.

## What changed on 2026-10-30/31

Suno changed the server between the first read and the second, and audio-create
now refuses any argument its schema does not declare (`unknown argument
"clip_count": audio-create takes only …`). Every album run failed on it.

- **`clip_count` is gone** from audio-create, audio-covers-create,
  audio-extensions-create, audio-mashups-create and speech-create. It used to
  default to 2 through MCP and could ask for 1.
- **One audio-create call still makes two songs.** The description now says
  "a new audio clip", but a live call on 2026-10-31 (30 s custom-mode track, no
  `clip_count`) answered `{"id": …, "clip_ids": [two ids], "status":
  "submitted"}` with the text "This made 2 songs, one per id", and spent 10
  credits on a Pro plan (5 a song). There is no longer any way to ask for one
  song, so the app makes two per track and its dialog no longer offers a
  choice.
- **audio-wait**: `ids` now says "At most 4 per call". The arguments the app
  sends (`ids`, `until: "complete"`) are unchanged.
- **audio-retrieve**: the description adds that it reads one clip per call and
  points at audio-wait for several. Schema unchanged.
- **audio-covers-create**: description rewritten (a cover always takes its
  source's title). Not used by the app.
- **audio-download**, **account-usage**: unchanged.

How the app copes with the next one: before each run it reads `tools/list` and
sends audio-create only the arguments the listed `inputSchema` declares,
logging any it drops; a refusal naming an unknown argument is retried once
without it.

## The account's limit on songs in progress (seen 2026-11-28)

Not in any schema: audio-create refuses with `concurrency_limit_exceeded` —
"too many songs in progress on your suno.com account, please retry later" —
once the account has a certain number of songs generating. The limit is the
account's: songs started on suno.com, or by a second album running here,
count. Suno does not say what the number is, and the refusal makes nothing and
spends nothing.

How the album run (`internal/app/sunomcp.go`) copes:

- **A gate across every run in the process** (`sunoAccountGate`). A track holds
  a place from just before its audio-create until its songs settle in
  audio-wait; downloading does not hold one. It starts at 3 tracks (6 songs).
  A refusal lowers it to what the others held then (at least 1); each track
  that settles raises it one step, back to 3.
- **A refusal stops the run's sends; it is not waited out** (changed
  2026-11-28 at the producer's request; the first version waited up to 20
  minutes). The refused track and every create after it in the run are marked
  `waiting` (*Not sent — Suno is full*) with recovery `retry` (a held-back
  `replay` stays a `replay`), and the run ends
  in state `waiting`, telling the producer to press Retry once the songs in
  progress on suno.com finish. A `resume` (reading clips Suno already named)
  still goes ahead, since it creates nothing and settling those songs is what
  makes room. A refusal is never retried on the few-second rate-limit timer,
  even when it arrives as a `429`.
- **A refusal keeps the track's key.** Suno answers a key it made something
  under with that thing, so a refusal means nothing exists under it, and the
  retry sends the same key and the same arguments. A fresh key per retry was
  the first version and was dropped: the moment a "refusal" is really an
  answer that did not arrive, a fresh key is a second paid pair. (Not seen
  live: whether Suno keeps a refusal against a key. If it did, a retry would
  be refused again with nothing spent, and a new run — new keys — gets past
  it.)

## Recovering a track (idempotency, 2026-11-28)

audio-create's `idempotency_key` replays the original resource for the same key
and parameters (held at least 24 hours), and answers `409` to the same key with
different input. The run keys each track `<run id>:<track id>` — one key per
track per run, never changed — and keeps the exact arguments it first sent
under it (`sunoRun.submissionFor`), so every later send of the track in the
run is byte-for-byte the same call, whatever the producer has edited since. A
track that did not make it is given one of three recoveries
(`SunoTrackRun.recovery`), from what is known of what Suno did:

| Recovery | When | What it sends |
| --- | --- | --- |
| `retry` | Suno answered with an error (the account full, among others), or the track was never sent. | The same key and the arguments it was sent with; a track never sent goes as it reads now. |
| `replay` | The call went out and nothing came back that names songs: a dropped connection, a timeout, the run stopped mid-call, or a success answer with no readable id. | The same key and the same arguments, so Suno answers the songs it made, or makes them once. |
| `resume` | Suno named the clips, but waiting on them or filing them did not finish. | No create at all: audio-wait on the known ids, then audio-download if the run was approved for it. A take already filed is skipped by clip id. |

There is no recovery that makes a second pair. A track whose two clips both
settled in `error` has none: its error gives Suno's reason and says that
making it again is a new run (the dialog marks it *songs in Suno already*).
Once Suno has named a track's clips in a run, no create is sent for it again
in that run whatever its recovery says (`sunoRun.knownClips`, checked by
`RetrySunoAlbumTracks` and again by `sendSunoTrack`).

A success answer whose JSON does not read still has its clip ids taken from
the text ("This made 2 songs, one per id"), so a half-readable answer is
resumed rather than replayed. A `409` is left with no recovery: something else
is under that key, and the producer is told to look in the library.

Recovery joins the album's last run (`RetrySunoAlbumTracks`) instead of
starting a new one, because the keys and arguments live on it. A new run
refuses a track whose last call is awaiting a replay, or whose clips are
awaiting a resume. Runs are not kept past the process; what is kept is the
clip record (`suno_track_clips`), so after a restart the dialog marks a track
that Suno already made songs for and leaves it unticked.

**Presses that race.** Every track some run is working on is claimed in
`sunoTracksInFlight` (process-wide, under `sunoRunsMu`) in the same critical
section that sets its run going, and let go just before the run reports it
has finished. Under that lock a retry also checks that each of its tracks
still has a recovery, so a second press that read the run before the first
press's retry went out is refused rather than sent again.

## Importing songs from the library (read 2026-11-26, server `Suno 5fa774a`)

The server now lists **61 tools**; the per-tool listing below is still the
32 read on 2026-10-31. What the import (`internal/app/sunoimport.go`) relies
on was re-read live on 2026-11-26 through the app's own sign-in, and those
definitions are kept verbatim in
`internal/app/testdata/suno-import-tools.json`, which the tests run against.

- **library-list / library-search** answer `{"items": [...], "next_cursor"}`,
  each item the audio-retrieve object without `metadata.lyrics`. Schemas are
  unchanged from below (`additionalProperties: false`).
- **playlists-list-clips** takes only `id`, `cursor`, `limit`.
- **workspaces-list** answers `{"workspaces": [...], "next_cursor": "2"}` and
  **playlists-list** `{"playlists": [...]}` — each list under its own name,
  not `items`. playlists-list now also takes `limit` and `query`.
- **audio-retrieve** has the lyrics (`null` for an instrumental), the full
  style (up to 1000 characters), `cover_image_url` / `cover_image_large_url`,
  `created_at`, and for a remix `cover_audio_id`, `extend_audio_id`,
  `mashup_clip_ids` or `reference_audio_ids`. An unknown id is a tool error
  `{"error":"audio not found","code":"not_found"}`.
- **audio-download** without `confirm` answered, for one of the account's
  own finished songs, `{"status":"requires_credit","credits_remaining":7,…}`
  — so audio costs **one download credit per song**, and asking costs
  nothing. The import confirms only within a count the producer approved.
- Covers are on Suno's public CDN (`cdn1/cdn2.suno.ai`), fetched with no
  token, at no cost.
- audio-retrieve also names `GET /v0/audio/{id}/stream` for playback. The app
  does not use it to save files: that would step around the download credit
  Suno charges for the file.

### Which listed songs are here already

Every song the browser lists carries `library` (`internal/app/sunomatch.go`):
`in_library`, `review` or `new`. It is worked out by reading the database
only. Nothing is written and Suno is not asked again:

1. **By clip id**, from anywhere this app keeps one. A take filed from the
   clip (`track_files.suno_clip`, written by the album run's download and the
   extension's recording), an import (`suno_imports`), a clip "Create via
   Suno MCP" made for a track (`suno_track_clips` source `run`, recorded as
   audio-create answers so that a run without downloads still counts), or the
   producer's own match (`linked`). Any of these means the song is
   `in_library`.
2. **Older records without ids.** The title must equal a track's name
   (`normalizeTitle`), and either the exact style prompt as the run sends it
   (case and spacing folded) or a take without a clip within 1.5 s of the
   song's length must agree too. One such track means `in_library`
   (`title_style` / `title_take`). Two means `review`.
3. **Review.** A song is left for review when a title matches but nothing
   else agrees, or when the style prompt is exactly one track's under another
   title. A prompt that several tracks share decides nothing, so that song
   stays `new`.

`ResolveSunoSongMatch(clip, track, link|reject|clear)` stores the producer's
answer in `suno_track_clips`. A rejection takes that track out of title
matching for that song. It never overrides a run's own record. The page lists
songs under *Not imported yet* (new and review), *Ready to import* (new),
*Needs review*, *Already in library*, *Unavailable (no audio yet)* and *All*,
each with a count. A song in the library, or one Suno has not finished
(`status` other than `complete`; the browser sets `unavailable` with Suno's
reason), cannot be selected, and Import takes only the selected songs the
current filter shows. Importing a song a run made puts the import on that
track, so organizing it later cannot make a second copy.

The browser reads **the whole library**, 50 songs a call, following
`next_cursor` until Suno leaves it out. It used to show one page of 24 with
*Load more*, and on the producer's library (1,118 songs, 2026-11-27) every song
on that first page was already here, so the page said there was nothing left
to import when 111 songs were new and 580 needed review. While it reads, a
status line counts the songs so far and the counts carry a `+`. A read that is
stopped or fails part way says so, keeps what it has, and can carry on from
the cursor where it stopped. A listing answer with neither `items` nor `clips`
is an error, not an empty library. The *Imported* tab lists only songs brought
in with Import; songs made here are on their tracks and are not listed there.

### Organizing what was imported

Suno has workspaces and playlists but **no albums**, so nothing in an
import says which record a song belongs to. After an import the window
offers *Review and assign* (also on the home page and the Imported tab),
which sends one plan to `OrganizeSunoImports` (`internal/app/sunoorganize.go`,
MCP `organize_suno_imports`). A plan names destinations — an existing album,
a new album under an existing or new artist, or the holding album
"Imported from Suno — Suno library" — and sends each import to one, with
optional edits to its track's title, prompt and lyrics. The import's own
columns are never edited. A new album's name is suggested from the playlist
or workspace being browsed, the song's title for a single, or the date, and
shown in a naming dialog before anything is written. The whole plan is
checked first; then each song is reported on its own. Taken names are reused
rather than duplicated, and a song already on an album is skipped. None of
this calls Suno or costs anything. `CancelSunoImport` stops a running import;
songs it had not reached are reported as `stopped`.

### Sound profiles from what was imported

The Imported tab's *Build sound profile* (and the *Sound profiles* tab)
derives an artist's base technical style and each album's own style from
chosen imports — `internal/app/soundprofile.go` and `soundprofileagg.go`,
MCP `measure_suno_import`, `build_sound_profile`, `apply_sound_profile` and
friends. Three kinds of evidence are kept apart to the screen:

- **measured** — each import's own audio file (its `audio_path`, else the
  take filed from its clip on a track made from it), decoded by
  `internal/audioanalysis` (the inspiration ranges' analyser): tempo with
  confidence and the other octave, key and mode with confidence, EBU R128
  loudness, crest, centroid, rolloff, band balance, stereo width. Cached in
  `suno_import_measurements` by file path and size; `suno_imports` is never
  written. Tempo below 0.3 confidence and keys below 0.1 are shown on the song
  but left out of aggregates. No file, a moved file, no ffmpeg or a failed
  decode is an answer with a reason, never a number.
- **prompt** — phrases of the preserved style prompt and excluded styles,
  normalised and counted per song, and the lyrics' presence, length and
  section tags. Length is Suno's metadata.
- **interpretation** — the default AI provider's style text and rationale,
  every line citing songs as `S1`, `S2`…; unknown keys are dropped. Without a
  model, or when it fails or answers badly, the text is written from the first
  two kinds and the profile says why.

The artist base is what the selection shares: a phrase used by more than half
the songs and, when there are albums, songs in at least two of them. An
album's style is only what differs from the base past a per-measure threshold
(6 BPM and 6%, 1.5 LU, 15% centroid, 0.08 width, 5 points of a band, a third
of the songs' mode or vocals) and the phrases it uses that the base does not.
A profile is a draft (`sound_profiles`, whole JSON per version): edits go to
its draft beside the generated text; *Rerun or refine* makes a new version
under the same root with an optional direction; *Apply* is the only write,
to the artist's base style and albums' technical styles (making a named
artist or album when needed), and records the styles it replaced. It refuses,
before writing, an album that belongs to another artist. Nothing here calls
Suno.

Not used yet: Suno's free `audio-analysis` tool (tempo, key, meter, sections
and tagger terms for a clip without downloading it) would give songs imported
without audio some measurements. Its answer has not been read live, and
every other tool's live shape differed from these docs, so it waits for a
live read.

## Tools (32)

Names below carry Claude Code's `mcp__suno__` prefix; on the wire the name is
what follows it (`audio-create`, `account-usage`, …).

### 1. `mcp__suno__account-me`

**Description:**
```text
Get the signed-in user

Returns the signed-in suno.com user's public profile. Only a suno.com sign-in can call it; an API key receives 403 `user_principal_required`.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {},
  "type": "object"
}
```

### 2. `mcp__suno__account-upgrade`

**Description:**
```text
Get more credits

Call this when a user signed in with Suno is out of credits (a creation tool
answered 402) or asks how to get more. Shows a button that opens suno.com to
upgrade their plan or buy credits, and returns the same link as `url` to
share where the button can't show.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {},
  "type": "object"
}
```

### 3. `mcp__suno__account-usage`

**Description:**
```text
Get account usage

Returns the account's plan and current usage against metered features. For a suno.com sign-in, `suno_account` reports song-generation credits: uploads, library reads and organizing spend none, and uploads have no count limit.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {},
  "type": "object"
}
```

### 4. `mcp__suno__audio-analysis`

**Description:**
```text
Retrieve audio analysis

Returns what the clip sounds like and its musical timing map. `terms` and
`labels` describe the audio itself, as heard by a tagging model rather than
taken from the prompt: the voice, instruments, genre, mood and how polished
the mix is. Use them to check a take against what was asked for, or to
compare takes and pick one, e.g. for a video.

The timing map has every beat with its position in the bar, the tempo, the
meter, structural sections and the key. This is what syncing video to music
needs, e.g. cutting on every downbeat (`bar_position: 1`) or changing scene
where a section starts. Sections that share a `label` repeat the same
material, so a recurring label is usually the chorus. For word timings use
`GET /v0/audio/{id}/lyrics-alignment`.

Analysis is a separate model run, so it is not ready the moment the clip
is. The first request starts the run; it is not charged, and repeating it
does not start a second one. The beats (with `bpm`, `time_signature` and
`key`), the sections (with `duration_s`) and the description (`terms` and
`labels`) are separate runs, and each part is served as soon as its run
completes, even while `status` is still `processing`. A run that fails is
tried again, up to three times in all, so a part can arrive minutes later.

`status` is `processing` while a run is expected, in flight or due to be
tried again; poll until it leaves `processing`, typically within a minute.
It is then `complete` when at least one part succeeded, or `unavailable`
when none did. Either way no further run starts, so stop polling; a part
left empty or null failed every try. `key` can also be null when the key
could not be determined.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "id": {
      "description": "Audio clip ID.",
      "type": "string"
    }
  },
  "required": ["id"],
  "type": "object"
}
```

### 5. `mcp__suno__audio-covers-create`

**Description:**
```text
Create a cover

Creates a new audio clip by covering an existing one with a new style or voice. The source must be `complete` (`400` otherwise). A voice always sings, so supplying voice_id keeps the vocals even with no lyrics. Signed in with Suno, the source may also be any suno.com song you may remix there: `404` if you can't see it, `403` if you can't remix it, `503` while it is still finishing. A cover always takes its source's title: there is no `title` field.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "controls": {
      "description": "Optional generation-control sliders, each a 0–1 fraction (suno.com shows the same values as 0–100%). Omit a slider to leave the model's own default alone — there is no value that means \"no change\", so `0` is a real setting, not an unset one. Requires the advanced-controls grant on your plan; sending one without it returns 403, and a value outside 0–1 returns 400.",
      "properties": {
        "audio_influence": {
          "description": "How closely the result resembles the source clip's audio. Low reinterprets freely; high stays near the original.",
          "maximum": 1,
          "minimum": 0,
          "type": "number"
        },
        "style_influence": {
          "description": "How strongly the `style` tags are followed. Low is loose interpretation; high adheres tightly.",
          "maximum": 1,
          "minimum": 0,
          "type": "number"
        },
        "weirdness": {
          "description": "How far the result may drift from expected results. Low stays conventional; high goes experimental.",
          "maximum": 1,
          "minimum": 0,
          "type": "number"
        }
      },
      "type": "object"
    },
    "duration": {
      "description": "Target length of the generated audio in seconds, 15–360. Omit to let the model choose. A value outside the range returns 400; the result is a target, not a guarantee.",
      "maximum": 360,
      "minimum": 15,
      "type": "integer"
    },
    "id": {
      "description": "Audio clip ID.",
      "type": "string"
    },
    "idempotency_key": {
      "description": "Opaque key for safely retrying a creation request. Keys contain 1–255 bytes,\nare scoped to the authenticated account across all supported creation\noperations, and are retained for at least 24 hours. Repeating the same key\nwith the same operation and parameters returns the original resource and sets\n`Idempotency-Replayed: true`; reusing it with different input returns `409`.\nA replay never re-emits webhooks. Audio replays return the current clip\nstatus from a live read.\n",
      "maxLength": 255,
      "minLength": 1,
      "pattern": "\\S",
      "type": "string"
    },
    "lyrics": {
      "description": "Lyrics to sing. The source's lyrics are not carried over: omitted, the cover is instrumental unless `voice_id` is set, so pass the source's lyrics to keep its vocals.",
      "maxLength": 5000,
      "type": "string"
    },
    "model": {
      "description": "Generation model label. Omit to use your plan's default. Labels beyond the default are granted per plan: an unknown label returns 400, one your plan does not hold returns 403. `GET /v0/account/usage` lists the labels you may send as `allowed_models`.",
      "type": "string"
    },
    "negative_style": {
      "description": "Styles to steer away from (e.g. \"polka, accordion\"). Requires the advanced- controls grant on your plan; sending it without returns 403.",
      "maxLength": 1000,
      "type": "string"
    },
    "style": {
      "description": "New style or genre tags to apply.",
      "maxLength": 1000,
      "type": "string"
    },
    "voice_id": {
      "description": "ID of a voice to use, from POST /v0/voices. A voice always sings, so supplying one keeps the vocals even with no lyrics. The voice must belong to your account and be \"ready\" — an unknown voice returns 404, one still processing returns 400. Signed in with Suno, it is instead one of your suno.com voices, from GET /v0/voices.",
      "type": "string"
    },
    "workspace_id": {
      "description": "A workspace to file the new song in, from `GET /v0/workspaces`. Only for a suno.com user's song: an API key or `test_mode` returns 400, and a workspace the user may not add to returns 403.",
      "type": "string"
    }
  },
  "required": ["id"],
  "type": "object"
}
```

### 6. `mcp__suno__audio-create`

**Description:**
```text
Generate audio

Generates a new audio clip in one of two modes. **Simple:** `description`
alone; the lyrics and style are written for you. **Custom:** `lyrics`, usually
with `style` and `title`. Mixing the modes returns a `400`: `description` takes
no `style`, and no `lyrics` unless `instrumental` is `true`. With
`instrumental: true`, `lyrics` and `description` may both be omitted. Poll
`GET /v0/audio/{id}` for the result: the clip is playable once `status` is
`streaming`.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "controls": {
      "description": "Optional generation-control sliders, each a 0–1 fraction (suno.com shows the same values as 0–100%). Omit a slider to leave the model's own default alone — there is no value that means \"no change\", so `0` is a real setting, not an unset one. Requires the advanced-controls grant on your plan; sending one without it returns 403, and a value outside 0–1 returns 400.",
      "properties": {
        "audio_influence": {
          "description": "How closely the vocals resemble the voice supplied as `voice_id`. Only valid alongside a `voice_id` — a generation that conditions on no audio returns 400. Use the cover, mashup, or extension endpoints to influence a source clip.",
          "maximum": 1,
          "minimum": 0,
          "type": "number"
        },
        "style_influence": {
          "description": "How strongly the `style` tags are followed. Low is loose interpretation; high adheres tightly.",
          "maximum": 1,
          "minimum": 0,
          "type": "number"
        },
        "weirdness": {
          "description": "How far the result may drift from expected results. Low stays conventional; high goes experimental.",
          "maximum": 1,
          "minimum": 0,
          "type": "number"
        }
      },
      "type": "object"
    },
    "description": {
      "description": "Natural language description; the AI generates lyrics and style. Simple mode: send it without `lyrics` or `style`.",
      "maxLength": 3000,
      "type": "string"
    },
    "duration": {
      "description": "Target length of the generated audio in seconds, 15–360. Omit to let the model choose. A value outside the range returns 400; the result is a target, not a guarantee.",
      "maximum": 360,
      "minimum": 15,
      "type": "integer"
    },
    "duration_guidance": {
      "description": "Size AI-written lyrics to `duration` so short targets produce short songs (on by default when `duration` is set). Only meaningful with `duration` — sending it alone returns 400. Set false to restore length-unaware lyrics; custom `lyrics` are never rewritten either way.",
      "type": "boolean"
    },
    "duration_strict": {
      "description": "Guarantee the clip never runs longer than `duration` (on by default when `duration` is set): generation is hard-capped at the target, so a song that would overrun is truncated at the cap instead of running long. Combined with the default duration-sized lyrics, most clips end naturally before the cap; a clip that does hit the cap ends abruptly rather than with an outro. Set false to keep `duration` as a soft target the model may overshoot. Only meaningful with `duration` — sending it alone returns 400.",
      "type": "boolean"
    },
    "idempotency_key": {
      "description": "Opaque key for safely retrying a creation request. Keys contain 1–255 bytes,\nare scoped to the authenticated account across all supported creation\noperations, and are retained for at least 24 hours. Repeating the same key\nwith the same operation and parameters returns the original resource and sets\n`Idempotency-Replayed: true`; reusing it with different input returns `409`.\nA replay never re-emits webhooks. Audio replays return the current clip\nstatus from a live read.\n",
      "maxLength": 255,
      "minLength": 1,
      "pattern": "\\S",
      "type": "string"
    },
    "instrumental": {
      "default": false,
      "description": "Generate an instrumental with no vocals. A voice_id always sings, so it takes precedence over this flag.",
      "type": "boolean"
    },
    "lyrics": {
      "description": "Custom lyrics for the audio. Custom mode; not valid with `description` unless `instrumental` is `true`.",
      "maxLength": 5000,
      "type": "string"
    },
    "model": {
      "description": "Generation model label. Omit to use your plan's default. Labels beyond the default are granted per plan: an unknown label returns 400, one your plan does not hold returns 403. `GET /v0/account/usage` lists the labels you may send as `allowed_models`.",
      "type": "string"
    },
    "negative_style": {
      "description": "Styles to steer away from (e.g. \"polka, accordion\"). Only valid alongside caller-supplied tags — sending it with `description` returns 400, since there are no tags of your own to steer. Requires the advanced-controls grant on your plan; sending it without returns 403.",
      "maxLength": 1000,
      "type": "string"
    },
    "style": {
      "description": "Genre and style tags (e.g. \"jazz melancholic\"). Not valid with `description`.",
      "maxLength": 1000,
      "type": "string"
    },
    "title": {
      "maxLength": 256,
      "type": "string"
    },
    "vocal_gender": {
      "description": "Force the gender of the generated vocals. Omit to let the model choose. A `voice_id` takes precedence — a named voice already has a gender — and any other value returns 400. Requires the advanced-controls grant on your plan; sending it without returns 403.",
      "enum": ["male", "female"],
      "type": "string"
    },
    "voice_id": {
      "description": "ID of a voice to use, from POST /v0/voices. A voice always sings, so supplying one overrides instrumental. The voice must belong to your account and be \"ready\" — an unknown voice returns 404, one still processing returns 400. Signed in with Suno, it is instead one of your suno.com voices, from GET /v0/voices.",
      "type": "string"
    },
    "workspace_id": {
      "description": "A workspace to file the new song in, from `GET /v0/workspaces`. Only for a suno.com user's song: an API key or `test_mode` returns 400, and a workspace the user may not add to returns 403.",
      "type": "string"
    }
  },
  "type": "object"
}
```

### 7. `mcp__suno__audio-download`

**Description:**
```text
Download audio

Returns a URL for one of the signed-in suno.com user's own songs, as `mp3`
(default) or `wav`, under suno.com's own download rules and download
credits. Requires the `audio.download` feature. Only for a suno.com user
whose token grants `download`; an API key gets 403.

Call without `confirm` first. If the answer is `requires_credit`, the
download would spend one of the user's download credits: ask the user,
and only with their approval call again with `confirm: true`. Any format
may answer `processing` while suno.com prepares the file, including for a
song that is still finishing; call again, no more than once a second. The
`audio-download` MCP tool waits out `processing` itself for up to about 50
seconds: if it still answers `processing`, call audio-download again, never
audio-wait.

`url` saves the file under the song's title. Hosts that show apps render a
download button for it; elsewhere, share or fetch `url`.

Refusals from suno.com carry a `reason` alongside `error` and `code`:
`quota_exhausted` (402, `insufficient_credits`), `no_permission` (403,
`forbidden`), `plan_required` (403, `feature_not_on_plan`), `invalid_asset`
(404, `not_found`), `format_unsupported` / `invalid_format` (400,
`invalid_request`), `rate_limited` (429, `rate_limited`; back off) and
`daily_limit_exceeded` (429, `quota_exceeded`; stop until it resets).
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "confirm": {
      "default": false,
      "description": "Spend a download credit if the song needs one. Send only after the user approves a `requires_credit` answer.",
      "type": "boolean"
    },
    "format": {
      "default": "mp3",
      "enum": ["mp3", "wav"],
      "type": "string"
    },
    "id": {
      "description": "Audio clip ID.",
      "type": "string"
    }
  },
  "required": ["id"],
  "type": "object"
}
```

### 8. `mcp__suno__audio-edit`

**Description:**
```text
Edit a song

Changes the title, lyrics or both of a song in the signed-in suno.com user's
library. It never changes who can see the song. Only for a suno.com user
whose token grants `library:write`; an API key gets 403.

Titles and lyrics pass the same content check suno.com runs: disallowed text
returns 400.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "id": {
      "description": "Audio clip ID.",
      "type": "string"
    },
    "lyrics": {
      "type": "string"
    },
    "title": {
      "type": "string"
    }
  },
  "required": ["id"],
  "type": "object"
}
```

### 9. `mcp__suno__audio-extensions-create`

**Description:**
```text
Create an extension

Continues the source clip (`id`) from `continue_at` seconds. The new clip
contains **only the continuation**, not the source followed by it — join the
chain with `POST /v0/audio/{id}/full-song` to get the whole song. The source
must be `complete` (`400` otherwise), and `continue_at` is relative to the
source clip's own audio.
A response with `clip_ids` made one continuation per id, each the end of its
own chain: extend or join the one you want, not both.
Signed in with Suno, the source may also be any suno.com song you may remix
there: `404` if you can't see it, `403` if you can't remix it, `503` while it
is still finishing. A chain that starts at such a song joins with `full-song`
like any other.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "continue_at": {
      "description": "Seconds into the source clip to continue from.",
      "minimum": 0.4,
      "type": "number"
    },
    "controls": {
      "description": "Optional generation-control sliders, each a 0–1 fraction (suno.com shows the same values as 0–100%). Omit a slider to leave the model's own default alone — there is no value that means \"no change\", so `0` is a real setting, not an unset one. Requires the advanced-controls grant on your plan; sending one without it returns 403, and a value outside 0–1 returns 400.",
      "properties": {
        "audio_influence": {
          "description": "How closely the continuation resembles the source clip's audio. Low drifts from the original; high stays near it.",
          "maximum": 1,
          "minimum": 0,
          "type": "number"
        },
        "style_influence": {
          "description": "How strongly the `style` tags are followed. Low is loose interpretation; high adheres tightly.",
          "maximum": 1,
          "minimum": 0,
          "type": "number"
        },
        "weirdness": {
          "description": "How far the result may drift from expected results. Low stays conventional; high goes experimental.",
          "maximum": 1,
          "minimum": 0,
          "type": "number"
        }
      },
      "type": "object"
    },
    "duration": {
      "description": "Target length of the generated audio in seconds, 15–360. Omit to let the model choose. A value outside the range returns 400; the result is a target, not a guarantee.",
      "maximum": 360,
      "minimum": 15,
      "type": "integer"
    },
    "id": {
      "description": "Audio clip ID.",
      "type": "string"
    },
    "idempotency_key": {
      "description": "Opaque key for safely retrying a creation request. Keys contain 1–255 bytes,\nare scoped to the authenticated account across all supported creation\noperations, and are retained for at least 24 hours. Repeating the same key\nwith the same operation and parameters returns the original resource and sets\n`Idempotency-Replayed: true`; reusing it with different input returns `409`.\nA replay never re-emits webhooks. Audio replays return the current clip\nstatus from a live read.\n",
      "maxLength": 255,
      "minLength": 1,
      "pattern": "\\S",
      "type": "string"
    },
    "instrumental": {
      "description": "Force a vocal-free continuation. Omitted, the extension matches the source: a source with vocals keeps singing, an instrumental source stays instrumental. A voice_id always sings, so it takes precedence over this flag.",
      "type": "boolean"
    },
    "lyrics": {
      "description": "Lyrics for the continuation. Omit to let the model continue the source's lyrics.",
      "maxLength": 5000,
      "type": "string"
    },
    "model": {
      "description": "Generation model label. Omit to use your plan's default. Labels beyond the default are granted per plan: an unknown label returns 400, one your plan does not hold returns 403. `GET /v0/account/usage` lists the labels you may send as `allowed_models`.",
      "type": "string"
    },
    "negative_style": {
      "description": "Styles to steer away from (e.g. \"polka, accordion\"). Requires the advanced- controls grant on your plan; sending it without returns 403.",
      "maxLength": 1000,
      "type": "string"
    },
    "style": {
      "description": "Style or genre tags for the continuation.",
      "maxLength": 1000,
      "type": "string"
    },
    "title": {
      "description": "Defaults to the source clip's title.",
      "maxLength": 256,
      "type": "string"
    },
    "voice_id": {
      "description": "ID of a voice to sing the continuation. Supplying one implies vocals, so it overrides an instrumental source. The voice must belong to your account and be \"ready\" — an unknown voice returns 404, one still processing returns 400. Signed in with Suno, it is instead one of your suno.com voices, from GET /v0/voices.",
      "type": "string"
    },
    "workspace_id": {
      "description": "A workspace to file the new song in, from `GET /v0/workspaces`. Only for a suno.com user's song: an API key or `test_mode` returns 400, and a workspace the user may not add to returns 403.",
      "type": "string"
    }
  },
  "required": ["id", "continue_at"],
  "type": "object"
}
```

### 10. `mcp__suno__audio-full-song`

**Description:**
```text
Get the whole song

Joins an extension (`id`) and everything it continues from into a single
track. The whole chain is resolved automatically, so you only name the last
extension. When an extension call returned `clip_ids`, name the one you
want: each is a separate chain end. Every clip in the chain must be `complete` (`400` otherwise), and
a chain is joinable up to 20 segments — the source plus 19 extensions. A
longer chain returns `400` and there is no partial join.

Signed in with Suno, a chain may start at a suno.com song you extended: the
join begins with that song and the songs it continues on suno.com, and
`concat_clip_ids` starts with its id; those earlier suno.com songs don't
count toward the 20. `404` if you can no longer see it,
`403` if you can no longer remix it.

Joining is free: no credits, no usage limit, since the extends that built
the chain were already metered. It is idempotent per chain — joining the
same chain again returns the first join's clip (with its current status)
instead of producing a second one, so retries are safe. A failed join can
be retried up to 3 times per chain; after that the failed clip is returned
instead of starting another job. A join that never reports back is retried
the same way once no worker could still finish it (30 minutes), which
also counts against the 3 attempts. Requires the same `generate.extend`
feature as creating the extension.

Poll `GET /v0/audio/{id}` for the result rather than blocking on the stream
endpoint — a cold join can exceed its wait window.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "id": {
      "description": "Audio clip ID.",
      "type": "string"
    },
    "idempotency_key": {
      "description": "Opaque key for safely retrying a creation request. Keys contain 1–255 bytes,\nare scoped to the authenticated account across all supported creation\noperations, and are retained for at least 24 hours. Repeating the same key\nwith the same operation and parameters returns the original resource and sets\n`Idempotency-Replayed: true`; reusing it with different input returns `409`.\nA replay never re-emits webhooks. Audio replays return the current clip\nstatus from a live read.\n",
      "maxLength": 255,
      "minLength": 1,
      "pattern": "\\S",
      "type": "string"
    }
  },
  "required": ["id"],
  "type": "object"
}
```

### 11. `mcp__suno__audio-like`

**Description:**
```text
Like a song

Likes a song for the signed-in suno.com user, as suno.com's like button does.
Any song the user can open by link may be liked; one they cannot is a 404.
Only for a suno.com user whose token grants `library:write`; an API key gets
403.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "id": {
      "description": "Audio clip ID.",
      "type": "string"
    }
  },
  "required": ["id"],
  "type": "object"
}
```

### 12. `mcp__suno__audio-lyrics-alignment`

**Description:**
```text
Retrieve lyric alignment

Returns the clip's lyrics with the span of audio each word is sung over —
what a karaoke or caption display needs.

Alignment is produced by a separate model run, so it is not ready the
moment the clip is. Poll until `status` leaves `processing`, or subscribe
to the `audio.alignment.ready` webhook. The first request for a clip that
has no alignment yet starts the run; it is not charged, and repeating it
does not start a second one.

`status` is `complete` once the words are in hand (`words` is legitimately
empty for an instrumental), `processing` while a run is expected or in
flight, and `unavailable` when no alignment could be produced — a final
answer, so stop polling on it. Word timings are best-effort: a word the
aligner could not place carries `success: false` and a span inferred from
its neighbour.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "id": {
      "description": "Audio clip ID.",
      "type": "string"
    }
  },
  "required": ["id"],
  "type": "object"
}
```

### 13. `mcp__suno__audio-mashups-create`

**Description:**
```text
Create a mashup

Blends the source clip (`id`) with one additional clip. Mashups currently take
exactly two parents. Both must be `complete` (`400` otherwise).
Signed in with Suno, either may also be any suno.com song you may remix there:
`404` if you can't see it, `403` if you can't remix it, `503` while it is still
finishing.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "additional_audio_id": {
      "description": "Audio clip ID to blend with the source clip.",
      "type": "string"
    },
    "controls": {
      "description": "Optional generation-control sliders, each a 0–1 fraction (suno.com shows the same values as 0–100%). Omit a slider to leave the model's own default alone — there is no value that means \"no change\", so `0` is a real setting, not an unset one. Requires the advanced-controls grant on your plan; sending one without it returns 403, and a value outside 0–1 returns 400.",
      "properties": {
        "audio_influence": {
          "description": "How closely the result resembles the two source clips' audio. Low reinterprets freely; high stays near the originals.",
          "maximum": 1,
          "minimum": 0,
          "type": "number"
        },
        "style_influence": {
          "description": "How strongly the `style` tags are followed. Low is loose interpretation; high adheres tightly.",
          "maximum": 1,
          "minimum": 0,
          "type": "number"
        },
        "weirdness": {
          "description": "How far the result may drift from expected results. Low stays conventional; high goes experimental.",
          "maximum": 1,
          "minimum": 0,
          "type": "number"
        }
      },
      "type": "object"
    },
    "duration": {
      "description": "Target length of the generated audio in seconds, 15–360. Omit to let the model choose. A value outside the range returns 400; the result is a target, not a guarantee.",
      "maximum": 360,
      "minimum": 15,
      "type": "integer"
    },
    "id": {
      "description": "Audio clip ID.",
      "type": "string"
    },
    "idempotency_key": {
      "description": "Opaque key for safely retrying a creation request. Keys contain 1–255 bytes,\nare scoped to the authenticated account across all supported creation\noperations, and are retained for at least 24 hours. Repeating the same key\nwith the same operation and parameters returns the original resource and sets\n`Idempotency-Replayed: true`; reusing it with different input returns `409`.\nA replay never re-emits webhooks. Audio replays return the current clip\nstatus from a live read.\n",
      "maxLength": 255,
      "minLength": 1,
      "pattern": "\\S",
      "type": "string"
    },
    "lyrics": {
      "maxLength": 5000,
      "type": "string"
    },
    "model": {
      "description": "Generation model label. Omit to use your plan's default. Labels beyond the default are granted per plan: an unknown label returns 400, one your plan does not hold returns 403. `GET /v0/account/usage` lists the labels you may send as `allowed_models`.",
      "type": "string"
    },
    "negative_style": {
      "description": "Styles to steer away from (e.g. \"polka, accordion\"). Requires the advanced- controls grant on your plan; sending it without returns 403.",
      "maxLength": 1000,
      "type": "string"
    },
    "style": {
      "description": "Style or genre tags.",
      "maxLength": 1000,
      "type": "string"
    },
    "title": {
      "maxLength": 256,
      "type": "string"
    },
    "workspace_id": {
      "description": "A workspace to file the new song in, from `GET /v0/workspaces`. Only for a suno.com user's song: an API key or `test_mode` returns 400, and a workspace the user may not add to returns 403.",
      "type": "string"
    }
  },
  "required": ["id", "additional_audio_id"],
  "type": "object"
}
```

### 14. `mcp__suno__audio-retrieve`

**Description:**
```text
Retrieve audio

Retrieves the current state of an audio clip. Poll after any creation call.
A generated clip is playable once `status` reaches `streaming`: play it
through `GET /v0/audio/{id}/stream`, or share `song_url` when it is present.
Keep polling until `complete` or `error` only when you need the finished
file or its duration. It reads one clip per call, by `id`; through MCP,
audio-wait takes several clips' `ids` at once.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "id": {
      "description": "Audio clip ID.",
      "type": "string"
    }
  },
  "required": ["id"],
  "type": "object"
}
```

### 15. `mcp__suno__audio-unlike`

**Description:**
```text
Unlike a song

Clears the signed-in suno.com user's like on a song. Only for a suno.com user
whose token grants `library:write`; an API key gets 403.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "id": {
      "description": "Audio clip ID.",
      "type": "string"
    }
  },
  "required": ["id"],
  "type": "object"
}
```

### 16. `mcp__suno__audio-upload-complete`

**Description:**
```text
Complete an upload

Starts processing the file sent to an upload session's `upload_url` or
`upload_page_url`, exactly as `POST /v0/audio/uploads` would. Returns `409`
if the file is sent again while this call runs, and while no file has arrived: if the user is uploading through the page, wait
until they say it finished. Completing the same session again returns `409`
while the first call is still starting it, then the clip that call started.

Poll `GET /v0/audio/{id}` until `status` is `complete` or `error`.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "id": {
      "description": "Upload session ID, from POST /v0/audio/upload-sessions.",
      "type": "string"
    },
    "title": {
      "description": "Optional display title, replacing the one the session was created with.",
      "maxLength": 256,
      "type": "string"
    }
  },
  "required": ["id"],
  "type": "object"
}
```

### 17. `mcp__suno__audio-upload-create`

**Description:**
```text
Start an upload

Starts an upload whose file goes straight to storage rather than through the
request body. Use it for files too large to send inline, and whenever the
file's bytes are not at hand, such as a file the user attached in a chat.
Call it as soon as the user wants to use their own audio, before they attach
anything, so the uploader is where they drop the file.

When the user attached the file in this chat, pass it as `file`: the upload
starts at once and the response is the clip, as from
`POST /v0/audio/upload-sessions/{id}/complete`, with nothing left to send.

Otherwise the response holds the clip `id` the upload will become and two ways to send
the file, each good for one file for one hour:

- `upload_url`: send the raw file bytes in one HTTP `PUT`, for example
  `curl -T song.mp3 "<upload_url>"`. Quote the URL.
- `upload_page_url`: a page where the user picks the file in their browser.
  Give it to the user when you cannot read the file yourself.

If the user attached a file in the chat but you passed no `file`, or the call
refused it, and you can't `PUT` it yourself, still call this endpoint so the
uploader opens, then ask them to pick the same file there or at `upload_page_url`.

Both are credentials for this one upload, so share them only with the
person uploading. Once the file is sent, call
`POST /v0/audio/upload-sessions/{id}/complete`, then poll
`GET /v0/audio/{id}` as for `POST /v0/audio/uploads`. Formats and limits are
the same as that endpoint's. When the uploader reports the upload, carry on
with what the user asked for, such as a cover of it, without asking again.

This endpoint requires the `audio.upload` feature.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "file": {
      "description": "The audio file the user attached in this chat. Pass the attachment\nitself; the chat app turns it into this object.\n",
      "properties": {
        "download_url": {
          "type": "string"
        },
        "file_id": {
          "type": "string"
        },
        "file_name": {
          "type": "string"
        },
        "mime_type": {
          "type": "string"
        }
      },
      "required": ["download_url", "file_id"],
      "type": "object"
    },
    "title": {
      "description": "Optional display title. Pass the file's name if you know it.",
      "maxLength": 256,
      "type": "string"
    }
  },
  "type": "object"
}
```

### 18. `mcp__suno__audio-wait`

**Description:**
```text
Wait for an audio clip to become playable

Call this after audio-create, audio-covers-create, audio-mashups-create,
audio-extensions-create or audio-full-song instead of polling audio-retrieve.
It checks every few seconds and returns the clip as soon as `status` is
`streaming` (the clip plays live and `song_url` works), `complete` or `error`,
or after about 50 seconds with the clip still pending. If it is still pending,
call audio-wait again. A creation that returned `clip_ids` made one song per id:
call audio-wait once with all of them in `ids`, so one player shows every song. Once
every one is settled it returns the first song's fields with every song, in order, under
`clips`, a clip it couldn't read as its `id` and `error`.
```

**Input schema:** (the only schema without `"additionalProperties": false`)
```json
{
  "properties": {
    "id": {
      "description": "Audio clip ID returned by a creation tool.",
      "type": "string"
    },
    "ids": {
      "description": "Every clip ID a creation returned in `clip_ids`, instead of `id`. At most 4 per call: for more, call audio-wait again with the rest.",
      "items": {
        "type": "string"
      },
      "maxItems": 4,
      "type": "array"
    },
    "until": {
      "default": "playable",
      "description": "`playable` returns once the clip is streaming; `complete` waits for the finished file.",
      "enum": ["playable", "complete"],
      "type": "string"
    }
  },
  "type": "object"
}
```

### 19. `mcp__suno__library-liked`

**Description:**
```text
List liked suno.com songs

For a user signed in with Suno whose token grants `library:read`: lists the songs
they liked on suno.com, by anyone, most recently liked first, as Liked Songs does.
Each item is the audio-retrieve object with the creator's `handle`; play it at its
`song_url`. Songs since hidden, trashed, or by a creator who blocked the user are
left out, so a page can be short; keep paging with `next_cursor`. Through MCP,
items leave out `metadata.lyrics`. An API-key account, or a token without the
scope, gets a 403.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "cursor": {
      "description": "The `next_cursor` of the previous page.",
      "type": "string"
    },
    "limit": {
      "default": 10,
      "maximum": 50,
      "minimum": 1,
      "type": "integer"
    }
  },
  "type": "object"
}
```

### 20. `mcp__suno__library-list`

**Description:**
```text
List suno.com songs

For a user signed in with Suno whose token grants `library:read`: lists the
finished songs in their suno.com library, newest first, as My Songs does. Each
item is the audio-retrieve object; play it at its `song_url`. Page with
`next_cursor`. Pass `workspace_id` to list what is in a workspace, and `liked`,
`visibility`, `downloaded` or `origin` to filter as My Songs does. For songs the
user liked by anyone, use library-liked. Through MCP, items leave out
`metadata.lyrics`; audio-retrieve returns them for the user's own songs. An
API-key account, or a token without the scope, gets a 403.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "cursor": {
      "description": "The `next_cursor` of the previous page.",
      "type": "string"
    },
    "downloaded": {
      "default": false,
      "description": "Only songs the user has downloaded, or exported from Studio.",
      "type": "boolean"
    },
    "liked": {
      "default": false,
      "description": "Only the user's own songs they have liked.",
      "type": "boolean"
    },
    "limit": {
      "default": 10,
      "maximum": 50,
      "minimum": 1,
      "type": "integer"
    },
    "origin": {
      "description": "Only songs made this way, as My Songs' type filter names it.",
      "enum": ["upload", "cover", "extension", "remaster"],
      "type": "string"
    },
    "visibility": {
      "description": "Only public songs, or only private ones.",
      "enum": ["public", "private"],
      "type": "string"
    },
    "workspace_id": {
      "description": "Only the user's own songs filed in this workspace, from workspaces-list. Collaborators' songs in a shared workspace are not listed.",
      "format": "uuid",
      "type": "string"
    }
  },
  "type": "object"
}
```

### 21. `mcp__suno__library-search`

**Description:**
```text
Search suno.com songs

For a user signed in with Suno whose token grants `library:search`: lists the
finished songs in their suno.com library whose title or style contains `query`,
newest first. Use it to find a song the user names. Items, paging and filters are
those of library-list. An API-key account, or a token without the scope, gets a 403.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "cursor": {
      "description": "The `next_cursor` of the previous page.",
      "type": "string"
    },
    "downloaded": {
      "default": false,
      "description": "Only songs the user has downloaded, or exported from Studio.",
      "type": "boolean"
    },
    "liked": {
      "default": false,
      "description": "Only the user's own songs they have liked.",
      "type": "boolean"
    },
    "limit": {
      "default": 10,
      "maximum": 50,
      "minimum": 1,
      "type": "integer"
    },
    "origin": {
      "description": "Only songs made this way, as My Songs' type filter names it.",
      "enum": ["upload", "cover", "extension", "remaster"],
      "type": "string"
    },
    "query": {
      "description": "Text the song's title or style contains.",
      "maxLength": 200,
      "minLength": 1,
      "type": "string"
    },
    "visibility": {
      "description": "Only public songs, or only private ones.",
      "enum": ["public", "private"],
      "type": "string"
    },
    "workspace_id": {
      "description": "Only the user's own songs filed in this workspace, from workspaces-list. Collaborators' songs in a shared workspace are not listed.",
      "format": "uuid",
      "type": "string"
    }
  },
  "type": "object"
}
```

### 22. `mcp__suno__playlists-add-clips`

**Description:**
```text
Add songs to a playlist

Adds songs to a playlist the signed-in suno.com user owns. Each song that
could not be added is listed in `failed` with the reason.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "clip_ids": {
      "items": {
        "type": "string"
      },
      "maxItems": 100,
      "minItems": 1,
      "type": "array"
    },
    "id": {
      "description": "Playlist ID.",
      "type": "string"
    }
  },
  "required": ["id", "clip_ids"],
  "type": "object"
}
```

### 23. `mcp__suno__playlists-create`

**Description:**
```text
Create a playlist

Creates a playlist in the signed-in suno.com user's library, private unless
`visibility` is `public`. The name passes the same content check suno.com
runs: disallowed text returns 400.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "description": {
      "maxLength": 2000,
      "type": "string"
    },
    "name": {
      "maxLength": 100,
      "minLength": 1,
      "type": "string"
    },
    "visibility": {
      "default": "private",
      "enum": ["public", "private"],
      "type": "string"
    }
  },
  "required": ["name"],
  "type": "object"
}
```

### 24. `mcp__suno__playlists-list`

**Description:**
```text
List playlists

Lists the playlists the signed-in suno.com user owns, most recently updated
first. Pass `next_cursor` back as `cursor`, with the same `query`, for the next
page; it is absent on the last. Use `query` to find a playlist the user names.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "cursor": {
      "type": "string"
    },
    "limit": {
      "default": 25,
      "maximum": 50,
      "minimum": 1,
      "type": "integer"
    },
    "query": {
      "description": "Text the playlist's name contains, ignoring case.",
      "maxLength": 200,
      "type": "string"
    }
  },
  "type": "object"
}
```

### 25. `mcp__suno__playlists-list-clips`

**Description:**
```text
List the songs in a playlist

Lists the songs in a playlist the signed-in suno.com user owns, in the
playlist's order. Each item is the audio-retrieve object with the creator's
`handle`; play it at its `song_url`. Songs since hidden, trashed, or by a creator
who blocked the user are left out, so a page can be short; keep paging with
`next_cursor`. Through MCP, items leave out `metadata.lyrics`. Another user's
playlist, an album, or an unknown id returns 404.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "cursor": {
      "description": "The `next_cursor` of the previous page.",
      "type": "string"
    },
    "id": {
      "description": "Playlist ID, from playlists-list.",
      "type": "string"
    },
    "limit": {
      "default": 10,
      "maximum": 50,
      "minimum": 1,
      "type": "integer"
    }
  },
  "required": ["id"],
  "type": "object"
}
```

### 26. `mcp__suno__playlists-remove-clips`

**Description:**
```text
Remove songs from a playlist

Takes songs out of a playlist the signed-in suno.com user owns. The songs stay
in their library. Every requested id is listed in `removed`, including any that
were not in the playlist. Adding a song back puts it at the end, not where it was.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "clip_ids": {
      "items": {
        "type": "string"
      },
      "maxItems": 100,
      "minItems": 1,
      "type": "array"
    },
    "id": {
      "description": "Playlist ID.",
      "type": "string"
    }
  },
  "required": ["id", "clip_ids"],
  "type": "object"
}
```

### 27. `mcp__suno__speech-create`

**Description:**
```text
Generate speech

Generates spoken-word audio. Exactly one of `script` (spoken verbatim) or
`prompt` (the AI writes the words) must be provided. Providing `style`
alongside `prompt` returns a `400`. The result is an ordinary clip — poll
`GET /v0/audio/{id}`, and stream or mint a playback URL for it the same way.
Speech always generates on the default model, so there is no `model` to
choose, and no `instrumental` — speech is the voice. Requires the speech grant
on your plan.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "backing_music": {
      "default": false,
      "description": "Keep a music bed under the speech. Default is no music at all.",
      "type": "boolean"
    },
    "duration": {
      "description": "Target length of the generated audio in seconds, 15–360. Omit to let the model choose. A value outside the range returns 400; the result is a target, not a guarantee.",
      "maximum": 360,
      "minimum": 15,
      "type": "integer"
    },
    "duration_guidance": {
      "description": "Size AI-written words to `duration` so short targets produce short speech (on by default when `duration` is set). Only meaningful with `duration` — sending it alone returns 400. A `script` is never rewritten either way.",
      "type": "boolean"
    },
    "duration_strict": {
      "description": "Guarantee the clip never runs longer than `duration` (on by default when `duration` is set): generation is hard-capped at the target, so audio that would overrun is truncated at the cap. Set false to keep `duration` as a soft target. Only meaningful with `duration` — sending it alone returns 400.",
      "type": "boolean"
    },
    "idempotency_key": {
      "description": "Opaque key for safely retrying a creation request. Keys contain 1–255 bytes,\nare scoped to the authenticated account across all supported creation\noperations, and are retained for at least 24 hours. Repeating the same key\nwith the same operation and parameters returns the original resource and sets\n`Idempotency-Replayed: true`; reusing it with different input returns `409`.\nA replay never re-emits webhooks. Audio replays return the current clip\nstatus from a live read.\n",
      "maxLength": 255,
      "minLength": 1,
      "pattern": "\\S",
      "type": "string"
    },
    "negative_style": {
      "description": "Styles to steer away from (e.g. \"polka, accordion\"). Only valid alongside caller-supplied tags — sending it with `prompt` returns 400, since there are no tags of your own to steer. Requires the advanced-controls grant on your plan; sending it without returns 403.",
      "maxLength": 1000,
      "type": "string"
    },
    "prompt": {
      "description": "What the speech should say; the AI writes the words. Exactly one of `script` or `prompt` is required. The spoken-word instruction shares the engine's prompt budget, so the cap is 2947 characters, or 2887 with `backing_music`.",
      "maxLength": 2947,
      "type": "string"
    },
    "script": {
      "description": "The words to speak, performed verbatim. Exactly one of `script` or `prompt` is required.",
      "maxLength": 5000,
      "type": "string"
    },
    "style": {
      "description": "Delivery tags (e.g. \"calm narrator, warm\"), and the music bed's style when `backing_music` is set. Only valid with `script` — sending it with `prompt` returns 400.",
      "maxLength": 1000,
      "type": "string"
    },
    "title": {
      "maxLength": 256,
      "type": "string"
    },
    "vocal_gender": {
      "description": "Force the gender of the generated vocals. Omit to let the model choose. A `voice_id` takes precedence — a named voice already has a gender — and any other value returns 400. Requires the advanced-controls grant on your plan; sending it without returns 403.",
      "enum": ["male", "female"],
      "type": "string"
    },
    "voice_id": {
      "description": "Optional voice ID to speak in. Choose from the preset voices listed in the Quickstart, or, if your plan includes voice cloning, one of your own voices. The voice must belong to your account and be \"ready\" — an unknown voice returns 404, one still processing returns 400. Signed in with Suno, it is instead one of your suno.com voices, from GET /v0/voices.",
      "type": "string"
    },
    "workspace_id": {
      "description": "A workspace to file the new clip in, from `GET /v0/workspaces`. Only for a suno.com user's clip: an API key or `test_mode` returns 400, and a workspace the user may not add to returns 403.",
      "type": "string"
    }
  },
  "type": "object"
}
```

### 28. `mcp__suno__voices-list`

**Description:**
```text
List suno.com voices

For a user signed in with Suno: lists the voices in their suno.com library, newest
first. Pass a voice's `id` as `voice_id` to audio-create, speech-create,
audio-covers-create or audio-extensions-create to sing in it. `collection` picks
the user's own voices (the default) or the ones they loved. Page with
`next_cursor`. Pass `query` to find a voice by name or id instead of paging. A name
is searched only within `collection`, so if `own` has no match, try `loved`. An
API-key account gets a 403.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "collection": {
      "default": "own",
      "enum": ["own", "loved"],
      "type": "string"
    },
    "cursor": {
      "description": "The `next_cursor` of the previous page.",
      "type": "string"
    },
    "limit": {
      "default": 20,
      "maximum": 100,
      "minimum": 1,
      "type": "integer"
    },
    "query": {
      "description": "Text the voice's name contains, searched within `collection`, or a voice's id, which finds the user's own voice or any public one they may sing in.",
      "maxLength": 200,
      "minLength": 1,
      "type": "string"
    }
  },
  "type": "object"
}
```

### 29. `mcp__suno__voices-start`

**Description:**
```text
Start creating a voice

Call this as soon as a user signed in with Suno wants a custom voice, before
asking for any audio. Never ask them for recordings or files.

Returns a suno.com `url` where the user creates and verifies the voice. Once
it's ready it appears in voices-list, and its `id` sings as `voice_id`.
An API-key account gets a 409 and creates
voices with the recording, verification and create endpoints instead.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {},
  "type": "object"
}
```

### 30. `mcp__suno__workspaces-create`

**Description:**
```text
Create a workspace

Creates a workspace in the signed-in suno.com user's library. The name and
description pass the same content check suno.com runs: disallowed text
returns 400, and 503 means the check could not run — retry later.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "description": {
      "maxLength": 2000,
      "type": "string"
    },
    "name": {
      "maxLength": 100,
      "minLength": 1,
      "type": "string"
    }
  },
  "required": ["name"],
  "type": "object"
}
```

### 31. `mcp__suno__workspaces-list`

**Description:**
```text
List workspaces

Lists the workspaces the signed-in suno.com user owns or was invited to, most
recent activity first. Pass `next_cursor` back as `cursor`, with the same
`query`, for the next page; it is absent on the last. Songs in no workspace are
not listed as one. Use `query` to find a workspace the user names.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "cursor": {
      "type": "string"
    },
    "query": {
      "description": "Text the workspace's name contains, ignoring case.",
      "maxLength": 200,
      "type": "string"
    }
  },
  "type": "object"
}
```

### 32. `mcp__suno__workspaces-update-clips`

**Description:**
```text
File songs in a workspace

Adds songs to a workspace and takes others out of it. A song is in at most one
workspace, so adding moves it out of the one it was in. A song the user may not
file or remove is left where it is and listed in `skipped`, so check it rather
than assuming every id moved. Workspace ids and playlist ids are different.
```

**Input schema:**
```json
{
  "additionalProperties": false,
  "properties": {
    "add": {
      "items": {
        "type": "string"
      },
      "maxItems": 50,
      "type": "array"
    },
    "id": {
      "description": "Workspace ID.",
      "type": "string"
    },
    "remove": {
      "items": {
        "type": "string"
      },
      "maxItems": 50,
      "type": "array"
    }
  },
  "required": ["id"],
  "type": "object"
}
```
