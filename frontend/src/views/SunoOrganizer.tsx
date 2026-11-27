import {useMemo, useState} from 'react'
import {
  ArrowLeft,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  CircleAlert,
  FolderInput,
  Loader2,
  Plus,
  RotateCcw,
  Trash2,
} from 'lucide-react'
import {OpenURL, OrganizeSunoImports} from '../../wailsjs/go/app/App'
import {app} from '../../wailsjs/go/models'
import {CopyButton} from '../components/CopyButton'
import {EmptyState} from '../components/EmptyState'
import {SelectField, TextAreaField, TextField} from '../components/Field'
import {Modal} from '../components/Modal'
import {StatusPill} from '../components/StatusPill'
import {useLibrary} from '../library/LibraryProvider'
import {toMessage} from '../lib/errors'
import {duration, when} from '../lib/format'
import {
  SOURCE_ALBUM,
  SOURCE_ARTIST,
  buildPlan,
  checkDraft,
  destinationLabel,
  editedFields,
  initialRows,
  suggestAlbumName,
  summarize,
  type DestinationDraft,
  type DestinationKind,
  type RowDraft,
} from '../lib/sunoOrganize'
import {Cover} from './ArtistDetails'

/**
 * Review imported Suno songs and say where each goes (sunoorganize.go).
 *
 * Built for a back catalogue, not one song: destinations are set up once at
 * the top and every row only picks one of them, so forty songs onto two albums
 * is two destinations and a "send selected" rather than eighty dropdowns. Only
 * one song is open for preview at a time, which keeps a long list a list.
 *
 * Nothing is written until Assign, and Assign first shows the names it will
 * make: Suno has no albums, so every new album's name is this app's
 * suggestion until the producer has seen it.
 */
export function SunoOrganizer({
  imports,
  from,
  onClose,
  onOpenAlbum,
  onOpenArtist,
}: {
  /** The songs to organize, as ListSunoImports has them. */
  imports: app.SunoImport[]
  /** The Suno collection they were browsed from, for the album name. */
  from?: string
  onClose: () => void
  onOpenAlbum: (albumId: string, artistId: string) => void
  onOpenArtist: (artistId: string) => void
}) {
  const {tree} = useLibrary()
  const byId = useMemo(() => new Map(imports.map((imp) => [imp.id, imp])), [imports])
  const suggestion = useMemo(() => suggestAlbumName(imports, from), [imports, from])

  const [destinations, setDestinations] = useState<DestinationDraft[]>(() => [
    {key: 'd1', kind: 'new', artistId: '', artistName: '', albumId: '', albumName: suggestion.name},
  ])
  const [rows, setRows] = useState<RowDraft[]>(() => initialRows(imports, 'd1'))
  const [keepInSource, setKeepInSource] = useState(false)
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [filter, setFilter] = useState('')
  const [open, setOpen] = useState('')
  const [naming, setNaming] = useState(false)
  const [discarding, setDiscarding] = useState(false)
  const [running, setRunning] = useState(false)
  const [report, setReport] = useState<app.SunoOrganizeReport | null>(null)
  const [error, setError] = useState('')
  const [dirty, setDirty] = useState(false)
  const [nextKey, setNextKey] = useState(2)

  const check = useMemo(() => checkDraft(destinations, rows, byId, tree), [destinations, rows, byId, tree])
  const lines = summarize(destinations, rows, tree)
  const shown = useMemo(() => {
    const q = filter.trim().toLowerCase()
    if (!q) return rows
    return rows.filter((r) => {
      const imp = byId.get(r.importId)
      return r.title.toLowerCase().includes(q) || (imp?.style ?? '').toLowerCase().includes(q)
    })
  }, [rows, filter, byId])

  const touch = () => setDirty(true)
  const setDest = (key: string, patch: Partial<DestinationDraft>) => {
    touch()
    setDestinations((all) => all.map((d) => (d.key === key ? {...d, ...patch} : d)))
  }
  const setRow = (importId: string, patch: Partial<RowDraft>) => {
    touch()
    setRows((all) => all.map((r) => (r.importId === importId ? {...r, ...patch} : r)))
  }
  const addDestination = (kind: DestinationKind = 'new') => {
    touch()
    const key = 'd' + nextKey
    setNextKey(nextKey + 1)
    setDestinations((all) => [
      ...all,
      {key, kind, artistId: '', artistName: '', albumId: '', albumName: kind === 'new' ? suggestion.name : ''},
    ])
    return key
  }
  const removeDestination = (key: string) => {
    touch()
    setDestinations((all) => all.filter((d) => d.key !== key))
    setRows((all) => all.map((r) => (r.destination === key ? {...r, destination: ''} : r)))
  }
  const sendSelected = (key: string) => {
    touch()
    setRows((all) => all.map((r) => (selected.has(r.importId) ? {...r, destination: key} : r)))
    setSelected(new Set())
  }

  const destinationOptions = [
    ...destinations.map((d) => ({value: d.key, label: destinationLabel(d, tree)})),
    {value: '', label: 'Not now (stays under Imported)'},
  ]

  const assign = async (only?: Set<string>) => {
    setRunning(true)
    setError('')
    try {
      const subset = only ? rows.filter((r) => only.has(r.importId)) : rows
      const result = await OrganizeSunoImports(buildPlan(destinations, subset, byId, keepInSource))
      if (only && report) {
        // A retry replaces only the songs it retried.
        const items = report.items.map((it) => result.items.find((r) => r.importId === it.importId) ?? it)
        setReport({
          ...result,
          items,
          ...countOutcomes(items),
          albums: mergeAlbums(report.albums, result.albums),
        } as app.SunoOrganizeReport)
      } else {
        setReport(result)
      }
      setNaming(false)
    } catch (err) {
      setError(toMessage(err))
    } finally {
      setRunning(false)
    }
  }

  if (imports.length === 0) {
    return (
      <EmptyState
        icon={FolderInput}
        title="No songs to organize"
        body="Choose imported songs first, or import some from your Suno library."
        action={
          <button className="sm-button sm-button-primary" type="button" onClick={onClose}>
            Back
          </button>
        }
      />
    )
  }

  if (report) {
    return (
      <OrganizeResult
        report={report}
        running={running}
        error={error}
        onRetry={(ids) => void assign(ids)}
        onDone={onClose}
        onOpenAlbum={onOpenAlbum}
        onOpenArtist={onOpenArtist}
      />
    )
  }

  const allShown = shown.length > 0 && shown.every((r) => selected.has(r.importId))

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center gap-2">
        <button
          className="sm-button sm-button-quiet"
          type="button"
          onClick={() => (dirty ? setDiscarding(true) : onClose())}
        >
          <ArrowLeft size={15} />
          Back
        </button>
        <h2 className="flex-1 text-base font-semibold">
          Review and assign {imports.length} {imports.length === 1 ? 'song' : 'songs'}
        </h2>
      </div>
      <p className="text-sm text-fg-muted">
        Choose where each song goes, check its words, and assign. Nothing is changed until you
        do. Suno&apos;s original title, prompt and lyrics stay under Suno imports whatever you edit
        here — edits are the album track&apos;s.
      </p>

      <section className="space-y-3" aria-label="Destinations">
        <h3 className="text-xs font-semibold uppercase tracking-wider text-fg-muted">Where they go</h3>
        {destinations.map((d, i) => (
          <DestinationCard
            key={d.key}
            index={i}
            destination={d}
            tree={tree}
            canRemove={destinations.length > 1}
            count={rows.filter((r) => r.destination === d.key).length}
            onChange={(patch) => setDest(d.key, patch)}
            onRemove={() => removeDestination(d.key)}
          />
        ))}
        <div className="flex flex-wrap gap-2">
          <button className="sm-button sm-button-quiet" type="button" onClick={() => addDestination('new')}>
            <Plus size={14} />
            Another album
          </button>
          {!destinations.some((d) => d.kind === 'source') && (
            <button className="sm-button sm-button-quiet" type="button" onClick={() => addDestination('source')}>
              <Plus size={14} />
              “{SOURCE_ARTIST}” to sort later
            </button>
          )}
        </div>
        <label className="flex items-start gap-2 text-sm">
          <input
            type="checkbox"
            className="mt-0.5"
            checked={keepInSource}
            onChange={(event) => {
              touch()
              setKeepInSource(event.target.checked)
            }}
          />
          <span>
            Also keep every song under “{SOURCE_ARTIST} — {SOURCE_ALBUM}”
            <span className="block text-xs text-fg-muted">
              A holding artist made by the import, not one of yours: the whole batch stays in one
              place to organize later, as well as on the albums chosen here.
            </span>
          </span>
        </label>
      </section>

      <section className="space-y-2" aria-label="Songs">
        <div className="flex flex-wrap items-end gap-2">
          <h3 className="flex-1 text-xs font-semibold uppercase tracking-wider text-fg-muted">Songs</h3>
          <div className="w-64">
            <TextField label="Filter" value={filter} onChange={setFilter} placeholder="Title or style" />
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              aria-label="Select all shown"
              checked={allShown}
              onChange={() =>
                setSelected(allShown ? new Set() : new Set(shown.map((r) => r.importId)))
              }
            />
            {selected.size > 0 ? `${selected.size} selected` : 'Select all'}
          </label>
          {selected.size > 0 && (
            <>
              <span className="text-fg-muted">Send selected to</span>
              {destinations.map((d) => (
                <button
                  key={d.key}
                  className="sm-button sm-button-quiet"
                  type="button"
                  onClick={() => sendSelected(d.key)}
                >
                  {destinationLabel(d, tree)}
                </button>
              ))}
              <button className="sm-button sm-button-quiet" type="button" onClick={() => sendSelected(addDestination('new'))}>
                <Plus size={14} />
                A new album
              </button>
              <button className="sm-button sm-button-quiet" type="button" onClick={() => sendSelected('')}>
                Not now
              </button>
            </>
          )}
        </div>
        {shown.length === 0 ? (
          <p className="text-sm text-fg-muted">No song matches “{filter}”.</p>
        ) : (
          <ul className="divide-y divide-edge rounded-md border border-edge">
            {shown.map((row) => {
              const imp = byId.get(row.importId)
              if (!imp) return null
              return (
                <SongRow
                  key={row.importId}
                  row={row}
                  imp={imp}
                  open={open === row.importId}
                  selected={selected.has(row.importId)}
                  options={destinationOptions}
                  destination={destinations.find((d) => d.key === row.destination)}
                  onToggleOpen={() => setOpen(open === row.importId ? '' : row.importId)}
                  onSelect={() =>
                    setSelected((current) => {
                      const next = new Set(current)
                      if (next.has(row.importId)) next.delete(row.importId)
                      else next.add(row.importId)
                      return next
                    })
                  }
                  onChange={(patch) => setRow(row.importId, patch)}
                />
              )
            })}
          </ul>
        )}
      </section>

      <footer className="sm-panel sticky bottom-0 space-y-2 bg-bg p-3">
        <ul className="text-sm">
          {lines.map((line) => (
            <li key={line}>{line}</li>
          ))}
        </ul>
        {check.problems.map((p) => (
          <p key={p} className="text-sm text-danger">
            {p}
          </p>
        ))}
        {check.notes.map((n) => (
          <p key={n} className="text-xs text-fg-muted">
            {n}
          </p>
        ))}
        {error && <p className="text-sm text-danger">{error}</p>}
        <div className="flex justify-end gap-2">
          <button
            className="sm-button sm-button-quiet"
            type="button"
            onClick={() => (dirty ? setDiscarding(true) : onClose())}
          >
            Cancel
          </button>
          <button
            className="sm-button sm-button-primary"
            type="button"
            disabled={check.problems.length > 0 || running}
            onClick={() => setNaming(true)}
          >
            <FolderInput size={15} />
            Assign…
          </button>
        </div>
      </footer>

      {naming && (
        <NamingDialog
          destinations={destinations}
          rows={rows}
          tree={tree}
          why={suggestion.why}
          problems={check.problems}
          notes={check.notes}
          keepInSource={keepInSource}
          running={running}
          error={error}
          onChange={setDest}
          onBack={() => setNaming(false)}
          onConfirm={() => void assign()}
        />
      )}
      {discarding && (
        <Modal
          title="Discard these choices?"
          onClose={() => setDiscarding(false)}
          footer={
            <>
              <button className="sm-button sm-button-quiet" type="button" onClick={() => setDiscarding(false)}>
                Keep reviewing
              </button>
              <button className="sm-button sm-button-danger" type="button" onClick={onClose}>
                Discard
              </button>
            </>
          }
        >
          <p className="text-sm">
            Nothing has been assigned yet. The songs stay under Suno imports → Imported, as they
            are now.
          </p>
        </Modal>
      )}
    </div>
  )
}

function countOutcomes(items: app.SunoOrganizeItem[]) {
  const n = (o: string) => items.filter((it) => it.outcome === o).length
  return {added: n('added'), already: n('already'), left: n('left'), failed: n('failed')}
}

function mergeAlbums(a: app.SunoOrganizedAlbum[], b: app.SunoOrganizedAlbum[]) {
  const out = [...a]
  for (const al of b) {
    const at = out.findIndex((x) => x.albumId === al.albumId)
    if (at < 0) out.push(al)
    else out[at] = {...out[at], added: out[at].added + al.added} as app.SunoOrganizedAlbum
  }
  return out
}

// ---------------------------------------------------------------------------
// A destination
// ---------------------------------------------------------------------------

function DestinationCard({
  index,
  destination: d,
  tree,
  canRemove,
  count,
  onChange,
  onRemove,
}: {
  index: number
  destination: DestinationDraft
  tree: app.LibraryArtist[]
  canRemove: boolean
  count: number
  onChange: (patch: Partial<DestinationDraft>) => void
  onRemove: () => void
}) {
  const albums = tree.flatMap((artist) =>
    artist.albums.map((album) => ({value: album.id, label: `${artist.name} — ${album.name}`})),
  )
  return (
    <div className="sm-panel space-y-3 p-3" aria-label={`Destination ${index + 1}`}>
      <div className="flex items-center gap-2">
        <span className="flex-1 text-sm font-medium">
          Destination {index + 1}
          <span className="font-normal text-fg-muted">
            {' · '}
            {count} {count === 1 ? 'song' : 'songs'}
          </span>
        </span>
        {canRemove && (
          <button
            className="sm-button sm-button-quiet"
            type="button"
            aria-label={`Remove destination ${index + 1}`}
            onClick={onRemove}
          >
            <Trash2 size={14} />
          </button>
        )}
      </div>
      <div className="grid gap-3 md:grid-cols-3">
        <SelectField
          label="Put them on"
          value={d.kind}
          onChange={(kind) => onChange({kind: kind as DestinationKind})}
          options={[
            {value: 'new', label: 'A new album'},
            {value: 'existing', label: 'An existing album'},
            {value: 'source', label: `“${SOURCE_ARTIST}” (sort later)`},
          ]}
        />
        {d.kind === 'existing' && (
          <div className="md:col-span-2">
            <SelectField
              label="Album"
              value={d.albumId}
              onChange={(albumId) => onChange({albumId})}
              options={[{value: '', label: albums.length ? 'Choose an album' : 'There are no albums yet'}, ...albums]}
            />
          </div>
        )}
        {d.kind === 'new' && (
          <>
            <div className="space-y-2">
              <SelectField
                label="Artist"
                value={d.artistId}
                onChange={(artistId) => onChange({artistId})}
                options={[
                  {value: '', label: 'A new artist…'},
                  ...tree.map((artist) => ({value: artist.id, label: artist.name})),
                ]}
              />
              {!d.artistId && (
                <TextField
                  label="New artist's name"
                  value={d.artistName}
                  onChange={(artistName) => onChange({artistName})}
                  hint="Made without an interview; you can give it a base style later."
                />
              )}
            </div>
            <TextField
              label="New album's name"
              value={d.albumName}
              onChange={(albumName) => onChange({albumName})}
              hint="Suno has no albums, so this is a suggestion — rename it freely."
            />
          </>
        )}
        {d.kind === 'source' && (
          <p className="text-xs text-fg-muted md:col-span-2">
            A holding album, “{SOURCE_ARTIST} — {SOURCE_ALBUM}”, made the first time it is used and
            reused after that. Move songs out of it onto real albums whenever you like.
          </p>
        )}
      </div>
    </div>
  )
}

// ---------------------------------------------------------------------------
// One song
// ---------------------------------------------------------------------------

function SongRow({
  row,
  imp,
  open,
  selected,
  options,
  destination,
  onToggleOpen,
  onSelect,
  onChange,
}: {
  row: RowDraft
  imp: app.SunoImport
  open: boolean
  selected: boolean
  options: {value: string; label: string}[]
  destination?: DestinationDraft
  onToggleOpen: () => void
  onSelect: () => void
  onChange: (patch: Partial<RowDraft>) => void
}) {
  const edited = editedFields(row, imp)
  const onAlready =
    destination?.kind === 'existing' && imp.tracks.some((t) => t.albumId === destination.albumId)
  return (
    <li className="space-y-3 px-3 py-2" aria-label={'Song ' + (imp.title || imp.clipId)}>
      <div className="flex flex-wrap items-center gap-3">
        <input type="checkbox" aria-label={'Select ' + (imp.title || imp.clipId)} checked={selected} onChange={onSelect} />
        <Cover url={imp.artworkUrl || imp.coverUrl} name={imp.title} size={36} />
        <div className="min-w-48 flex-1">
          <input
            className="sm-input w-full py-1 text-sm"
            aria-label={'Track title for ' + (imp.title || imp.clipId)}
            value={row.title}
            placeholder={imp.title || 'Untitled'}
            onChange={(event) => onChange({title: event.target.value})}
          />
        </div>
        <select
          className="sm-input w-72 py-1 text-sm"
          aria-label={'Destination for ' + (imp.title || imp.clipId)}
          value={row.destination}
          onChange={(event) => onChange({destination: event.target.value})}
        >
          {options.map((o) => (
            <option key={o.value} value={o.value}>
              {o.label}
            </option>
          ))}
        </select>
        <div className="flex gap-1">
          {edited.length > 0 && <StatusPill tone="warn">Edited</StatusPill>}
          {onAlready && <StatusPill tone="muted">Already there</StatusPill>}
          {imp.tracks.length > 0 && !onAlready && (
            <StatusPill tone="muted">{`On ${imp.tracks.length} ${imp.tracks.length === 1 ? 'album' : 'albums'}`}</StatusPill>
          )}
        </div>
        <button
          className="sm-button sm-button-quiet"
          type="button"
          aria-expanded={open}
          aria-label={(open ? 'Hide ' : 'Preview ') + (imp.title || imp.clipId)}
          onClick={onToggleOpen}
        >
          {open ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
          Preview
        </button>
      </div>
      {open && (
        <div className="grid gap-4 pl-[60px] lg:grid-cols-2">
          <div className="space-y-3">
            <p className="text-xs font-semibold uppercase tracking-wider text-fg-muted">
              Suno&apos;s original — kept as it is
            </p>
            <OriginalText label="Title" text={imp.title} />
            <OriginalText label="Style prompt" text={imp.style} />
            {imp.negativeStyle && <OriginalText label="Exclude styles" text={imp.negativeStyle} />}
            <OriginalText label="Lyrics" text={imp.lyrics} empty="Suno has no lyrics for this song." />
            <dl className="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-1 text-xs">
              <dt className="text-fg-muted">Cover</dt>
              <dd>{imp.artworkUrl || imp.coverUrl ? 'Yes' : 'None'}</dd>
              <dt className="text-fg-muted">Length</dt>
              <dd>{duration(imp.seconds)}</dd>
              <dt className="text-fg-muted">Made</dt>
              <dd>
                {when(imp.sourceCreatedAt)}
                {imp.model ? ` · ${imp.model}` : ''}
                {imp.kind ? ` · ${imp.kind}` : ''}
              </dd>
              <dt className="text-fg-muted">Audio</dt>
              <dd>{imp.audioState === 'filed' ? 'Here' : 'Not here yet'}</dd>
              <dt className="text-fg-muted">Suno song</dt>
              <dd>
                <button
                  type="button"
                  className="break-all text-left hover:text-accent hover:underline"
                  onClick={() => void OpenURL(imp.songUrl)}
                >
                  {imp.songUrl}
                </button>
              </dd>
              {imp.tracks.length > 0 && (
                <>
                  <dt className="text-fg-muted">On</dt>
                  <dd>{imp.tracks.map((t) => `${t.artistName} — ${t.albumName}`).join('; ')}</dd>
                </>
              )}
            </dl>
          </div>
          <div className="space-y-3">
            <div className="flex items-center gap-2">
              <p className="flex-1 text-xs font-semibold uppercase tracking-wider text-fg-muted">
                The album track
              </p>
              {edited.length > 0 && (
                <button
                  className="sm-button sm-button-quiet"
                  type="button"
                  onClick={() => onChange({title: imp.title, prompt: imp.style, lyrics: imp.lyrics})}
                >
                  <RotateCcw size={14} />
                  Reset to Suno&apos;s
                </button>
              )}
            </div>
            <TextAreaField
              label="Style prompt"
              value={row.prompt}
              onChange={(prompt) => onChange({prompt})}
              rows={5}
              mono
            />
            <TextAreaField
              label="Lyrics"
              value={row.lyrics}
              onChange={(lyrics) => onChange({lyrics})}
              rows={8}
              mono
            />
          </div>
        </div>
      )}
    </li>
  )
}

function OriginalText({label, text, empty}: {label: string; text: string; empty?: string}) {
  return (
    <div className="space-y-1">
      <div className="flex items-center gap-2">
        <span className="text-xs font-medium text-fg-muted">{label}</span>
        {text && <CopyButton text={text} label={'Copy ' + label.toLowerCase()} />}
      </div>
      {text ? (
        <pre className="max-h-40 overflow-auto whitespace-pre-wrap rounded-md border border-edge bg-surface px-3 py-2 font-mono text-xs">
          {text}
        </pre>
      ) : (
        <p className="text-xs text-fg-muted">{empty ?? 'None.'}</p>
      )}
    </div>
  )
}

// ---------------------------------------------------------------------------
// Naming, before anything is written
// ---------------------------------------------------------------------------

function NamingDialog({
  destinations,
  rows,
  tree,
  why,
  problems,
  notes,
  keepInSource,
  running,
  error,
  onChange,
  onBack,
  onConfirm,
}: {
  destinations: DestinationDraft[]
  rows: RowDraft[]
  tree: app.LibraryArtist[]
  why: string
  problems: string[]
  notes: string[]
  keepInSource: boolean
  running: boolean
  error: string
  onChange: (key: string, patch: Partial<DestinationDraft>) => void
  onBack: () => void
  onConfirm: () => void
}) {
  const used = destinations.filter((d) => rows.some((r) => r.destination === d.key))
  const fresh = used.filter((d) => d.kind === 'new')
  const total = rows.filter((r) => r.destination).length
  return (
    <Modal
      title={fresh.length > 0 ? 'Name the new albums' : 'Assign these songs'}
      onClose={running ? () => {} : onBack}
      footer={
        <>
          <button className="sm-button sm-button-quiet" type="button" disabled={running} onClick={onBack}>
            Back
          </button>
          <button
            className="sm-button sm-button-primary"
            type="button"
            disabled={running || problems.length > 0}
            onClick={onConfirm}
          >
            {running ? <Loader2 size={15} className="animate-spin" /> : <FolderInput size={15} />}
            Assign {total} {total === 1 ? 'song' : 'songs'}
          </button>
        </>
      }
    >
      <div className="space-y-4">
        {fresh.length > 0 && (
          <p className="text-sm">
            Suno keeps songs in workspaces and playlists, not albums, so these names are this
            app&apos;s suggestion. {why}
          </p>
        )}
        {fresh.map((d) => (
          <div key={d.key} className="space-y-2">
            {!d.artistId && (
              <TextField
                label="New artist"
                value={d.artistName}
                onChange={(artistName) => onChange(d.key, {artistName})}
                required
              />
            )}
            <TextField
              label={`New album${d.artistId ? ` for ${tree.find((a) => a.id === d.artistId)?.name ?? 'the artist'}` : ''}`}
              value={d.albumName}
              onChange={(albumName) => onChange(d.key, {albumName})}
              hint={`${rows.filter((r) => r.destination === d.key).length} songs. Its cover is the first song's Suno cover.`}
              required
            />
          </div>
        ))}
        <ul className="list-disc space-y-0.5 pl-5 text-sm">
          {used
            .filter((d) => d.kind !== 'new')
            .map((d) => (
              <li key={d.key}>
                {rows.filter((r) => r.destination === d.key).length} → {destinationLabel(d, tree)}
              </li>
            ))}
          {keepInSource && <li>All of them also kept under {SOURCE_ARTIST} — {SOURCE_ALBUM}</li>}
          {rows.some((r) => !r.destination) && (
            <li>{rows.filter((r) => !r.destination).length} left unassigned, under Imported</li>
          )}
        </ul>
        {problems.map((p) => (
          <p key={p} className="text-sm text-danger">
            {p}
          </p>
        ))}
        {notes.map((n) => (
          <p key={n} className="text-xs text-fg-muted">
            {n}
          </p>
        ))}
        {error && <p className="text-sm text-danger">{error}</p>}
      </div>
    </Modal>
  )
}

// ---------------------------------------------------------------------------
// How it went
// ---------------------------------------------------------------------------

const ORGANIZED: Record<string, string> = {
  added: 'Added',
  already: 'Already there',
  left: 'Not assigned',
  failed: 'Failed',
}

function OrganizeResult({
  report,
  running,
  error,
  onRetry,
  onDone,
  onOpenAlbum,
  onOpenArtist,
}: {
  report: app.SunoOrganizeReport
  running: boolean
  error: string
  onRetry: (ids: Set<string>) => void
  onDone: () => void
  onOpenAlbum: (albumId: string, artistId: string) => void
  onOpenArtist: (artistId: string) => void
}) {
  const failed = report.items.filter((it) => it.outcome === 'failed')
  return (
    <div className="space-y-5" aria-label="Assignment result">
      <h2 className="text-base font-semibold">
        {report.failed === 0 ? 'Assigned' : 'Assigned, with some songs left over'}
      </h2>
      <p className="text-sm">
        {report.added} added · {report.already} already there
        {report.left ? ` · ${report.left} not assigned` : ''}
        {report.failed ? ` · ${report.failed} failed` : ''}
      </p>
      {report.albums.length > 0 && (
        <div className="grid gap-2 sm:grid-cols-2">
          {report.albums.map((al) => (
            <div key={al.albumId} className="sm-panel flex items-center gap-3 p-3">
              <div className="min-w-0 flex-1">
                <p className="truncate font-medium">{al.albumName}</p>
                <p className="text-xs text-fg-muted">
                  {al.artistName}
                  {al.newAlbum ? ' · new album' : ''}
                  {al.newArtist ? ' · new artist' : ''} · {al.added} added
                </p>
                {al.newArtist && !al.source && (
                  <p className="text-xs text-fg-muted">
                    {al.artistName} has no base style yet.{' '}
                    <button
                      type="button"
                      className="text-accent hover:underline"
                      onClick={() => onOpenArtist(al.artistId)}
                    >
                      Open the artist
                    </button>
                  </p>
                )}
              </div>
              <button
                className="sm-button sm-button-quiet"
                type="button"
                onClick={() => onOpenAlbum(al.albumId, al.artistId)}
              >
                Open album
              </button>
            </div>
          ))}
        </div>
      )}
      <ul className="max-h-96 divide-y divide-edge overflow-auto rounded-md border border-edge">
        {report.items.map((it) => {
          const good = it.outcome === 'added' || it.outcome === 'already'
          return (
            <li key={it.importId} className="space-y-0.5 px-3 py-2 text-sm">
              <div className="flex items-center gap-2">
                {good ? (
                  <CheckCircle2 size={14} className="shrink-0 text-ok" />
                ) : it.outcome === 'failed' ? (
                  <CircleAlert size={14} className="shrink-0 text-danger" />
                ) : (
                  <span className="size-3.5 shrink-0" />
                )}
                <span className="min-w-0 flex-1 truncate">{it.title || it.importId}</span>
                <span className="shrink-0 text-xs text-fg-muted">
                  {ORGANIZED[it.outcome] ?? it.outcome}
                  {it.albumName ? ` · ${it.artistName} — ${it.albumName}` : ''}
                  {it.inSource && it.albumName !== SOURCE_ALBUM ? ` · also in ${SOURCE_ALBUM}` : ''}
                </span>
              </div>
              {it.message && (
                <p className={'pl-5 text-xs ' + (it.outcome === 'failed' ? 'text-danger' : 'text-fg-muted')}>
                  {it.message}
                </p>
              )}
            </li>
          )
        })}
      </ul>
      {error && <p className="text-sm text-danger">{error}</p>}
      <div className="flex justify-end gap-2">
        {failed.length > 0 && (
          <button
            className="sm-button sm-button-quiet"
            type="button"
            disabled={running}
            onClick={() => onRetry(new Set(failed.map((it) => it.importId)))}
          >
            {running ? <Loader2 size={15} className="animate-spin" /> : <RotateCcw size={14} />}
            Retry {failed.length} failed
          </button>
        )}
        <button className="sm-button sm-button-primary" type="button" onClick={onDone}>
          Done
        </button>
      </div>
    </div>
  )
}
