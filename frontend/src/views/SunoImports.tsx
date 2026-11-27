import {useCallback, useEffect, useMemo, useState} from 'react'
import {CheckCircle2, CircleAlert, Download, ExternalLink, Loader2, Plus, RefreshCw} from 'lucide-react'
import {
  AssignSunoImport,
  BrowseSunoLibrary,
  GetMCPServer,
  GetSunoAccount,
  ImportSunoSongs,
  ListSunoCollections,
  ListSunoImports,
  OpenURL,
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
import {Cover} from './ArtistDetails'

/**
 * Songs already made in Suno, brought in (sunoimport.go).
 *
 * Two halves: the producer's Suno library, browsed through the app's own Suno
 * sign-in and imported by selection; and what has been imported, each with
 * Suno's own title, style and lyrics kept as they came, ready to be put on one
 * album or several. Reading the library costs nothing; the audio can cost a
 * download credit a song, which the import dialog asks about first.
 */
export function SunoImports({onOpenAlbum}: {onOpenAlbum: (albumId: string, artistId: string) => void}) {
  const [tab, setTab] = useState<'library' | 'imported'>('library')
  const [connected, setConnected] = useState<boolean | null>(null)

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
      <TabStrip
        tabs={[
          {id: 'library', label: 'Your Suno library'},
          {id: 'imported', label: 'Imported'},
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
          <LibraryBrowser onImported={() => setTab('imported')} />
        )
      ) : (
        <ImportedList onOpenAlbum={onOpenAlbum} />
      )}
    </div>
  )
}

// ---------------------------------------------------------------------------
// The Suno library
// ---------------------------------------------------------------------------

function LibraryBrowser({onImported}: {onImported: () => void}) {
  const [collections, setCollections] = useState<app.SunoCollections | null>(null)
  const [source, setSource] = useState('')
  const [visibility, setVisibility] = useState('')
  const [text, setText] = useState('')
  const [query, setQuery] = useState('')
  const [songs, setSongs] = useState<app.SunoSong[]>([])
  const [cursor, setCursor] = useState('')
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [importing, setImporting] = useState(false)

  useEffect(() => {
    ListSunoCollections()
      .then(setCollections)
      .catch(() => setCollections(null))
  }, [])

  const load = useCallback(
    (from: string) => {
      setLoading(true)
      setError('')
      BrowseSunoLibrary(
        app.SunoBrowseQuery.createFrom({
          text: query,
          workspaceId: source.startsWith('ws:') ? source.slice(3) : '',
          playlistId: source.startsWith('pl:') ? source.slice(3) : '',
          visibility,
          liked: false,
          cursor: from,
          limit: 24,
        }),
      )
        .then((page) => {
          setSongs((current) => (from ? [...current, ...page.songs] : page.songs))
          setCursor(page.nextCursor)
        })
        .catch((err) => setError(toMessage(err)))
        .finally(() => setLoading(false))
    },
    [query, source, visibility],
  )
  useEffect(() => {
    setSelected(new Set())
    load('')
  }, [load])

  const toggle = (id: string) =>
    setSelected((current) => {
      const next = new Set(current)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  const chosen = songs.filter((s) => selected.has(s.clipId))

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
      {source.startsWith('pl:') && query && (
        <p className="text-xs text-fg-muted">Suno searches a playlist&apos;s songs no further; the search is ignored here.</p>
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
          disabled={songs.length === 0}
          onClick={() =>
            setSelected(new Set(songs.filter((s) => !s.importId).map((s) => s.clipId)))
          }
        >
          Select all not imported
        </button>
        {selected.size > 0 && (
          <button className="sm-button sm-button-quiet" type="button" onClick={() => setSelected(new Set())}>
            Clear
          </button>
        )}
        <button className="sm-button sm-button-quiet" type="button" onClick={() => load('')}>
          <RefreshCw size={14} />
          Refresh
        </button>
      </div>

      {error && <p className="text-sm text-danger">{error}</p>}
      {songs.length === 0 && !loading && !error ? (
        <p className="text-sm text-fg-muted">No songs here.</p>
      ) : (
        <ul className="divide-y divide-edge rounded-md border border-edge">
          {songs.map((song) => (
            <li key={song.clipId} className="flex items-start gap-3 px-3 py-2">
              <input
                type="checkbox"
                className="mt-3"
                aria-label={'Select ' + song.title}
                checked={selected.has(song.clipId)}
                onChange={() => toggle(song.clipId)}
              />
              <Cover url={song.coverUrl} name={song.title} size={40} />
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2 text-sm">
                  <span className="truncate font-medium">{song.title || 'Untitled'}</span>
                  {song.importId && <StatusPill tone="ok">Imported</StatusPill>}
                </div>
                <p className="truncate text-xs text-fg-muted" title={song.style}>
                  {song.style || 'No style prompt'}
                </p>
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
          ))}
        </ul>
      )}
      <div className="flex items-center gap-2">
        {loading && <Loader2 size={15} className="animate-spin text-fg-muted" />}
        {cursor && !loading && (
          <button className="sm-button sm-button-quiet" type="button" onClick={() => load(cursor)}>
            Load more
          </button>
        )}
      </div>

      {importing && (
        <ImportDialog
          songs={chosen}
          onClose={() => setImporting(false)}
          onDone={() => {
            setSelected(new Set())
            setImporting(false)
            // Once, at the end, for the "imported" marks — not on every song's
            // write, which would re-read Suno mid-import.
            load('')
            onImported()
          }}
        />
      )}
    </div>
  )
}

const OUTCOME: Record<string, string> = {
  imported: 'Imported',
  already: 'Already imported',
  audio_added: 'Audio added',
  unavailable: 'Unavailable',
  failed: 'Failed',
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
  onClose: () => void
  onDone: () => void
}) {
  const {tree} = useLibrary()
  const [account, setAccount] = useState<app.SunoAccount | null>(null)
  const [audio, setAudio] = useState(false)
  const [spend, setSpend] = useState(false)
  const [albumId, setAlbumId] = useState('')
  const [running, setRunning] = useState(false)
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
  const albums = useMemo(
    () =>
      tree.flatMap((artist) =>
        artist.albums.map((album) => ({value: album.id, label: `${artist.name} — ${album.name}`})),
      ),
    [tree],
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
            albumId,
          }),
        ),
      )
    } catch (err) {
      setError(toMessage(err))
    } finally {
      setRunning(false)
    }
  }

  return (
    <Modal
      title={`Import ${songs.length} ${songs.length === 1 ? 'song' : 'songs'} from Suno`}
      onClose={running ? () => {} : onClose}
      footer={
        <div className="flex justify-end gap-2">
          {report ? (
            <button className="sm-button sm-button-primary" type="button" onClick={onDone}>
              See imported songs
            </button>
          ) : (
            <>
              <button className="sm-button sm-button-quiet" type="button" disabled={running} onClick={onClose}>
                Cancel
              </button>
              <button className="sm-button sm-button-primary" type="button" disabled={running} onClick={() => void start()}>
                {running ? <Loader2 size={15} className="animate-spin" /> : <Download size={15} />}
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
          not imported twice.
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

        <SelectField
          label="Also put them on an album (optional)"
          value={albumId}
          onChange={setAlbumId}
          disabled={running || !!report}
          hint="Each becomes a track there. You can put them on more albums later from Imported."
          options={[{value: '', label: 'Not yet'}, ...albums]}
        />

        {(running || report) && (
          <ul className="max-h-64 divide-y divide-edge overflow-auto rounded-md border border-edge">
            {songs.map((song) => {
              const item = report?.items.find((it) => it.clipId === song.clipId) ?? progress[song.clipId]
              const good = item && ['imported', 'already', 'audio_added'].includes(item.outcome)
              return (
                <li key={song.clipId} className="space-y-0.5 px-3 py-2 text-sm">
                  <div className="flex items-center gap-2">
                    {!item ? (
                      <Loader2 size={14} className="shrink-0 animate-spin text-accent" />
                    ) : good ? (
                      <CheckCircle2 size={14} className="shrink-0 text-ok" />
                    ) : (
                      <CircleAlert size={14} className="shrink-0 text-danger" />
                    )}
                    <span className="min-w-0 flex-1 truncate">{song.title || song.clipId}</span>
                    <span className="shrink-0 text-xs text-fg-muted">
                      {item ? (OUTCOME[item.outcome] ?? item.outcome) : 'Reading…'}
                    </span>
                  </div>
                  {item?.message && item.outcome !== 'imported' && (
                    <p className={'pl-5 text-xs ' + (good ? 'text-fg-muted' : 'text-danger')}>{item.message}</p>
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
            {audio ? ` · ${report.creditsSpent} download credits spent` : ''}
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

function ImportedList({onOpenAlbum}: {onOpenAlbum: (albumId: string, artistId: string) => void}) {
  const [imports, setImports] = useState<app.SunoImport[]>([])
  const [error, setError] = useState('')
  const [open, setOpen] = useState('')

  const reload = useCallback(() => {
    ListSunoImports()
      .then((rows) => setImports(rows ?? []))
      .catch((err) => setError(toMessage(err)))
  }, [])
  useEffect(reload, [reload])
  useDataChanged(['suno_imports', 'tracks', 'albums'], reload)

  if (error) return <p className="text-sm text-danger">{error}</p>
  if (imports.length === 0) {
    return (
      <EmptyState
        icon={Download}
        title="Nothing imported yet"
        body="Choose songs under Your Suno library and import them."
      />
    )
  }
  return (
    <ul className="divide-y divide-edge rounded-md border border-edge">
      {imports.map((imp) => (
        <ImportedRow
          key={imp.id}
          imp={imp}
          open={open === imp.id}
          onToggle={() => setOpen(open === imp.id ? '' : imp.id)}
          onOpenAlbum={onOpenAlbum}
        />
      ))}
    </ul>
  )
}

function ImportedRow({
  imp,
  open,
  onToggle,
  onOpenAlbum,
}: {
  imp: app.SunoImport
  open: boolean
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
        <div className="space-y-3 pl-[60px]">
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
