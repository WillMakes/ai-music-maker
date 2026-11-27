import {app} from '../../wailsjs/go/models'

/**
 * The review page's draft of where imported Suno songs go, and the plan it
 * becomes (OrganizeSunoImports, sunoorganize.go).
 *
 * Kept out of the component so the rules a producer relies on — which edits
 * count as edits, what a new album is called when Suno had none, which names
 * are taken — are plain functions with tests of their own rather than
 * behaviour buried in event handlers.
 */

export type DestinationKind = 'new' | 'existing' | 'source'

export interface DestinationDraft {
  key: string
  kind: DestinationKind
  /** For 'new': an existing artist, or '' for a new one called artistName. */
  artistId: string
  artistName: string
  /** For 'existing'. */
  albumId: string
  /** For 'new'. */
  albumName: string
}

export interface RowDraft {
  importId: string
  /** A destination's key, or '' to leave it unassigned. */
  destination: string
  /** The track's words, starting as Suno's. */
  title: string
  prompt: string
  lyrics: string
}

export const SOURCE_ARTIST = 'Imported from Suno'
export const SOURCE_ALBUM = 'Suno library'

/**
 * A name for a new album, since Suno keeps songs in workspaces and playlists
 * but has no albums: the collection the songs were browsed from when there was
 * one, the song itself for a single, and otherwise the day they came in. The
 * naming dialog says which, so the producer knows it is only a suggestion.
 */
export function suggestAlbumName(
  imports: Pick<app.SunoImport, 'title'>[],
  from?: string,
  today: Date = new Date(),
): {name: string; why: string} {
  if (from && from.trim()) {
    return {name: from.trim(), why: `Named after the Suno collection they came from, “${from.trim()}”.`}
  }
  if (imports.length === 1 && imports[0].title.trim()) {
    return {name: imports[0].title.trim(), why: 'Named after the song, as a single.'}
  }
  const day = today.toLocaleDateString(undefined, {day: 'numeric', month: 'short', year: 'numeric'})
  return {name: `From Suno, ${day}`, why: 'Named for the day they came in.'}
}

/** The rows a draft starts with: every song unassigned, with Suno's words. */
export function initialRows(imports: app.SunoImport[], destination = ''): RowDraft[] {
  return imports.map((imp) => ({
    importId: imp.id,
    destination,
    title: imp.title,
    prompt: imp.style,
    lyrics: imp.lyrics,
  }))
}

/** Which of a row's words differ from Suno's, by name. */
export function editedFields(row: RowDraft, imp: app.SunoImport): string[] {
  const out: string[] = []
  if (row.title.trim() !== imp.title.trim()) out.push('title')
  if (row.prompt !== imp.style) out.push('prompt')
  if (row.lyrics !== imp.lyrics) out.push('lyrics')
  return out
}

/** Albums by id, with their artist, from the library tree. */
export function albumIndex(tree: app.LibraryArtist[]) {
  const out = new Map<string, {albumName: string; artistId: string; artistName: string}>()
  for (const artist of tree) {
    for (const album of artist.albums) {
      out.set(album.id, {albumName: album.name, artistId: artist.id, artistName: artist.name})
    }
  }
  return out
}

/** How a destination reads in a list: "Artist — Album". */
export function destinationLabel(d: DestinationDraft, tree: app.LibraryArtist[]): string {
  if (d.kind === 'source') return `${SOURCE_ARTIST} — ${SOURCE_ALBUM} (sort later)`
  if (d.kind === 'existing') {
    const album = albumIndex(tree).get(d.albumId)
    return album ? `${album.artistName} — ${album.albumName}` : 'Choose an album'
  }
  const artist = d.artistId
    ? (tree.find((a) => a.id === d.artistId)?.name ?? 'Artist')
    : d.artistName.trim() || 'New artist'
  return `${artist} — ${d.albumName.trim() || 'New album'} (new)`
}

export interface DraftCheck {
  /** What stops the plan being sent. */
  problems: string[]
  /** What the producer should know before sending it. */
  notes: string[]
}

const same = (a: string, b: string) => a.trim().toLowerCase() === b.trim().toLowerCase()

/**
 * Checks a draft against the library as the window has it. The backend checks
 * again, and is the authority; this is so the page can say what is wrong
 * beside the field instead of after a round trip.
 */
export function checkDraft(
  destinations: DestinationDraft[],
  rows: RowDraft[],
  imports: Map<string, app.SunoImport>,
  tree: app.LibraryArtist[],
): DraftCheck {
  const problems: string[] = []
  const notes: string[] = []
  const used = new Set(rows.map((r) => r.destination).filter(Boolean))
  for (const d of destinations) {
    if (!used.has(d.key)) continue
    if (d.kind === 'existing' && !d.albumId) problems.push('Choose the existing album for each destination.')
    if (d.kind === 'new') {
      if (!d.albumName.trim()) problems.push('Name each new album.')
      if (!d.artistId && !d.artistName.trim()) problems.push('Choose or name the artist for each new album.')
      const artist = d.artistId
        ? tree.find((a) => a.id === d.artistId)
        : tree.find((a) => d.artistName.trim() && same(a.name, d.artistName))
      if (!d.artistId && artist) {
        notes.push(`An artist called “${artist.name}” exists already; the songs go under that artist.`)
      }
      const album = artist?.albums.find((al) => d.albumName.trim() && same(al.name, d.albumName))
      if (album) {
        notes.push(`${artist!.name} already has an album called “${album.name}”; the songs are added to it.`)
      }
    }
  }
  if (rows.length > 0 && used.size === 0) problems.push('Send at least one song somewhere.')

  // Songs on the chosen album already are skipped by the backend; say so first.
  const byKey = new Map(destinations.map((d) => [d.key, d]))
  let duplicates = 0
  for (const row of rows) {
    const d = byKey.get(row.destination)
    const imp = imports.get(row.importId)
    if (d?.kind === 'existing' && imp?.tracks.some((t) => t.albumId === d.albumId)) duplicates++
  }
  if (duplicates > 0) {
    notes.push(
      `${duplicates} ${duplicates === 1 ? 'song is' : 'songs are'} on the chosen album already and will be skipped, not added twice.`,
    )
  }
  return {problems: [...new Set(problems)], notes: [...new Set(notes)]}
}

/**
 * The plan the backend carries out. Only destinations a song is sent to go,
 * and only edits that change Suno's words: a field sent back unchanged would
 * still be Suno's, but it would read in the track's note as a correction.
 */
export function buildPlan(
  destinations: DestinationDraft[],
  rows: RowDraft[],
  imports: Map<string, app.SunoImport>,
  keepInSource: boolean,
): app.SunoOrganizePlan {
  const used = new Set(rows.map((r) => r.destination).filter(Boolean))
  const out = destinations
    .filter((d) => used.has(d.key))
    .map((d) => {
      if (d.kind === 'source') return app.SunoDestination.createFrom({key: d.key, source: true})
      if (d.kind === 'existing') return app.SunoDestination.createFrom({key: d.key, albumId: d.albumId})
      // A new album wears the first of its songs' Suno covers.
      const cover = rows.find((r) => r.destination === d.key && imports.get(r.importId)?.coverFile)
      return app.SunoDestination.createFrom({
        key: d.key,
        artistId: d.artistId,
        artistName: d.artistId ? '' : d.artistName.trim(),
        albumName: d.albumName.trim(),
        coverImportId: cover?.importId ?? '',
      })
    })
  const assignments = rows.map((row) => {
    const imp = imports.get(row.importId)
    const edits: app.SunoTrackEdits = {}
    if (imp) {
      const changed = editedFields(row, imp)
      if (changed.includes('title') && row.title.trim()) edits.title = row.title.trim()
      if (changed.includes('prompt')) edits.prompt = row.prompt
      if (changed.includes('lyrics')) edits.lyrics = row.lyrics
    }
    return app.SunoAssignment.createFrom({importId: row.importId, destination: row.destination, edits})
  })
  return app.SunoOrganizePlan.createFrom({destinations: out, assignments, keepInSource})
}

/** One line per destination: how many songs, and how many stay unassigned. */
export function summarize(destinations: DestinationDraft[], rows: RowDraft[], tree: app.LibraryArtist[]): string[] {
  const out: string[] = []
  for (const d of destinations) {
    const n = rows.filter((r) => r.destination === d.key).length
    if (n > 0) out.push(`${n} → ${destinationLabel(d, tree)}`)
  }
  const left = rows.filter((r) => !r.destination).length
  if (left > 0) out.push(`${left} left unassigned`)
  return out
}
