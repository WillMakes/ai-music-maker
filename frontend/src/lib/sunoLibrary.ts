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

export type SongState = 'in_library' | 'new' | 'review'
export type LibraryFilter = 'not_imported' | 'review' | 'in_library' | 'all'

export const FILTERS: {id: LibraryFilter; label: string}[] = [
  {id: 'not_imported', label: 'Not imported yet'},
  {id: 'review', label: 'Needs review'},
  {id: 'in_library', label: 'Already in library'},
  {id: 'all', label: 'All'},
]

/** A song's state; an older answer with only an import id is in the library. */
export function songState(song: app.SunoSong): SongState {
  const state = song.library?.state
  if (state === 'in_library' || state === 'review' || state === 'new') return state
  return song.importId ? 'in_library' : 'new'
}

export function shownBy(song: app.SunoSong, filter: LibraryFilter): boolean {
  const state = songState(song)
  switch (filter) {
    case 'not_imported':
      // Needs review is not imported either: it is listed with the new ones,
      // marked, so it is not missed.
      return state !== 'in_library'
    case 'review':
      return state === 'review'
    case 'in_library':
      return state === 'in_library'
    default:
      return true
  }
}

export function countSongs(songs: app.SunoSong[]): Record<LibraryFilter, number> {
  const out: Record<LibraryFilter, number> = {not_imported: 0, review: 0, in_library: 0, all: songs.length}
  for (const song of songs) {
    const state = songState(song)
    if (state === 'in_library') out.in_library++
    else out.not_imported++
    if (state === 'review') out.review++
  }
  return out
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
    if (!selected.has(song.clipId) || songState(song) === 'in_library') continue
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
