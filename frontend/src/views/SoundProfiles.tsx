import {useCallback, useEffect, useMemo, useState} from 'react'
import {AudioLines, CheckCircle2, CircleAlert, Loader2, Plus, RefreshCw, Sparkles, Trash2} from 'lucide-react'
import {
  ApplySoundProfile,
  BuildSoundProfile,
  DeleteSoundProfile,
  GetAIReadiness,
  GetSoundProfile,
  GetSunoImportMeasurements,
  ListSoundProfiles,
  MeasureSunoImport,
  SaveSoundProfileDraft,
} from '../../wailsjs/go/app/App'
import {app} from '../../wailsjs/go/models'
import {EmptyState} from '../components/EmptyState'
import {SelectField, TextAreaField, TextField} from '../components/Field'
import {Modal} from '../components/Modal'
import {StatusPill} from '../components/StatusPill'
import {useLibrary} from '../library/LibraryProvider'
import {useDataChanged} from '../lib/dataChanged'
import {toMessage} from '../lib/errors'
import {duration, when} from '../lib/format'
import {
  KIND_LABEL,
  MEASURE_LABEL,
  buildRequest,
  byKind,
  draftText,
  latestVersions,
  nextGroupKey,
  sameText,
  setupProblem,
  suggestSetup,
  toDraft,
  versionsOf,
  writingText,
  type DraftText,
  type SetupDraft,
} from '../lib/soundProfile'

/**
 * Sound profiles from imported Suno songs (soundprofile.go): the artist's base
 * technical sound, each album's departures from it, and the songs behind
 * every line. Three kinds of evidence stay apart on screen — measured from
 * the audio, read from Suno's prompts and lyrics, and the model's
 * interpretation — and nothing reaches the artist or albums until Apply.
 */

// ---------------------------------------------------------------------------
// Setup: which songs, which artist, which albums, and listening
// ---------------------------------------------------------------------------

export function SoundProfileSetup({
  imports,
  onBuilt,
  onCancel,
}: {
  imports: app.SunoImport[]
  onBuilt: (profileId: string) => void
  onCancel: () => void
}) {
  const {tree} = useLibrary()
  const [setup, setSetup] = useState<SetupDraft | null>(null)
  const [aiReady, setAIReady] = useState<{ready: boolean; why: string; name: string} | null>(null)
  const [measures, setMeasures] = useState<Record<string, app.ImportMeasurement>>({})
  const [measuring, setMeasuring] = useState('')
  const [building, setBuilding] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    GetAIReadiness()
      .then((r) => setAIReady({ready: r.ready, why: r.why, name: r.name}))
      .catch(() => setAIReady({ready: false, why: 'The AI could not be checked.', name: ''}))
    GetSunoImportMeasurements(imports.map((imp) => imp.id))
      .then((rows) => {
        const next: Record<string, app.ImportMeasurement> = {}
        for (const m of rows ?? []) next[m.importId] = m
        setMeasures(next)
      })
      .catch(() => {})
  }, [])
  // The suggestion waits for the library and the AI check, then is the
  // producer's to change: a later library update does not reset it.
  useEffect(() => {
    if (setup || aiReady === null) return
    setSetup(suggestSetup(imports, tree, aiReady.ready))
  }, [tree, aiReady])

  if (!setup) return <Loader2 size={15} className="animate-spin text-fg-muted" />
  const update = (patch: Partial<SetupDraft>) => setSetup({...setup, ...patch})
  const artist = tree.find((a) => a.id === setup.artistId)
  const problem = setupProblem(setup)
  const byId = new Map(imports.map((imp) => [imp.id, imp]))
  const measuredCount = setup.songs.filter((s) => measures[s.importId]?.state === 'measured').length

  const measureAll = async (force: boolean) => {
    setError('')
    for (const song of setup.songs) {
      if (!force && measures[song.importId]?.state === 'measured') continue
      setMeasuring(song.importId)
      try {
        const m = await MeasureSunoImport(song.importId, force)
        setMeasures((cur) => ({...cur, [song.importId]: m}))
      } catch (err) {
        setError(toMessage(err))
      }
    }
    setMeasuring('')
  }

  const build = async () => {
    setBuilding(true)
    setError('')
    try {
      const p = await BuildSoundProfile(buildRequest(setup))
      onBuilt(p.id)
    } catch (err) {
      setError(toMessage(err))
    } finally {
      setBuilding(false)
    }
  }

  const albumOptions = (artist?.albums ?? []).map((al) => ({value: al.id, label: al.name}))

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 className="text-lg font-semibold">Build a sound profile</h2>
          <p className="text-sm text-fg-muted">
            From {imports.length} imported {imports.length === 1 ? 'song' : 'songs'}: what they share becomes the
            artist's base, and each album keeps only what sets it apart. Nothing is written to the artist or albums
            until you apply it.
          </p>
        </div>
        <button className="sm-button sm-button-quiet" type="button" onClick={onCancel}>
          Cancel
        </button>
      </div>

      <section className="grid gap-3 sm:grid-cols-2">
        <SelectField
          label="Artist"
          value={setup.artistId}
          onChange={(artistId) =>
            update({
              artistId,
              // Albums of another artist cannot be this one's.
              groups: setup.groups.map((g) => (g.albumId ? {...g, albumId: ''} : g)),
            })
          }
          options={[{value: '', label: 'A new artist'}, ...tree.map((a) => ({value: a.id, label: a.name}))]}
        />
        {setup.artistId ? (
          <TextField label="Profile name" value={setup.name} onChange={(name) => update({name})} placeholder="Sound profile" />
        ) : (
          <TextField
            label="New artist's name"
            value={setup.artistName}
            onChange={(artistName) => update({artistName})}
            placeholder="Made when you apply the profile"
          />
        )}
      </section>

      <section className="space-y-2">
        <div className="flex items-center justify-between">
          <h3 className="text-sm font-medium">Albums</h3>
          <button
            type="button"
            className="sm-button sm-button-quiet"
            onClick={() => update({groups: [...setup.groups, {key: nextGroupKey(setup.groups), name: '', albumId: ''}]})}
          >
            <Plus size={15} /> Add an album
          </button>
        </div>
        {setup.groups.length === 0 && (
          <p className="text-xs text-fg-muted">
            No albums: every song informs the artist base only. Add an album to get its own style as the difference
            from the base.
          </p>
        )}
        {setup.groups.map((g, i) => (
          <div key={g.key} className="flex flex-wrap items-end gap-2" data-testid={'group-' + g.key}>
            {setup.artistId && (
              <div className="w-64">
                <SelectField
                  label={`Album ${i + 1}`}
                  value={g.albumId}
                  onChange={(albumId) => {
                    const name = albumOptions.find((o) => o.value === albumId)?.label ?? g.name
                    update({groups: setup.groups.map((x) => (x.key === g.key ? {...x, albumId, name} : x))})
                  }}
                  options={[{value: '', label: 'A new album'}, ...albumOptions]}
                />
              </div>
            )}
            {!g.albumId && (
              <div className="w-64">
                <TextField
                  label={setup.artistId ? 'New album name' : `Album ${i + 1} name`}
                  value={g.name}
                  onChange={(name) => update({groups: setup.groups.map((x) => (x.key === g.key ? {...x, name} : x))})}
                />
              </div>
            )}
            <button
              type="button"
              className="sm-button sm-button-quiet"
              aria-label={'Remove album ' + (i + 1)}
              onClick={() =>
                update({
                  groups: setup.groups.filter((x) => x.key !== g.key),
                  songs: setup.songs.map((s) => (s.group === g.key ? {...s, group: ''} : s)),
                })
              }
            >
              <Trash2 size={15} />
            </button>
          </div>
        ))}
      </section>

      <section className="space-y-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-sm font-medium">
            Songs · {measuredCount} of {setup.songs.length} measured
          </h3>
          <div className="flex gap-2">
            <button
              type="button"
              className="sm-button sm-button-quiet"
              disabled={!!measuring}
              onClick={() => void measureAll(false)}
            >
              {measuring ? <Loader2 size={15} className="animate-spin" /> : <AudioLines size={15} />}
              Measure audio
            </button>
            <button
              type="button"
              className="sm-button sm-button-quiet"
              disabled={!!measuring}
              onClick={() => void measureAll(true)}
              title="Measure every song again, even ones measured before"
            >
              <RefreshCw size={15} /> Measure again
            </button>
          </div>
        </div>
        <p className="text-xs text-fg-muted">
          Measuring reads each song's own audio file with ffmpeg here on this computer: tempo, key and mode, loudness,
          dynamics, brightness, stereo width. Songs imported without audio still count through their prompt and
          lyrics. Nothing is downloaded from Suno and no credits are spent.
        </p>
        <ul className="divide-y divide-edge rounded-md border border-edge">
          {setup.songs.map((song, i) => {
            const imp = byId.get(song.importId)
            const m = measures[song.importId]
            const pill = m ? MEASURE_LABEL[m.state] ?? MEASURE_LABEL.failed : null
            return (
              <li key={song.importId} className="flex flex-wrap items-center gap-3 px-3 py-2 text-sm">
                <span className="w-8 font-mono text-xs text-fg-muted">S{i + 1}</span>
                <div className="min-w-48 flex-1">
                  <div className="font-medium">{imp?.title || 'Untitled'}</div>
                  <div className="truncate text-xs text-fg-muted" title={imp?.style}>
                    {imp?.style || 'No style prompt'}
                  </div>
                  {m && <div className="text-xs text-fg-muted">{m.summary || m.note}</div>}
                </div>
                {measuring === song.importId ? (
                  <Loader2 size={15} className="animate-spin text-fg-muted" />
                ) : pill ? (
                  <StatusPill tone={pill.tone}>{pill.label}</StatusPill>
                ) : (
                  <StatusPill tone="muted">Not measured yet</StatusPill>
                )}
                <div className="w-56">
                  <SelectField
                    label={'Album for ' + (imp?.title || 'song')}
                    value={song.group}
                    onChange={(group) =>
                      update({songs: setup.songs.map((s) => (s.importId === song.importId ? {...s, group} : s))})
                    }
                    options={[
                      {value: '', label: 'Artist base only'},
                      ...setup.groups.map((g, gi) => ({value: g.key, label: g.name || `Album ${gi + 1}`})),
                    ]}
                  />
                </div>
                <button
                  type="button"
                  className="sm-button sm-button-quiet"
                  aria-label={'Leave out ' + (imp?.title || 'song')}
                  onClick={() => update({songs: setup.songs.filter((s) => s.importId !== song.importId)})}
                >
                  <Trash2 size={15} />
                </button>
              </li>
            )
          })}
        </ul>
      </section>

      <section className="space-y-2">
        <label className="flex items-start gap-2 text-sm">
          <input
            type="checkbox"
            className="mt-1"
            checked={setup.useModel}
            disabled={!aiReady?.ready}
            onChange={(e) => update({useModel: e.target.checked})}
          />
          <span>
            Ask {aiReady?.name || 'the AI'} to write the style text from this evidence
            <span className="block text-xs text-fg-muted">
              {aiReady?.ready
                ? 'Its reasoning is shown apart from the measurements, citing the songs it rests on.'
                : `${aiReady?.why ?? ''} The text will be written from the measurements and prompts alone.`}
            </span>
          </span>
        </label>
        {error && <p className="text-sm text-danger">{error}</p>}
        {problem && <p className="text-sm text-fg-muted">{problem}</p>}
        <button
          type="button"
          className="sm-button sm-button-primary"
          disabled={!!problem || building || !!measuring}
          onClick={() => void build()}
        >
          {building ? <Loader2 size={15} className="animate-spin" /> : <Sparkles size={15} />}
          {building ? 'Building the profile…' : 'Build the profile'}
        </button>
        {building && (
          <p className="text-xs text-fg-muted">
            Songs not measured yet are measured first; writing with a model can take a minute.
          </p>
        )}
      </section>
    </div>
  )
}

// ---------------------------------------------------------------------------
// The list
// ---------------------------------------------------------------------------

export function SoundProfileList({onOpen}: {onOpen: (id: string) => void}) {
  const [all, setAll] = useState<app.SoundProfileSummary[] | null>(null)
  const [error, setError] = useState('')
  const reload = useCallback(() => {
    ListSoundProfiles()
      .then((rows) => setAll(rows ?? []))
      .catch((err) => setError(toMessage(err)))
  }, [])
  useEffect(reload, [reload])
  useDataChanged(['sound_profiles'], reload)
  if (error) return <p className="text-sm text-danger">{error}</p>
  if (!all) return <Loader2 size={15} className="animate-spin text-fg-muted" />
  const latest = latestVersions(all)
  if (latest.length === 0) {
    return (
      <EmptyState
        icon={AudioLines}
        title="No sound profiles yet"
        body="Under Imported, tick the songs that make up an artist and choose Build sound profile."
      />
    )
  }
  return (
    <ul className="divide-y divide-edge rounded-md border border-edge">
      {latest.map((p) => (
        <li key={p.id}>
          <button type="button" className="w-full px-3 py-3 text-left hover:bg-surface" onClick={() => onOpen(p.id)}>
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <span className="font-medium">{p.name}</span>
              <StatusPill tone={p.status === 'applied' ? 'ok' : 'muted'}>
                {p.status === 'applied' ? 'Applied' : 'Draft'}
              </StatusPill>
              {p.version > 1 && <StatusPill tone="muted">{`Version ${p.version}`}</StatusPill>}
            </div>
            <p className="text-xs text-fg-muted">
              {p.artistName || 'No artist yet'} · {p.songs} songs, {p.measured} measured · {p.albums}{' '}
              {p.albums === 1 ? 'album' : 'albums'} · {p.source === 'model' ? 'written by the AI' : 'written from the evidence'} ·{' '}
              {when(p.createdAt)}
            </p>
          </button>
        </li>
      ))}
    </ul>
  )
}

// ---------------------------------------------------------------------------
// Review, edit, rerun, apply
// ---------------------------------------------------------------------------

export function SoundProfileReview({
  profileId,
  onOpen,
  onClose,
  onOpenArtist,
}: {
  profileId: string
  onOpen: (id: string) => void
  onClose: () => void
  onOpenArtist: (artistId: string) => void
}) {
  const [profile, setProfile] = useState<app.SoundProfile | null>(null)
  const [versions, setVersions] = useState<app.SoundProfileSummary[]>([])
  const [text, setText] = useState<DraftText | null>(null)
  const [name, setName] = useState('')
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  const [confirm, setConfirm] = useState<'apply' | 'rerun' | 'delete' | 'leave' | null>(null)
  const [refinement, setRefinement] = useState('')
  const [useModel, setUseModel] = useState(true)
  const [remeasure, setRemeasure] = useState(false)

  const load = useCallback(() => {
    GetSoundProfile(profileId)
      .then((p) => {
        setProfile(p)
        setText(draftText(p.draft))
        setName(p.name)
        setUseModel(p.useModel)
        return ListSoundProfiles().then((all) => setVersions(versionsOf(all ?? [], p.rootId)))
      })
      .catch((err) => setError(toMessage(err)))
  }, [profileId])
  useEffect(load, [load])

  const titles = useMemo(() => {
    const out: Record<string, string> = {}
    for (const s of profile?.songs ?? []) out[s.key] = s.title || 'Untitled'
    return out
  }, [profile])

  if (error && !profile) return <p className="text-sm text-danger">{error}</p>
  if (!profile || !text) return <Loader2 size={15} className="animate-spin text-fg-muted" />

  const saved = draftText(profile.draft)
  const dirty = !sameText(text, saved) || name.trim() !== profile.name
  const generated = writingText(profile.writing)

  const run = async (what: string, fn: () => Promise<void>) => {
    setBusy(what)
    setError('')
    try {
      await fn()
    } catch (err) {
      setError(toMessage(err))
    } finally {
      setBusy('')
    }
  }
  const save = () =>
    run('save', async () => {
      const p = await SaveSoundProfileDraft(profile.id, name, toDraft(text, profile))
      setProfile(p)
      setText(draftText(p.draft))
      setName(p.name)
    })

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-64 flex-1 space-y-1">
          <TextField label="Profile name" value={name} onChange={setName} />
          <div className="flex flex-wrap items-center gap-2 text-xs text-fg-muted">
            <StatusPill tone={profile.status === 'applied' ? 'ok' : 'muted'}>
              {profile.status === 'applied' ? 'Applied' : 'Draft — not applied'}
            </StatusPill>
            <span>
              For {profile.artistName || 'a new artist'} · {profile.songs.length} songs, {profile.base.measured} measured ·{' '}
              {profile.writing.source === 'model'
                ? `text written by ${profile.writing.service || 'the AI'}`
                : 'text written from the evidence, without a model'}
            </span>
          </div>
          {profile.refinement && <p className="text-xs text-fg-muted">Direction for this version: {profile.refinement}</p>}
        </div>
        <div className="flex flex-wrap gap-2">
          {versions.length > 1 && (
            <div className="w-44">
              <SelectField
                label="Version"
                value={profile.id}
                onChange={(id) => (dirty ? setError('Save or discard your edits before switching versions.') : onOpen(id))}
                options={versions.map((v) => ({
                  value: v.id,
                  label: `Version ${v.version}${v.status === 'applied' ? ' (applied)' : ''}`,
                }))}
              />
            </div>
          )}
          <button
            type="button"
            className="sm-button sm-button-quiet"
            onClick={() => (dirty ? setConfirm('leave') : onClose())}
          >
            Back to profiles
          </button>
        </div>
      </div>

      {profile.writing.fallback && <Notice tone="warn" text={profile.writing.fallback} />}
      {profile.fallbacks.length > 0 && (
        <div className="space-y-1 rounded-md border border-edge px-3 py-2 text-xs">
          <div className="font-medium">What could not be heard</div>
          <ul className="list-disc space-y-0.5 pl-4 text-fg-muted">
            {profile.fallbacks.map((f) => (
              <li key={f}>{f}</li>
            ))}
          </ul>
        </div>
      )}

      <StyleEditor
        label="Artist base technical style"
        hint="What every album under the artist inherits: what the chosen songs share."
        value={text.baseStyle}
        generated={generated.baseStyle}
        onChange={(baseStyle) => setText({...text, baseStyle})}
      />
      <Evidence
        title="Why — the artist base"
        items={[...profile.baseEvidence, ...profile.writing.baseNotes]}
        titles={titles}
      />

      {profile.albums.map((al) => {
        const notes = profile.writing.albums.find((w) => w.key === al.key)?.notes ?? []
        return (
          <section key={al.key} className="space-y-3 rounded-md border border-edge p-3" aria-label={'Album ' + al.name}>
            <StyleEditor
              label={`${al.name} — the album's own style`}
              hint={`Only how it differs from the artist base. From ${al.set.cites.map((c) => `${c} ${titles[c]}`).join(', ')}.`}
              value={text.albums[al.key] ?? ''}
              generated={generated.albums[al.key] ?? ''}
              onChange={(style) => setText({...text, albums: {...text.albums, [al.key]: style}})}
            />
            <Evidence title={`Why — ${al.name}`} items={[...al.evidence, ...notes]} titles={titles} empty="No measurable or prompt difference from the artist base." />
          </section>
        )
      })}

      <SongEvidence profile={profile} />

      {profile.applied && (
        <div className="space-y-1 rounded-md border border-edge px-3 py-2 text-xs">
          <div className="font-medium">
            Applied {when(profile.applied.at)} to{' '}
            <button type="button" className="hover:text-accent hover:underline" onClick={() => onOpenArtist(profile.applied!.artistId)}>
              {profile.applied.artistName}
            </button>
            {profile.applied.newArtist ? ' (a new artist)' : ''}
          </div>
          {profile.applied.previousBaseStyle && (
            <details>
              <summary className="cursor-pointer text-fg-muted">The base style it replaced</summary>
              <pre className="whitespace-pre-wrap font-mono">{profile.applied.previousBaseStyle}</pre>
            </details>
          )}
          {profile.applied.albums.map((al) => (
            <div key={al.key} className="text-fg-muted">
              {al.albumName}: {al.newAlbum ? 'a new album' : al.previousStyle ? 'replaced its earlier style' : 'had no style before'}
            </div>
          ))}
        </div>
      )}

      {error && <p className="text-sm text-danger">{error}</p>}
      <div className="sticky bottom-0 flex flex-wrap gap-2 border-t border-edge bg-bg py-3">
        <button type="button" className="sm-button sm-button-primary" disabled={!dirty || !!busy} onClick={() => void save()}>
          {busy === 'save' ? <Loader2 size={15} className="animate-spin" /> : null}
          {dirty ? 'Save edits' : 'Saved'}
        </button>
        {dirty && (
          <button
            type="button"
            className="sm-button sm-button-quiet"
            onClick={() => {
              setText(saved)
              setName(profile.name)
            }}
          >
            Discard edits
          </button>
        )}
        <button type="button" className="sm-button sm-button-quiet" disabled={!!busy || dirty} onClick={() => setConfirm('apply')}>
          <CheckCircle2 size={15} /> Apply to the artist and albums…
        </button>
        <button type="button" className="sm-button sm-button-quiet" disabled={!!busy || dirty} onClick={() => setConfirm('rerun')}>
          <RefreshCw size={15} /> Rerun or refine…
        </button>
        <button type="button" className="sm-button sm-button-quiet ml-auto" disabled={!!busy} onClick={() => setConfirm('delete')}>
          <Trash2 size={15} /> Delete this version
        </button>
      </div>
      {dirty && <p className="text-xs text-fg-muted">Save your edits before applying or rerunning.</p>}

      {confirm === 'apply' && (
        <Modal
          title="Apply this profile?"
          onClose={() => setConfirm(null)}
          footer={
            <>
              <button type="button" className="sm-button sm-button-quiet" onClick={() => setConfirm(null)}>
                Cancel
              </button>
              <button
                type="button"
                className="sm-button sm-button-primary"
                disabled={!!busy}
                onClick={() =>
                  void run('apply', async () => {
                    const p = await ApplySoundProfile(profile.id)
                    setProfile(p)
                    setConfirm(null)
                  })
                }
              >
                {busy === 'apply' ? <Loader2 size={15} className="animate-spin" /> : null}
                Apply
              </button>
            </>
          }
        >
          <div className="space-y-2 text-sm">
            <p>
              The base style is written to <strong>{profile.artistName || 'a new artist'}</strong>
              {profile.artistId ? '' : ' (made now, or the existing artist of that name)'}.
            </p>
            {profile.albums.filter((al) => (text.albums[al.key] ?? '').trim()).length > 0 && (
              <ul className="list-disc pl-5">
                {profile.albums
                  .filter((al) => (text.albums[al.key] ?? '').trim())
                  .map((al) => (
                    <li key={al.key}>
                      {al.name}: its technical style {al.albumId ? 'is replaced' : 'is set on a new album'}
                    </li>
                  ))}
              </ul>
            )}
            <p className="text-fg-muted">
              The styles it replaces are kept on this profile. Your imported songs, their Suno prompts and the tracks
              made from them are not changed.
            </p>
          </div>
        </Modal>
      )}

      {confirm === 'rerun' && (
        <Modal
          title="Rerun or refine"
          onClose={() => setConfirm(null)}
          footer={
            <>
              <button type="button" className="sm-button sm-button-quiet" onClick={() => setConfirm(null)}>
                Cancel
              </button>
              <button
                type="button"
                className="sm-button sm-button-primary"
                disabled={!!busy}
                onClick={() =>
                  void run('rerun', async () => {
                    const p = await BuildSoundProfile(
                      app.SoundProfileRequest.createFrom({
                        parentId: profile.id,
                        refinement,
                        useModel,
                        remeasure,
                        name: '',
                        artistId: '',
                        artistName: '',
                        songs: [],
                        groups: null,
                      }),
                    )
                    setConfirm(null)
                    setRefinement('')
                    onOpen(p.id)
                  })
                }
              >
                {busy === 'rerun' ? <Loader2 size={15} className="animate-spin" /> : <Sparkles size={15} />}
                Make version {Math.max(...versions.map((v) => v.version), profile.version) + 1}
              </button>
            </>
          }
        >
          <div className="space-y-3 text-sm">
            <p className="text-fg-muted">
              A new version is made from the same songs and albums. This version, your edits to it and the songs'
              Suno originals stay as they are.
            </p>
            <TextAreaField
              label="Direction for the new version (optional)"
              value={refinement}
              onChange={setRefinement}
              rows={3}
              placeholder="e.g. lean more on the vocal treatment; keep the base under eight lines"
            />
            <label className="flex items-center gap-2">
              <input type="checkbox" checked={useModel} onChange={(e) => setUseModel(e.target.checked)} />
              Ask the AI to write it (it sees this version as you left it)
            </label>
            {!useModel && refinement.trim() && (
              <p className="text-xs text-fg-muted">
                Without the AI the text is written from the evidence again, so the direction is kept as a note but
                cannot change the wording.
              </p>
            )}
            <label className="flex items-center gap-2">
              <input type="checkbox" checked={remeasure} onChange={(e) => setRemeasure(e.target.checked)} />
              Measure every song's audio again
            </label>
          </div>
        </Modal>
      )}

      {confirm === 'delete' && (
        <Modal
          title="Delete this version?"
          onClose={() => setConfirm(null)}
          footer={
            <>
              <button type="button" className="sm-button sm-button-quiet" onClick={() => setConfirm(null)}>
                Cancel
              </button>
              <button
                type="button"
                className="sm-button sm-button-primary"
                onClick={() =>
                  void run('delete', async () => {
                    await DeleteSoundProfile(profile.id)
                    setConfirm(null)
                    onClose()
                  })
                }
              >
                Delete
              </button>
            </>
          }
        >
          <p className="text-sm">
            Version {profile.version} is removed. Other versions, the imported songs, and any artist or album it was
            applied to stay as they are.
          </p>
        </Modal>
      )}

      {confirm === 'leave' && (
        <Modal
          title="Discard your edits?"
          onClose={() => setConfirm(null)}
          footer={
            <>
              <button type="button" className="sm-button sm-button-quiet" onClick={() => setConfirm(null)}>
                Keep editing
              </button>
              <button type="button" className="sm-button sm-button-primary" onClick={onClose}>
                Discard
              </button>
            </>
          }
        >
          <p className="text-sm">The edits to this profile's text have not been saved.</p>
        </Modal>
      )}
    </div>
  )
}

function Notice({tone, text}: {tone: 'warn' | 'ok'; text: string}) {
  return (
    <p className="flex items-start gap-2 rounded-md border border-edge px-3 py-2 text-xs">
      {tone === 'warn' ? <CircleAlert size={14} className="mt-0.5 shrink-0 text-warn" /> : <CheckCircle2 size={14} />}
      {text}
    </p>
  )
}

function StyleEditor({
  label,
  hint,
  value,
  generated,
  onChange,
}: {
  label: string
  hint: string
  value: string
  generated: string
  onChange: (v: string) => void
}) {
  return (
    <div className="space-y-1">
      <TextAreaField label={label} hint={hint} value={value} onChange={onChange} rows={7} mono />
      {value !== generated && (
        <div className="flex flex-wrap items-center gap-2 text-xs text-fg-muted">
          <span>Edited — the generated text is kept.</span>
          <button type="button" className="hover:text-accent hover:underline" onClick={() => onChange(generated)}>
            Reset to the generated text
          </button>
        </div>
      )}
    </div>
  )
}

function Cites({cites, titles}: {cites: string[]; titles: Record<string, string>}) {
  if (!cites || cites.length === 0) return null
  return (
    <span className="ml-1 inline-flex flex-wrap gap-1">
      {cites.map((c) => (
        <a
          key={c}
          href={'#song-' + c}
          title={titles[c]}
          className="rounded border border-edge px-1 font-mono text-[10px] text-fg-muted hover:text-accent"
        >
          {c}
        </a>
      ))}
    </span>
  )
}

function Evidence({
  title,
  items,
  titles,
  empty,
}: {
  title: string
  items: app.Observation[]
  titles: Record<string, string>
  empty?: string
}) {
  const groups = byKind(items ?? [])
  return (
    <details className="rounded-md border border-edge px-3 py-2 text-sm" open>
      <summary className="cursor-pointer text-xs font-medium">{title}</summary>
      {groups.length === 0 ? (
        <p className="mt-2 text-xs text-fg-muted">{empty ?? 'Nothing to show.'}</p>
      ) : (
        <div className="mt-2 space-y-2">
          {groups.map((g) => (
            <div key={g.kind} data-kind={g.kind}>
              <div className="text-xs font-medium text-fg-muted">{KIND_LABEL[g.kind]}</div>
              <ul className="list-disc space-y-0.5 pl-5 text-xs">
                {g.items.map((o, i) => (
                  <li key={i}>
                    {o.text}
                    <Cites cites={o.cites} titles={titles} />
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </div>
      )}
    </details>
  )
}

function SongEvidence({profile}: {profile: app.SoundProfile}) {
  const groupName = new Map(profile.groups.map((g) => [g.key, g.name]))
  return (
    <details className="rounded-md border border-edge px-3 py-2 text-sm">
      <summary className="cursor-pointer text-xs font-medium">The songs ({profile.songs.length})</summary>
      <ul className="mt-2 space-y-3">
        {profile.songs.map((s) => {
          const pill = MEASURE_LABEL[s.measurement.state] ?? MEASURE_LABEL.failed
          return (
            <li key={s.key} id={'song-' + s.key} className="space-y-1 text-xs">
              <div className="flex flex-wrap items-center gap-2 text-sm">
                <span className="font-mono text-xs text-fg-muted">{s.key}</span>
                <span className="font-medium">{s.title || 'Untitled'}</span>
                <span className="text-xs text-fg-muted">
                  {s.group ? groupName.get(s.group) : 'artist base only'} · {duration(s.seconds)}
                </span>
                <StatusPill tone={pill.tone}>{pill.label}</StatusPill>
              </div>
              {s.measurement.summary && <div>Measured: {s.measurement.summary}</div>}
              {s.measurement.note && <div className="text-fg-muted">{s.measurement.note}</div>}
              {s.observations.map((o, i) => (
                <div key={i}>{o.text}</div>
              ))}
              <div className="text-fg-muted">
                Suno's style prompt (kept as it came): <span className="font-mono">{s.style || '—'}</span>
              </div>
              {s.negativeStyle && <div className="text-fg-muted">Excluded: {s.negativeStyle}</div>}
            </li>
          )
        })}
      </ul>
    </details>
  )
}
