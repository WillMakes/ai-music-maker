import {app} from '../../wailsjs/go/models'

/**
 * What the producer has opened lately, for the rail and Home to lead with.
 *
 * The rail used to list every artist and every playlist, which is fine at ten
 * and a wall at two hundred. It now shows a handful, and the handful should be
 * the ones in use — so every artist or playlist page opened is written down
 * here, newest first, and the rest of a short list is filled from whatever was
 * worked on most recently. Opened rather than played: a page open is the one
 * signal every record has, including the ones with nothing to play yet.
 */
export type RecentKind = 'artist' | 'playlist'

export interface RecentItem {
  kind: RecentKind
  id: string
}

/** How many the setting keeps. Well over the rail's handful, so a record
 * dropping off the rail is still ranked by when it was opened. */
export const RECENT_KEEP = 30

/** How many of each the rail shows before "All artists" / "All playlists". */
export const RAIL_HANDFUL = 5

/** The list with one item moved (or added) to the front, capped. */
export function touchRecent(list: RecentItem[], item: RecentItem): RecentItem[] {
  const rest = list.filter((one) => !(one.kind === item.kind && one.id === item.id))
  return [item, ...rest].slice(0, RECENT_KEEP)
}

/** The stored list read back; anything that is not a list of items is none. */
export function parseRecent(raw: string | null): RecentItem[] {
  if (!raw) return []
  try {
    const parsed: unknown = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    return parsed
      .filter(
        (one): one is RecentItem =>
          !!one &&
          typeof one === 'object' &&
          (one.kind === 'artist' || one.kind === 'playlist') &&
          typeof one.id === 'string' &&
          one.id !== '',
      )
      .map((one) => ({kind: one.kind, id: one.id}))
      .slice(0, RECENT_KEEP)
  } catch {
    return []
  }
}

/** An artist's last touch: the newest of their albums' updates. */
export function artistUpdatedAt(artist: app.LibraryArtist): string {
  return artist.albums.reduce(
    (newest, album) => ((album.updatedAt || '') > newest ? album.updatedAt : newest),
    '',
  )
}

/**
 * Items in "most recently used" order: the ones opened lately first, newest
 * first, then the rest by their own last change, newest first. Ties keep the
 * input order, so two never-touched records stay where the backend put them.
 */
export function byRecent<T extends {id: string}>(
  items: T[],
  kind: RecentKind,
  recent: RecentItem[],
  updatedAt: (item: T) => string,
): T[] {
  const rank = new Map<string, number>()
  recent
    .filter((one) => one.kind === kind)
    .forEach((one, i) => {
      if (!rank.has(one.id)) rank.set(one.id, i)
    })
  return items
    .map((item, index) => ({item, index}))
    .sort((a, b) => {
      const ra = rank.get(a.item.id)
      const rb = rank.get(b.item.id)
      if (ra !== undefined || rb !== undefined) {
        if (ra === undefined) return 1
        if (rb === undefined) return -1
        return ra - rb
      }
      const byTime = (updatedAt(b.item) || '').localeCompare(updatedAt(a.item) || '')
      return byTime !== 0 ? byTime : a.index - b.index
    })
    .map(({item}) => item)
}

/** The artists, most recently used first. */
export const recentArtists = (tree: app.LibraryArtist[], recent: RecentItem[]) =>
  byRecent(tree, 'artist', recent, artistUpdatedAt)

/** The playlists, most recently used first. */
export const recentPlaylists = (playlists: app.SavedPlaylist[], recent: RecentItem[]) =>
  byRecent(playlists, 'playlist', recent, (playlist) => playlist.updatedAt)

/** Two or so letters standing in for a missing cover: "Cassette Motel" → "CM". */
export function initials(name: string): string {
  const words = name.trim().split(/\s+/).filter(Boolean)
  if (words.length === 0) return '♪'
  const letters =
    words.length === 1 ? Array.from(words[0]).slice(0, 2) : words.slice(0, 2).map((w) => Array.from(w)[0])
  return letters.join('').toUpperCase()
}
