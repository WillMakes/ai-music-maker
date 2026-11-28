import {describe, expect, it} from 'vitest'
import {
  RECENT_KEEP,
  byRecent,
  initials,
  parseRecent,
  recentArtists,
  recentPlaylists,
  touchRecent,
} from './recent'
import {app} from '../../wailsjs/go/models'

const artist = (id: string, updated: string[]) =>
  app.LibraryArtist.createFrom({
    id,
    name: id,
    albums: updated.map((at, i) => ({id: id + '-al' + i, name: 'A' + i, trackCount: 1, updatedAt: at, artworkUrl: ''})),
  })

describe('touchRecent', () => {
  it('moves an item to the front without duplicating it', () => {
    const list = [
      {kind: 'artist' as const, id: 'a'},
      {kind: 'playlist' as const, id: 'p'},
      {kind: 'artist' as const, id: 'b'},
    ]
    expect(touchRecent(list, {kind: 'artist', id: 'b'})).toEqual([
      {kind: 'artist', id: 'b'},
      {kind: 'artist', id: 'a'},
      {kind: 'playlist', id: 'p'},
    ])
  })
  it('keeps an artist and a playlist with the same id apart', () => {
    const list = touchRecent([{kind: 'artist', id: 'x'}], {kind: 'playlist', id: 'x'})
    expect(list).toHaveLength(2)
  })
  it('is capped', () => {
    let list = parseRecent(null)
    for (let i = 0; i < RECENT_KEEP + 10; i++) list = touchRecent(list, {kind: 'artist', id: 'a' + i})
    expect(list).toHaveLength(RECENT_KEEP)
    expect(list[0].id).toBe('a' + (RECENT_KEEP + 9))
  })
})

describe('parseRecent', () => {
  it('reads back what was written and drops anything else', () => {
    expect(parseRecent('[{"kind":"artist","id":"a"},{"kind":"album","id":"b"},{"id":"c"},"x",{"kind":"playlist","id":""}]')).toEqual([
      {kind: 'artist', id: 'a'},
    ])
    expect(parseRecent('not json')).toEqual([])
    expect(parseRecent('{"kind":"artist"}')).toEqual([])
  })
})

describe('byRecent', () => {
  it('puts opened records first, newest first, then the rest by last change', () => {
    const tree = [
      artist('old', ['2026-01-01']),
      artist('fresh', ['2026-03-01', '2026-02-01']),
      artist('mid', ['2026-02-15']),
      artist('opened', ['2025-01-01']),
      artist('never', []),
    ]
    const recent = [
      {kind: 'artist' as const, id: 'opened'},
      {kind: 'playlist' as const, id: 'mid'},
    ]
    expect(recentArtists(tree, recent).map((a) => a.id)).toEqual(['opened', 'fresh', 'mid', 'old', 'never'])
  })
  it('keeps the input order for ties', () => {
    const items = [{id: 'b'}, {id: 'a'}, {id: 'c'}]
    expect(byRecent(items, 'artist', [], () => '').map((i) => i.id)).toEqual(['b', 'a', 'c'])
  })
  it('orders playlists by their own update when none was opened', () => {
    const pl = (id: string, updatedAt: string) =>
      app.SavedPlaylist.createFrom({id, name: id, trackCount: 0, entries: [], updatedAt})
    const got = recentPlaylists([pl('a', '2026-01-01'), pl('b', '2026-05-01')], [{kind: 'playlist', id: 'a'}])
    expect(got.map((p) => p.id)).toEqual(['a', 'b'])
    expect(recentPlaylists([pl('a', '2026-01-01'), pl('b', '2026-05-01')], []).map((p) => p.id)).toEqual(['b', 'a'])
  })
})

describe('initials', () => {
  it('takes two letters for a missing cover', () => {
    expect(initials('Cassette Motel')).toBe('CM')
    expect(initials('primlocked')).toBe('PR')
    expect(initials('  the long quiet night ')).toBe('TL')
    expect(initials('')).toBe('♪')
  })
})
