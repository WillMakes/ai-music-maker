import {app} from '../../wailsjs/go/models'

/**
 * Where each song in the Suno browser stands against the library, and what the
 * filters and the selection make of that (the matching itself is
 * sunomatch.go's; this only reads its answer).
 *
 * Kept apart from the page so the rules that decide what an Import press can
 * reach — never a song already here, never one the filter is hiding — are
 * tested as rules rather than through clicks.
 */

export type SongState = 'in_library' | 'new' | 'review' | 'unavailable'
export type LibraryFilter = 'not_imported' | 'new' | 'review' | 'in_library' | 'unavailable' | 'all'

export const FILTERS: {id: LibraryFilter; label: string}[] = [
  {id: 'not_imported', label: 'Not imported yet'},
  {id: 'new', label: 'Ready to import'},
  {id: 'review', label: 'Needs review'},
  {id: 'in_library', label: 'Already in library'},
  {id: 'unavailable', label: 'Unavailable (no audio yet)'},
  {id: 'all', label: 'All'},
]

/** A song's state; an older answer with only an import id is in the library. */
export function songState(song: app.SunoSong): SongState {
  const state = song.library?.state
  if (state === 'in_library' || state === 'review' || state === 'new' || state === 'unavailable') return state
  return song.importId ? 'in_library' : 'new'
}

/** Whether an Import press may reach it: not here already, and Suno has its audio. */
export function importable(song: app.SunoSong): boolean {
  const state = songState(song)
  return state === 'new' || state === 'review'
}

export function shownBy(song: app.SunoSong, filter: LibraryFilter): boolean {
  const state = songState(song)
  switch (filter) {
    case 'not_imported':
      // Needs review is not imported either: it is listed with the new ones,
      // marked, so it is not missed.
      return state === 'new' || state === 'review'
    case 'new':
    case 'review':
    case 'in_library':
    case 'unavailable':
      return state === filter
    default:
      return true
  }
}

export function countSongs(songs: app.SunoSong[]): Record<LibraryFilter, number> & {imported: number} {
  const out = {not_imported: 0, new: 0, review: 0, in_library: 0, unavailable: 0, all: songs.length, imported: 0}
  for (const song of songs) {
    const state = songState(song)
    out[state]++
    if (state === 'new' || state === 'review') out.not_imported++
    if (state === 'in_library' && (song.library?.imported || song.importId)) out.imported++
  }
  return out
}

/** Adds a page to what is loaded, once per song: a cursor that repeats a song cannot count it twice. */
export function addPage(songs: app.SunoSong[], page: app.SunoSong[]): app.SunoSong[] {
  const seen = new Set(songs.map((s) => s.clipId))
  const out = [...songs]
  for (const song of page) {
    if (seen.has(song.clipId)) continue
    seen.add(song.clipId)
    out.push(song)
  }
  return out
}

/**
 * The songs as they stand after an import: each one that came in is marked
 * imported, as the next read from Suno would say, so the whole library need
 * not be read again.
 */
export function markImported(songs: app.SunoSong[], items: app.SunoImportItem[]): app.SunoSong[] {
  const done = new Map<string, app.SunoImportItem>()
  for (const it of items) {
    if (it.importId && ['imported', 'already', 'audio_added'].includes(it.outcome)) done.set(it.clipId, it)
  }
  if (done.size === 0) return songs
  return songs.map((song) => {
    const it = done.get(song.clipId)
    if (!it) return song
    const lib = song.library
    const here = songState(song) === 'in_library'
    return app.SunoSong.createFrom({
      ...song,
      importId: it.importId,
      library: app.SunoLibraryMatch.createFrom({
        ...lib,
        state: 'in_library',
        by: here && lib?.by ? lib.by : 'import',
        tracks: lib?.tracks ?? [],
        candidates: [],
        imported: true,
        hasAudio: (here && lib?.hasAudio) || it.audioState === 'filed',
        note: here ? lib.note : 'Imported, not on an album yet.' + (it.audioState === 'filed' ? '' : ' Its audio is not downloaded here.'),
      }),
    })
  })
}

/**
 * What an Import press would import: songs that are selected, shown, and not
 * in the library. A selection survives a change of filter, but a song the
 * filter hides is counted as hidden and left out, so nothing is imported that
 * the producer cannot see.
 */
export function importPlan(
  songs: app.SunoSong[],
  selected: Set<string>,
  filter: LibraryFilter,
): {chosen: app.SunoSong[]; hidden: number; review: number} {
  const chosen: app.SunoSong[] = []
  let hidden = 0
  for (const song of songs) {
    if (!selected.has(song.clipId) || !importable(song)) continue
    if (shownBy(song, filter)) chosen.push(song)
    else hidden++
  }
  return {chosen, hidden, review: chosen.filter((s) => songState(s) === 'review').length}
}

/** "Select all new": the shown songs nothing here might be, added to the selection. */
export function selectNew(songs: app.SunoSong[], selected: Set<string>, filter: LibraryFilter): Set<string> {
  const next = new Set(selected)
  for (const song of songs) {
    if (shownBy(song, filter) && songState(song) === 'new') next.add(song.clipId)
  }
  return next
}

export function trackLabel(t: app.SunoMatchTrack): string {
  return [t.artistName, t.albumName, t.trackName].filter(Boolean).join(' — ')
}

/**
 * The song as it stands after the producer answered about one track: what the
 * server would answer on the next read, so the page need not re-read Suno.
 */
export function resolved(song: app.SunoSong, track: app.SunoMatchTrack, decision: 'link' | 'reject' | 'clear'): app.SunoSong {
  const lib = song.library
  let next: Partial<app.SunoLibraryMatch>
  if (decision === 'link') {
    next = {state: 'in_library', by: 'linked', tracks: [track], candidates: [], note: `You matched it to ${track.trackName}.`}
  } else if (decision === 'clear') {
    next = {state: 'review', by: '', tracks: [], candidates: [track], note: 'Match undone — say which track it is, or import it.'}
  } else {
    const left = (lib.state === 'review' ? lib.candidates : []).filter((c) => c.trackId !== track.trackId)
    const strong = left.filter((c) => c.why.includes('style') || c.why.includes('length'))
    if (left.length === 1 && strong.length === 1) {
      const by = strong[0].why.includes('style') ? 'title_style' : 'title_take'
      next = {state: 'in_library', by, tracks: strong, candidates: [], note: `Matched to ${strong[0].trackName}.`}
    } else if (left.length > 0) {
      next = {state: 'review', by: '', tracks: [], candidates: left, note: lib.note}
    } else {
      next = {state: 'new', by: '', tracks: [], candidates: [], note: ''}
    }
  }
  return app.SunoSong.createFrom({...song, library: app.SunoLibraryMatch.createFrom({...lib, ...next})})
}
