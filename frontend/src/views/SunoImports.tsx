import {useCallback, useEffect, useMemo, useRef, useState} from 'react'
import {AudioLines, CheckCircle2, CircleAlert, Download, ExternalLink, FolderInput, Loader2, Plus, RefreshCw} from 'lucide-react'
import {
  AssignSunoImport,
  BrowseSunoLibrary,
  CancelSunoImport,
  GetMCPServer,
  GetSunoAccount,
  ImportSunoSongs,
  ListSunoCollections,
  ListSunoImports,
  OpenURL,
  ResolveSunoSongMatch,
} from '../../wailsjs/go/app/App'
import {app} from '../../wailsjs/go/models'
import {EventsOn} from '../../wailsjs/runtime/runtime'
import {CopyButton} from '../components/CopyButton'
import {EmptyState} from '../components/EmptyState'
import {SelectField, TextField} from '../components/Field'
import {Modal} from '../components/Modal'
import {PageHeader} from '../components/PageHeader'
import {StatusPill} from '../components/StatusPill'
import {TabStrip} from '../components/TabStrip'
import {useLibrary} from '../library/LibraryProvider'
import {useDataChanged} from '../lib/dataChanged'
import {toMessage} from '../lib/errors'
import {duration, when} from '../lib/format'
import {
  addPage,
  countSongs,
  FILTERS,
  importable,
  importPlan,
  type LibraryFilter,
  markImported,
  resolved,
  selectNew,
  shownBy,
  songState,
  trackLabel,
} from '../lib/sunoLibrary'
import {Cover} from './ArtistDetails'
import {SoundProfileList, SoundProfileReview, SoundProfileSetup} from './SoundProfiles'
import {SunoOrganizer} from './SunoOrganizer'

/**
 * Songs already made in Suno, brought in (sunoimport.go).
 *
 * Two halves: the producer's Suno library, browsed through the app's own Suno
 * sign-in and imported by selection; and what has been imported, each with
 * Suno's own title, style and lyrics kept as they came, ready to be put on one
 * album or several. Reading the library costs nothing; the audio can cost a
 * download credit a song, which the import dialog asks about first.
 */
export function SunoImports({
  initialTab,
  onOpenAlbum,
  onOpenArtist,
}: {
  initialTab?: string
  onOpenAlbum: (albumId: string, artistId: string) => void
  onOpenArtist: (artistId: string) => void
}) {
  type Tab = 'library' | 'imported' | 'profiles'
  const [tab, setTab] = useState<Tab>(
    initialTab === 'imported' || initialTab === 'profiles' ? initialTab : 'library',
  )
  const [connected, setConnected] = useState<boolean | null>(null)
  // The songs being reviewed for assignment, and the Suno collection they
  // came from when that is known (it names the new album).
  const [organizing, setOrganizing] = useState<{ids: string[]; from?: string} | null>(null)
  // The songs a sound profile is being set up from, and the profile open.
  const [profiling, setProfiling] = useState<string[] | null>(null)
  const [profileId, setProfileId] = useState('')

  const reloadServer = useCallback(() => {
    GetMCPServer('suno')
      .then((server) => setConnected(server.state === 'connected'))
      .catch(() => setConnected(false))
  }, [])
  useEffect(reloadServer, [reloadServer])
  useDataChanged(['mcp_servers'], reloadServer)

  return (
    <div className="space-y-5">
      <PageHeader
        title="Suno imports"
        subtitle="Bring songs you already made in Suno into AIMusicMaker, with their exact style prompt, lyrics and where they came from."
      />
      {profiling ? (
        <ProfileSetupLoader
          ids={profiling}
          onCancel={() => setProfiling(null)}
          onBuilt={(id) => {
            setProfiling(null)
            setProfileId(id)
            setTab('profiles')
          }}
        />
      ) : profileId ? (
        <SoundProfileReview
          // Keyed so switching versions starts that version's draft afresh.
          key={profileId}
          profileId={profileId}
          onOpen={setProfileId}
          onClose={() => {
            setProfileId('')
            setTab('profiles')
          }}
          onOpenArtist={onOpenArtist}
        />
      ) : organizing ? (
        <OrganizerLoader
          ids={organizing.ids}
          from={organizing.from}
          onClose={() => {
            setOrganizing(null)
            setTab('imported')
          }}
          onOpenAlbum={onOpenAlbum}
          onOpenArtist={onOpenArtist}
        />
      ) : (
        <>
          <TabStrip
            tabs={[
              {id: 'library', label: 'Your Suno library'},
              {id: 'imported', label: 'Imported'},
              {id: 'profiles', label: 'Sound profiles'},
            ]}
            current={tab}
            onSelect={setTab}
          />
          {tab === 'library' ? (
            connected === false ? (
              <EmptyState
                icon={Download}
                title="Suno is not connected"
                body="Authorize Suno in Settings → MCP servers. Importing uses that same sign-in."
              />
            ) : connected === null ? null : (
              <LibraryBrowser
                onImported={() => setTab('imported')}
                onOrganize={(ids, from) => setOrganizing({ids, from})}
              />
            )
          ) : tab === 'imported' ? (
            <ImportedList
              onOpenAlbum={onOpenAlbum}
              onOrganize={(ids) => setOrganizing({ids})}
              onProfile={setProfiling}
              onBrowse={() => setTab('library')}
            />
          ) : (
            <SoundProfileList onOpen={setProfileId} />
          )}
        </>
      )}
    </div>
  )
}

/** Reads the chosen imports fresh for a sound profile's setup. */
function ProfileSetupLoader({
  ids,
  onCancel,
  onBuilt,
}: {
  ids: string[]
  onCancel: () => void
  onBuilt: (profileId: string) => void
}) {
  const [imports, setImports] = useState<app.SunoImport[] | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    ListSunoImports()
      .then((rows) => {
        const want = new Set(ids)
        setImports((rows ?? []).filter((imp) => want.has(imp.id)))
      })
      .catch((err) => setError(toMessage(err)))
  }, [])
  if (error) return <p className="text-sm text-danger">{error}</p>
  if (!imports) return <Loader2 size={15} className="animate-spin text-fg-muted" />
  return <SoundProfileSetup imports={imports} onBuilt={onBuilt} onCancel={onCancel} />
}

/** Reads the chosen imports fresh, so the review starts from what is stored. */
function OrganizerLoader({
  ids,
  from,
  onClose,
  onOpenAlbum,
  onOpenArtist,
}: {
  ids: string[]
  from?: string
  onClose: () => void
  onOpenAlbum: (albumId: string, artistId: string) => void
  onOpenArtist: (artistId: string) => void
}) {
  const [imports, setImports] = useState<app.SunoImport[] | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    ListSunoImports()
      .then((rows) => {
        const want = new Set(ids)
        setImports((rows ?? []).filter((imp) => want.has(imp.id)))
      })
      .catch((err) => setError(toMessage(err)))
    // Read once: a background write mid-review should not reset the draft.
  }, [])
  if (error) return <p className="text-sm text-danger">{error}</p>
  if (!imports) return <Loader2 size={15} className="animate-spin text-fg-muted" />
  return (
    <SunoOrganizer
      imports={imports}
      from={from}
      onClose={onClose}
      onOpenAlbum={onOpenAlbum}
      onOpenArtist={onOpenArtist}
    />
  )
}

// ---------------------------------------------------------------------------
// The Suno library
// ---------------------------------------------------------------------------

/**
 * How far the read of the Suno library got. The browser reads every page by
 * itself: one page used to stand for the whole library, so a first page of
 * songs already here read as "nothing left to import" when hundreds were.
 */
type LoadPhase = 'loading' | 'complete' | 'stopped' | 'error'

/** Suno's largest page, so a library of a thousand songs is ~20 reads. */
const PAGE_SIZE = 50
/** A runaway cursor stops here, reported as stopped, never as complete. */
const MAX_PAGES = 400

function LibraryBrowser({
  onImported,
  onOrganize,
}: {
  onImported: () => void
  onOrganize: (importIds: string[], from?: string) => void
}) {
  const [collections, setCollections] = useState<app.SunoCollections | null>(null)
  const [collectionsError, setCollectionsError] = useState('')
  const [source, setSource] = useState('')
  const [visibility, setVisibility] = useState('')
  const [text, setText] = useState('')
  const [query, setQuery] = useState('')
  const [songs, setSongs] = useState<app.SunoSong[]>([])
  const [cursor, setCursor] = useState('')
  const [phase, setPhase] = useState<LoadPhase>('loading')
  const [error, setError] = useState('')
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [importing, setImporting] = useState(false)
  // Starts on what is left to bring in: the producer comes here to import,
  // and the songs already here are what made the list hard to read.
  const [filter, setFilter] = useState<LibraryFilter>('not_imported')
  const [resolveError, setResolveError] = useState('')
  // Each read has its number; a Stop, a Refresh or a new search moves it on,
  // and the pages of the read before are dropped as they arrive.
  const run = useRef(0)

  useEffect(() => {
    ListSunoCollections()
      .then((c) => {
        setCollections(c)
        setCollectionsError('')
      })
      .catch((err) => {
        setCollections(null)
        setCollectionsError(toMessage(err))
      })
  }, [])

  const load = useCallback(
    async (from: string) => {
      const mine = ++run.current
      setPhase('loading')
      setError('')
      if (!from) {
        setSongs([])
        setCursor('')
      }
      let next = from
      try {
        for (let pages = 0; ; pages++) {
          if (pages >= MAX_PAGES) {
            setPhase('stopped')
            setError(`Stopped after ${MAX_PAGES} pages; Continue reads on from there.`)
            return
          }
          const page = await BrowseSunoLibrary(
            app.SunoBrowseQuery.createFrom({
              text: query,
              workspaceId: source.startsWith('ws:') ? source.slice(3) : '',
              playlistId: source.startsWith('pl:') ? source.slice(3) : '',
              visibility,
              liked: false,
              cursor: next,
              limit: PAGE_SIZE,
            }),
          )
          if (run.current !== mine) return
          setSongs((current) => addPage(current, page.songs ?? []))
          if (page.nextCursor && page.nextCursor === next) {
            throw new Error('Suno answered the same page twice, so reading stopped rather than repeat it.')
          }
          next = page.nextCursor ?? ''
          setCursor(next)
          if (!next) break
        }
        setPhase('complete')
      } catch (err) {
        if (run.current !== mine) return
        setError(toMessage(err))
        setPhase('error')
      }
    },
    [query, source, visibility],
  )
  useEffect(() => {
    setSelected(new Set())
    void load('')
    return () => {
      run.current++
    }
  }, [load])
  const stop = () => {
    run.current++
    setPhase('stopped')
  }

  const toggle = (id: string) =>
    setSelected((current) => {
      const next = new Set(current)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  const complete = phase === 'complete'
  const counts = useMemo(() => countSongs(songs), [songs])
  const shown = songs.filter((s) => shownBy(s, filter))
  // Selected, shown and not here already: nothing hidden by the filter, and
  // nothing in the library, is ever imported by the button.
  const {chosen, hidden, review} = importPlan(songs, selected, filter)
  const resolve = async (song: app.SunoSong, track: app.SunoMatchTrack, decision: 'link' | 'reject' | 'clear') => {
    setResolveError('')
    try {
      await ResolveSunoSongMatch(song.clipId, track.trackId, decision)
      setSongs((current) => current.map((s) => (s.clipId === song.clipId ? resolved(s, track, decision) : s)))
    } catch (err) {
      setResolveError(toMessage(err))
    }
  }
  // The collection being browsed, which is the nearest thing Suno has to an
  // album name for what is imported from it.
  const fromName = source.startsWith('ws:')
    ? collections?.workspaces.find((w) => 'ws:' + w.id === source)?.name
    : source.startsWith('pl:')
      ? collections?.playlists.find((p) => 'pl:' + p.id === source)?.name
      : undefined
  // A count of a read that did not finish is a floor, and says so.
  const count = (n: number) => (complete ? String(n) : `${n}+`)
  const where = query ? 'matching songs' : source ? 'songs in this collection' : 'songs in your Suno library'
  const noneShown = !complete
    ? `None of the ${songs.length} songs read so far — the rest are not read yet.`
    : filter === 'not_imported'
      ? `All ${songs.length} ${where} are in your library already.`
      : filter === 'new'
        ? counts.review
          ? `No song is plainly new; ${counts.review} need review.`
          : `All ${songs.length} ${where} are in your library already.`
        : filter === 'review'
          ? 'No song needs review.'
          : filter === 'unavailable'
            ? 'Suno has finished audio for every song.'
            : 'No song is in your library yet.'

  return (
    <div className="space-y-4">
      <div className="grid gap-3 md:grid-cols-[2fr_1.5fr_1fr]">
        <form
          onSubmit={(event) => {
            event.preventDefault()
            setQuery(text.trim())
          }}
        >
          <TextField
            label="Search titles and styles"
            value={text}
            onChange={setText}
            placeholder="Press Enter to search"
          />
        </form>
        <SelectField
          label="From"
          value={source}
          onChange={setSource}
          options={[
            {value: '', label: 'All my songs'},
            ...(collections?.workspaces ?? []).map((w) => ({
              value: 'ws:' + w.id,
              label: `Workspace: ${w.name} (${w.count})`,
            })),
            ...(collections?.playlists ?? []).map((p) => ({
              value: 'pl:' + p.id,
              label: `Playlist: ${p.name} (${p.count})`,
            })),
          ]}
        />
        <SelectField
          label="Visibility"
          value={visibility}
          onChange={setVisibility}
          disabled={source.startsWith('pl:')}
          options={[
            {value: '', label: 'Any'},
            {value: 'private', label: 'Private'},
            {value: 'public', label: 'Public'},
          ]}
        />
      </div>
      {collectionsError && (
        <p className="text-xs text-warn">
          Your Suno workspaces and playlists could not be listed ({collectionsError}). All your songs can still be
          browsed.
        </p>
      )}
      {source.startsWith('pl:') && query && (
        <p className="text-xs text-fg-muted">Suno searches a playlist&apos;s songs no further; the search is ignored here.</p>
      )}

      <LoadStatus
        phase={phase}
        loaded={songs.length}
        error={error}
        where={where}
        canContinue={!!cursor}
        onStop={stop}
        onContinue={() => void load(cursor)}
        onRetry={() => void load('')}
      />
      {songs.length > 0 && (
        <p className="text-xs text-fg-muted" aria-label="Library summary">
          {count(counts.new)} ready to import · {count(counts.review)} need review · {count(counts.in_library)} already
          in your library{counts.imported ? ` (${counts.imported} imported from Suno)` : ''} ·{' '}
          {count(counts.unavailable)} unavailable
        </p>
      )}

      <div className="flex flex-wrap items-center gap-2">
        <button
          className="sm-button sm-button-primary"
          type="button"
          disabled={chosen.length === 0}
          onClick={() => setImporting(true)}
        >
          <Download size={15} />
          {chosen.length === 0 ? 'Import' : `Import ${chosen.length} ${chosen.length === 1 ? 'song' : 'songs'}`}
        </button>
        <button
          className="sm-button sm-button-quiet"
          type="button"
          disabled={!shown.some((s) => songState(s) === 'new')}
          title="Selects the new songs shown. Songs that need review are left for you to check one by one."
          onClick={() => setSelected((current) => selectNew(songs, current, filter))}
        >
          Select all new
        </button>
        {selected.size > 0 && (
          <button className="sm-button sm-button-quiet" type="button" onClick={() => setSelected(new Set())}>
            Clear
          </button>
        )}
        <button className="sm-button sm-button-quiet" type="button" onClick={() => void load('')}>
          <RefreshCw size={14} />
          Refresh
        </button>
        <div className="ml-auto w-72">
          <SelectField
            label="Show"
            value={filter}
            onChange={(v) => setFilter(v as LibraryFilter)}
            options={FILTERS.map((f) => ({value: f.id, label: `${f.label} (${count(counts[f.id])})`}))}
          />
        </div>
      </div>
      {(hidden > 0 || review > 0) && songs.length > 0 && (
        <div className="space-y-1 text-xs text-fg-muted">
          {hidden > 0 && (
            <p>
              {hidden} selected {hidden === 1 ? 'song is' : 'songs are'} hidden by this filter and will not be
              imported. They stay selected; show them again to include them.
            </p>
          )}
          {review > 0 && (
            <p className="text-warn">
              {review} of the songs to import {review === 1 ? 'needs' : 'need'} review — a track here may already be{' '}
              {review === 1 ? 'it' : 'them'}.
            </p>
          )}
        </div>
      )}
      {resolveError && <p className="text-sm text-danger">{resolveError}</p>}

      {songs.length === 0 ? (
        complete && (
          <p className="text-sm text-fg-muted">
            {query
              ? `No songs in your Suno library match “${query}”.`
              : source
                ? 'This Suno collection has no songs.'
                : 'Your Suno library has no songs yet. Make some on suno.com, or plan an album here and make it with “Create via Suno MCP”.'}
          </p>
        )
      ) : shown.length === 0 ? (
        <p className="text-sm text-fg-muted">{noneShown}</p>
      ) : (
        <ul className="divide-y divide-edge rounded-md border border-edge">
          {shown.map((song) => (
            <LibrarySong
              key={song.clipId}
              song={song}
              selected={selected.has(song.clipId)}
              onToggle={() => toggle(song.clipId)}
              onResolve={(track, decision) => void resolve(song, track, decision)}
            />
          ))}
        </ul>
      )}

      {importing && (
        <ImportDialog
          songs={chosen}
          onClose={(changed) => {
            setImporting(false)
            // An import that ended in an error may still have brought some in.
            if (changed) void load('')
          }}
          onDone={(organize, items) => {
            setSelected(new Set())
            setImporting(false)
            // Marked from the report rather than by reading the whole library
            // again; Refresh reads it afresh.
            setSongs((current) => markImported(current, items))
            if (organize.length > 0) onOrganize(organize, fromName)
            else onImported()
          }}
        />
      )}
    </div>
  )
}

/** Where the read of the library stands, always in view: never a silent partial list. */
function LoadStatus({
  phase,
  loaded,
  error,
  where,
  canContinue,
  onStop,
  onContinue,
  onRetry,
}: {
  phase: LoadPhase
  loaded: number
  error: string
  where: string
  canContinue: boolean
  onStop: () => void
  onContinue: () => void
  onRetry: () => void
}) {
  if (phase === 'loading') {
    return (
      <div role="status" className="flex items-center gap-2 text-sm text-fg-muted">
        <Loader2 size={15} className="animate-spin" />
        <span>
          Reading {where}… {loaded} so far. The counts grow as each page comes in.
        </span>
        <button className="sm-button sm-button-quiet" type="button" onClick={onStop}>
          Stop reading
        </button>
      </div>
    )
  }
  if (phase === 'complete') {
    return (
      <p role="status" className="flex items-center gap-2 text-sm text-fg-muted">
        <CheckCircle2 size={15} className="text-ok" />
        All {loaded} {where} read.
      </p>
    )
  }
  const failed = phase === 'error'
  return (
    <div role="alert" className={'flex flex-wrap items-center gap-2 text-sm ' + (failed ? 'text-danger' : 'text-warn')}>
      <CircleAlert size={15} />
      <span>
        {failed
          ? loaded === 0
            ? `Your Suno library could not be read: ${error}`
            : `Suno stopped answering after ${loaded} songs: ${error} The list and counts below are incomplete.`
          : `Stopped after ${loaded} songs. The list and counts below are of those only.${error ? ' ' + error : ''}`}
      </span>
      {canContinue && loaded > 0 && (
        <button className="sm-button sm-button-quiet" type="button" onClick={onContinue}>
          {failed ? 'Try the rest again' : 'Continue reading'}
        </button>
      )}
      <button className="sm-button sm-button-quiet" type="button" onClick={onRetry}>
        Start over
      </button>
    </div>
  )
}

const SONG_STATE: Record<string, {label: string; tone: 'ok' | 'warn' | 'danger' | 'muted'}> = {
  in_library: {label: 'In library', tone: 'ok'},
  review: {label: 'Needs review', tone: 'warn'},
  new: {label: 'Ready to import', tone: 'muted'},
  unavailable: {label: 'Unavailable', tone: 'danger'},
}

/**
 * One song in the Suno browser, with where it stands: in the library (no
 * import offered — it would be a second copy), new, or needing the producer
 * to say whether a track here is it.
 */
function LibrarySong({
  song,
  selected,
  onToggle,
  onResolve,
}: {
  song: app.SunoSong
  selected: boolean
  onToggle: () => void
  onResolve: (track: app.SunoMatchTrack, decision: 'link' | 'reject' | 'clear') => void
}) {
  const state = songState(song)
  const lib = song.library
  const here = state === 'in_library'
  const pill = here && (lib?.imported || song.importId) ? {label: 'Imported', tone: 'ok' as const} : SONG_STATE[state]
  const canImport = importable(song)
  // Only a match the app guessed, or one the producer made, can be taken
  // back; an id the app recorded is not a guess.
  const guessed = here && (lib?.by === 'title_style' || lib?.by === 'title_take')
  const linked = here && lib?.by === 'linked'
  return (
    <li className="flex items-start gap-3 px-3 py-2">
      <input
        type="checkbox"
        className="mt-3"
        aria-label={'Select ' + song.title}
        title={
          here
            ? 'Already in your library — nothing to import'
            : !canImport
              ? 'Suno has no finished audio for this song'
              : undefined
        }
        disabled={!canImport}
        checked={selected && canImport}
        onChange={onToggle}
      />
      <Cover url={song.coverUrl} name={song.title} size={40} />
      <div className="min-w-0 flex-1 space-y-0.5">
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <span className="truncate font-medium">{song.title || 'Untitled'}</span>
          <StatusPill tone={pill.tone}>{pill.label}</StatusPill>
          {here && lib && !lib.hasAudio && <StatusPill tone="muted">Audio not downloaded</StatusPill>}
        </div>
        <p className="truncate text-xs text-fg-muted" title={song.style}>
          {song.style || 'No style prompt'}
        </p>
        {lib?.note && (
          <p
            className={
              'text-xs ' + (state === 'review' ? 'text-warn' : state === 'unavailable' ? 'text-danger' : 'text-fg-muted')
            }
          >
            {lib.note}
          </p>
        )}
        {(guessed || linked) && lib.tracks.length > 0 && (
          <div className="flex flex-wrap gap-2 pt-1">
            {lib.tracks.map((t) => (
              <button
                key={t.trackId}
                type="button"
                className="sm-button sm-button-quiet"
                onClick={() => onResolve(t, linked ? 'clear' : 'reject')}
              >
                {linked ? `Undo match to ${t.trackName}` : `Not ${t.trackName}`}
              </button>
            ))}
          </div>
        )}
        {state === 'review' && lib.candidates.length > 0 && (
          <ul className="space-y-1 pt-1">
            {lib.candidates.map((t) => (
              <li key={t.trackId} className="flex flex-wrap items-center gap-2 text-xs">
                <span className="min-w-0 truncate" title={trackLabel(t)}>
                  {trackLabel(t)}
                  {t.why.length > 0 ? ` · same ${t.why.join(', ')}` : ''}
                </span>
                <button
                  type="button"
                  className="sm-button sm-button-quiet"
                  aria-label={`${song.title} is ${trackLabel(t)}`}
                  onClick={() => onResolve(t, 'link')}
                >
                  It&apos;s this track
                </button>
                <button
                  type="button"
                  className="sm-button sm-button-quiet"
                  aria-label={`${song.title} is not ${trackLabel(t)}`}
                  onClick={() => onResolve(t, 'reject')}
                >
                  Not this one
                </button>
              </li>
            ))}
          </ul>
        )}
      </div>
      <div className="shrink-0 text-right text-xs text-fg-muted">
        <div>{duration(song.seconds)}</div>
        <div>{when(song.createdAt)}</div>
      </div>
      <button
        className="sm-button sm-button-quiet shrink-0"
        type="button"
        title="Open on suno.com"
        onClick={() => void OpenURL(song.songUrl || 'https://suno.com/song/' + song.clipId)}
      >
        <ExternalLink size={14} />
      </button>
    </li>
  )
}

const OUTCOME: Record<string, string> = {
  imported: 'Imported',
  already: 'Already imported',
  audio_added: 'Audio added',
  unavailable: 'Unavailable',
  failed: 'Failed',
  stopped: 'Stopped',
}

/**
 * What the import will do and what it may cost, read from Suno before
 * anything is spent. audio-download says to ask first, so the credits are an
 * explicit, counted approval here — never assumed.
 */
function ImportDialog({
  songs,
  onClose,
  onDone,
}: {
  songs: app.SunoSong[]
  /** changed: an import was started, so some songs may have come in. */
  onClose: (changed: boolean) => void
  /** With the import ids to review and assign now, or none for later, and every song's outcome. */
  onDone: (organize: string[], items: app.SunoImportItem[]) => void
}) {
  const [account, setAccount] = useState<app.SunoAccount | null>(null)
  const [audio, setAudio] = useState(false)
  const [spend, setSpend] = useState(false)
  const [running, setRunning] = useState(false)
  const [stopping, setStopping] = useState(false)
  const [progress, setProgress] = useState<Record<string, app.SunoImportItem>>({})
  const [report, setReport] = useState<app.SunoImportReport | null>(null)
  const [error, setError] = useState('')

  useEffect(() => {
    GetSunoAccount()
      .then(setAccount)
      .catch(() => setAccount(null))
  }, [])
  useEffect(
    () =>
      EventsOn('sunoimport:progress', (item: app.SunoImportItem) =>
        setProgress((current) => ({...current, [item.clipId]: item})),
      ),
    [],
  )

  const needAudio = songs.length
  const remaining = account?.reported ? account.downloadCreditsRemaining : 0
  const maxCredits = Math.min(needAudio, remaining)
  // Every song that is here now, new or from before: those are the ones to
  // organize. A song that failed or was stopped is not.
  const ready = (report?.items ?? []).filter(
    (it) => it.importId && ['imported', 'already', 'audio_added'].includes(it.outcome),
  )

  const start = async () => {
    setRunning(true)
    setError('')
    setProgress({})
    try {
      setReport(
        await ImportSunoSongs(
          songs.map((s) => s.clipId),
          app.SunoImportOptions.createFrom({
            audio,
            spendDownloadCredits: audio && spend && maxCredits > 0,
            maxDownloadCredits: audio && spend ? maxCredits : 0,
            albumId: '',
          }),
        ),
      )
    } catch (err) {
      setError(toMessage(err))
    } finally {
      setRunning(false)
      setStopping(false)
    }
  }

  return (
    <Modal
      title={`Import ${songs.length} ${songs.length === 1 ? 'song' : 'songs'} from Suno`}
      onClose={running ? () => {} : report ? () => onDone([], report.items) : () => onClose(!!error)}
      footer={
        <div className="flex justify-end gap-2">
          {report ? (
            <>
              <button className="sm-button sm-button-quiet" type="button" onClick={() => onDone([], report.items)}>
                Organize later
              </button>
              <button
                className="sm-button sm-button-primary"
                type="button"
                disabled={ready.length === 0}
                onClick={() => onDone(
                  ready.map((it) => it.importId),
                  report.items,
                )}
              >
                Review and assign {ready.length} {ready.length === 1 ? 'song' : 'songs'}
              </button>
            </>
          ) : running ? (
            <button
              className="sm-button sm-button-quiet"
              type="button"
              disabled={stopping}
              onClick={() => {
                setStopping(true)
                void CancelSunoImport()
              }}
            >
              {stopping ? 'Stopping…' : 'Stop'}
            </button>
          ) : (
            <>
              <button className="sm-button sm-button-quiet" type="button" onClick={() => onClose(!!error)}>
                Cancel
              </button>
              <button className="sm-button sm-button-primary" type="button" onClick={() => void start()}>
                <Download size={15} />
                Import
              </button>
            </>
          )}
        </div>
      }
    >
      <div className="space-y-4">
        <p className="text-sm">
          Each song comes in with Suno&apos;s title, exact style prompt, lyrics, cover, song id and
          link, marked as imported from Suno. Reading them costs nothing. A song imported before is
          not imported twice. Afterwards you choose which artists and albums they go on.
        </p>

        <label className="flex items-start gap-2 text-sm">
          <input
            type="checkbox"
            className="mt-0.5"
            disabled={running || !!report}
            checked={audio}
            onChange={(event) => setAudio(event.target.checked)}
          />
          <span>
            Bring the audio too
            <span className="block text-xs text-fg-muted">
              Suno hands a song&apos;s file over through its download, which on your account costs a
              download credit per song. A file Suno gives for free is always taken. Left without
              credits, the songs come in with everything but the audio, and playing one through on
              suno.com with the extension recording fills it in for nothing.
            </span>
          </span>
        </label>
        {audio && (
          <label className="ml-6 flex items-start gap-2 text-sm">
            <input
              type="checkbox"
              className="mt-0.5"
              disabled={running || !!report || maxCredits === 0}
              checked={spend}
              onChange={(event) => setSpend(event.target.checked)}
            />
            <span>
              Spend up to {maxCredits} download {maxCredits === 1 ? 'credit' : 'credits'}
              <span className="block text-xs text-fg-muted">
                {account?.reported
                  ? `${remaining} download credits left on ${account.plan || 'your plan'}.`
                  : 'Suno did not report the download credits left.'}
                {account?.reported && remaining < needAudio
                  ? ` Fewer than the ${needAudio} songs chosen: the rest come in without audio.`
                  : ''}
              </span>
            </span>
          </label>
        )}

        {(running || report) && (
          <ul className="max-h-64 divide-y divide-edge overflow-auto rounded-md border border-edge">
            {songs.map((song) => {
              const item = report?.items.find((it) => it.clipId === song.clipId) ?? progress[song.clipId]
              const good = item && ['imported', 'already', 'audio_added'].includes(item.outcome)
              const quiet = item?.outcome === 'stopped'
              return (
                <li key={song.clipId} className="space-y-0.5 px-3 py-2 text-sm">
                  <div className="flex items-center gap-2">
                    {!item ? (
                      <Loader2 size={14} className="shrink-0 animate-spin text-accent" />
                    ) : good ? (
                      <CheckCircle2 size={14} className="shrink-0 text-ok" />
                    ) : quiet ? (
                      <span className="size-3.5 shrink-0" />
                    ) : (
                      <CircleAlert size={14} className="shrink-0 text-danger" />
                    )}
                    <span className="min-w-0 flex-1 truncate">{song.title || song.clipId}</span>
                    <span className="shrink-0 text-xs text-fg-muted">
                      {item ? (OUTCOME[item.outcome] ?? item.outcome) : stopping ? 'Stopping…' : 'Reading…'}
                    </span>
                  </div>
                  {item?.message && item.outcome !== 'imported' && (
                    <p className={'pl-5 text-xs ' + (good || quiet ? 'text-fg-muted' : 'text-danger')}>
                      {item.message}
                    </p>
                  )}
                  {item?.outcome === 'imported' && item.message !== 'Imported.' && (
                    <p className="pl-5 text-xs text-fg-muted">{item.message}</p>
                  )}
                </li>
              )
            })}
          </ul>
        )}
        {report && (
          <p className="text-xs text-fg-muted">
            {report.imported} imported · {report.already} already here
            {report.audioAdded ? ` · ${report.audioAdded} got their audio` : ''}
            {report.unavailable ? ` · ${report.unavailable} unavailable` : ''}
            {report.failed ? ` · ${report.failed} failed` : ''}
            {report.stopped ? ` · ${report.stopped} stopped before import` : ''}
            {audio ? ` · ${report.creditsSpent} download credits spent` : ''}
          </p>
        )}
        {report && ready.length === 0 && (
          <p className="text-sm">
            No song came in, so there is nothing to assign. Fix what is shown above and import again.
          </p>
        )}
        {error && <p className="text-sm text-danger">{error}</p>}
      </div>
    </Modal>
  )
}

// ---------------------------------------------------------------------------
// What has been imported
// ---------------------------------------------------------------------------

const AUDIO: Record<string, {label: string; tone: 'ok' | 'warn' | 'danger' | 'muted'}> = {
  filed: {label: 'Audio here', tone: 'ok'},
  needs_credit: {label: 'Audio needs a credit', tone: 'warn'},
  failed: {label: 'Audio failed', tone: 'danger'},
  none: {label: 'No audio', tone: 'muted'},
}

function ImportedList({
  onOpenAlbum,
  onOrganize,
  onProfile,
  onBrowse,
}: {
  onOpenAlbum: (albumId: string, artistId: string) => void
  onOrganize: (importIds: string[]) => void
  onProfile: (importIds: string[]) => void
  onBrowse: () => void
}) {
  const [imports, setImports] = useState<app.SunoImport[] | null>(null)
  const [error, setError] = useState('')
  const [open, setOpen] = useState('')
  const [show, setShow] = useState<'unassigned' | 'all'>('all')
  const [selected, setSelected] = useState<Set<string>>(new Set())

  const reload = useCallback(() => {
    ListSunoImports()
      .then((rows) => setImports(rows ?? []))
      .catch((err) => setError(toMessage(err)))
  }, [])
  useEffect(reload, [reload])
  useDataChanged(['suno_imports', 'tracks', 'albums'], reload)

  const unassigned = useMemo(() => (imports ?? []).filter((imp) => imp.tracks.length === 0), [imports])
  const shown = show === 'unassigned' ? unassigned : (imports ?? [])
  // A selection only ever names songs that are still listed.
  const chosen = shown.filter((imp) => selected.has(imp.id)).map((imp) => imp.id)

  if (error) return <p className="text-sm text-danger">{error}</p>
  if (!imports) return <Loader2 size={15} className="animate-spin text-fg-muted" />
  if (imports.length === 0) {
    return (
      <EmptyState
        icon={Download}
        title="Nothing imported yet"
        body="Choose songs under Your Suno library and import them. Reading your Suno library costs nothing. Songs made here with Create via Suno MCP are on their tracks already and are not listed here."
        action={
          <button className="sm-button sm-button-primary" type="button" onClick={onBrowse}>
            Browse your Suno library
          </button>
        }
      />
    )
  }
  const toggle = (id: string) =>
    setSelected((current) => {
      const next = new Set(current)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  return (
    <div className="space-y-3">
      <ImportedScope onBrowse={onBrowse} />
      <div className="flex flex-wrap items-center gap-2">
        <button
          className="sm-button sm-button-primary"
          type="button"
          disabled={chosen.length === 0}
          onClick={() => onOrganize(chosen)}
        >
          <FolderInput size={15} />
          {chosen.length === 0
            ? 'Review and assign'
            : `Review and assign ${chosen.length} ${chosen.length === 1 ? 'song' : 'songs'}`}
        </button>
        <button
          className="sm-button sm-button-quiet"
          type="button"
          disabled={chosen.length === 0}
          title="Derive the artist's base sound and each album's style from the chosen songs"
          onClick={() => onProfile(chosen)}
        >
          <AudioLines size={15} />
          {chosen.length === 0 ? 'Build sound profile' : `Build sound profile from ${chosen.length}`}
        </button>
        <button
          className="sm-button sm-button-quiet"
          type="button"
          disabled={unassigned.length === 0}
          onClick={() => setSelected(new Set(unassigned.map((imp) => imp.id)))}
        >
          Select all not on an album ({unassigned.length})
        </button>
        {selected.size > 0 && (
          <button className="sm-button sm-button-quiet" type="button" onClick={() => setSelected(new Set())}>
            Clear
          </button>
        )}
        <div className="ml-auto w-56">
          <SelectField
            label="Show"
            value={show}
            onChange={(v) => setShow(v as 'unassigned' | 'all')}
            options={[
              {value: 'all', label: `All imported (${imports.length})`},
              {value: 'unassigned', label: `Not on an album yet (${unassigned.length})`},
            ]}
          />
        </div>
      </div>
      {shown.length === 0 ? (
        <p className="text-sm text-fg-muted">Every imported song is on an album.</p>
      ) : (
        <ul className="divide-y divide-edge rounded-md border border-edge">
          {shown.map((imp) => (
            <ImportedRow
              key={imp.id}
              imp={imp}
              open={open === imp.id}
              selected={selected.has(imp.id)}
              onSelect={() => toggle(imp.id)}
              onToggle={() => setOpen(open === imp.id ? '' : imp.id)}
              onOpenAlbum={onOpenAlbum}
            />
          ))}
        </ul>
      )}
    </div>
  )
}

/**
 * What this list is and is not. Songs made here with "Create via Suno MCP", or
 * filed by the extension's recording, are on their tracks already; they are
 * not imports, so a short list here is not a short Suno library.
 */
function ImportedScope({onBrowse}: {onBrowse: () => void}) {
  return (
    <p className="text-xs text-fg-muted">
      Songs brought in from Suno with Import. Songs made here, or recorded off Suno onto a track, are already on their
      tracks and are not listed here.{' '}
      <button type="button" className="text-accent hover:underline" onClick={onBrowse}>
        See every song in your Suno library
      </button>
    </p>
  )
}

function ImportedRow({
  imp,
  open,
  selected,
  onSelect,
  onToggle,
  onOpenAlbum,
}: {
  imp: app.SunoImport
  open: boolean
  selected: boolean
  onSelect: () => void
  onToggle: () => void
  onOpenAlbum: (albumId: string, artistId: string) => void
}) {
  const {tree} = useLibrary()
  const [albumId, setAlbumId] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const audio = AUDIO[imp.audioState] ?? AUDIO.none
  const on = new Set(imp.tracks.map((t) => t.albumId))
  const albums = tree.flatMap((artist) =>
    artist.albums
      .filter((album) => !on.has(album.id))
      .map((album) => ({value: album.id, label: `${artist.name} — ${album.name}`})),
  )

  return (
    <li className="space-y-3 px-3 py-3">
      <div className="flex items-start gap-3">
        <input
          type="checkbox"
          className="mt-4"
          aria-label={'Select ' + (imp.title || imp.clipId)}
          checked={selected}
          onChange={onSelect}
        />
        <Cover url={imp.artworkUrl || imp.coverUrl} name={imp.title} size={48} />
        <button type="button" className="min-w-0 flex-1 text-left" onClick={onToggle} aria-expanded={open}>
          <div className="flex flex-wrap items-center gap-2 text-sm">
            <span className="font-medium">{imp.title || 'Untitled'}</span>
            <StatusPill tone="muted">Imported from Suno</StatusPill>
            <StatusPill tone={audio.tone}>{audio.label}</StatusPill>
          </div>
          <p className="truncate text-xs text-fg-muted" title={imp.style}>
            {imp.style || 'No style prompt'}
          </p>
          <p className="text-xs text-fg-muted">
            {imp.tracks.length === 0
              ? 'Not on an album yet'
              : `On ${imp.tracks.length} ${imp.tracks.length === 1 ? 'album' : 'albums'}`}
            {' · '}made {when(imp.sourceCreatedAt)} · imported {when(imp.importedAt)}
          </p>
        </button>
        <div className="shrink-0 text-xs text-fg-muted">{duration(imp.seconds)}</div>
      </div>

      {open && (
        <div className="space-y-3 pl-[84px]">
          {imp.tracks.length > 0 && (
            <div className="flex flex-wrap gap-2">
              {imp.tracks.map((t) => (
                <button
                  key={t.trackId}
                  type="button"
                  className="sm-button sm-button-quiet"
                  onClick={() => onOpenAlbum(t.albumId, t.artistId)}
                >
                  {t.artistName} — {t.albumName}
                </button>
              ))}
            </div>
          )}
          <div className="flex flex-wrap items-end gap-2">
            <div className="min-w-64 flex-1">
              <SelectField
                label="Put it on an album"
                value={albumId}
                onChange={setAlbumId}
                options={[{value: '', label: albums.length ? 'Choose an album' : 'No other albums'}, ...albums]}
              />
            </div>
            <button
              className="sm-button sm-button-primary"
              type="button"
              disabled={!albumId || busy}
              onClick={async () => {
                setBusy(true)
                setError('')
                try {
                  await AssignSunoImport(imp.id, albumId)
                  setAlbumId('')
                } catch (err) {
                  setError(toMessage(err))
                } finally {
                  setBusy(false)
                }
              }}
            >
              {busy ? <Loader2 size={15} className="animate-spin" /> : <Plus size={15} />}
              Add as a track
            </button>
          </div>
          {error && <p className="text-sm text-danger">{error}</p>}
          {imp.audioNote && <p className="text-xs text-fg-muted">{imp.audioNote}</p>}

          <Original label="Style prompt (as Suno has it)" text={imp.style} />
          {imp.negativeStyle && <Original label="Exclude styles" text={imp.negativeStyle} />}
          <Original label="Lyrics" text={imp.lyrics} empty="No lyrics — Suno has none for this song." />

          <dl className="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-1 text-xs">
            <dt className="text-fg-muted">Suno song</dt>
            <dd>
              <button type="button" className="hover:text-accent hover:underline" onClick={() => void OpenURL(imp.songUrl)}>
                {imp.songUrl}
              </button>
            </dd>
            <dt className="text-fg-muted">Song id</dt>
            <dd className="font-mono">{imp.clipId}</dd>
            <dt className="text-fg-muted">Made</dt>
            <dd>
              {imp.sourceCreatedAt}
              {imp.model ? ` · ${imp.model}` : ''}
              {imp.kind ? ` · ${imp.kind}` : ''}
              {imp.handle ? ` · @${imp.handle}` : ''}
              {imp.visibility ? ` · ${imp.visibility}` : ''}
            </dd>
            {imp.madeFrom.length > 0 && (
              <>
                <dt className="text-fg-muted">Made from</dt>
                <dd className="font-mono">{imp.madeFrom.join(', ')}</dd>
              </>
            )}
            {imp.audioPath && (
              <>
                <dt className="text-fg-muted">Audio</dt>
                <dd className="break-all">{imp.audioPath}</dd>
              </>
            )}
          </dl>
        </div>
      )}
    </li>
  )
}

function Original({label, text, empty}: {label: string; text: string; empty?: string}) {
  return (
    <div className="space-y-1">
      <div className="flex items-center gap-2">
        <span className="text-xs font-medium text-fg-muted">{label}</span>
        {text && <CopyButton text={text} label={'Copy ' + label.toLowerCase()} />}
      </div>
      {text ? (
        <pre className="max-h-48 overflow-auto whitespace-pre-wrap rounded-md border border-edge bg-surface px-3 py-2 font-mono text-xs">
          {text}
        </pre>
      ) : (
        <p className="text-xs text-fg-muted">{empty ?? 'None.'}</p>
      )}
    </div>
  )
}
