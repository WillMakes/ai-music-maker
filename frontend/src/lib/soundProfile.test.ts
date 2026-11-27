import {describe, expect, it} from 'vitest'
import {app} from '../../wailsjs/go/models'
import {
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
} from './soundProfile'

const track = (artistId: string, albumId: string, albumName: string) => ({
  trackId: 't-' + albumId,
  trackName: '',
  albumId,
  albumName,
  artistId,
  artistName: '',
  at: '',
})
const imp = (id: string, tracks: ReturnType<typeof track>[] = []) =>
  app.SunoImport.createFrom({id, title: id, style: '', lyrics: '', tracks, madeFrom: []})

const tree = [
  {id: 'ar1', name: 'Lake House', albums: [{id: 'al1', name: 'Back Catalogue'}, {id: 'al2', name: 'Night'}]},
  {id: 'ar2', name: 'Other', albums: [{id: 'al3', name: 'Theirs'}]},
]

describe('suggestSetup', () => {
  it('picks the artist most songs are on and one group per album of theirs', () => {
    const s = suggestSetup(
      [
        imp('a', [track('ar1', 'al1', 'Back Catalogue')]),
        imp('b', [track('ar1', 'al2', 'Night'), track('ar2', 'al3', 'Theirs')]),
        imp('c', [track('ar1', 'al1', 'Back Catalogue')]),
        imp('d'),
      ],
      tree,
      true,
    )
    expect(s.artistId).toBe('ar1')
    expect(s.name).toBe('Lake House — sound profile')
    expect(s.groups).toEqual([
      {key: 'album-al1', name: 'Back Catalogue', albumId: 'al1'},
      {key: 'album-al2', name: 'Night', albumId: 'al2'},
    ])
    // The other artist's album is not a group; an unplaced song informs the base.
    expect(s.songs.map((x) => x.group)).toEqual(['album-al1', 'album-al2', 'album-al1', ''])
    expect(s.useModel).toBe(true)
  })

  it('suggests a new artist when the songs are on no album', () => {
    const s = suggestSetup([imp('a'), imp('b')], tree, false)
    expect(s.artistId).toBe('')
    expect(s.groups).toEqual([])
    expect(s.useModel).toBe(false)
    expect(setupProblem(s)).toBe('Choose the artist, or name a new one.')
    expect(setupProblem({...s, artistName: 'New One'})).toBe('')
  })
})

describe('setup rules', () => {
  const base = {name: 'P', artistId: '', artistName: 'New', useModel: false}
  it('needs songs, and a name for every album with songs', () => {
    expect(setupProblem({...base, groups: [], songs: []})).toMatch(/at least one/)
    expect(
      setupProblem({...base, groups: [{key: 'g', name: ' ', albumId: ''}], songs: [{importId: 'a', group: 'g'}]}),
    ).toMatch(/needs a name/)
    // An unnamed album nobody is in is not a problem; it is left out.
    expect(
      setupProblem({...base, groups: [{key: 'g', name: '', albumId: ''}], songs: [{importId: 'a', group: ''}]}),
    ).toBe('')
  })

  it('builds the request without empty albums or a stray new-artist name', () => {
    const req = buildRequest({
      name: ' Profile ',
      artistId: 'ar1',
      artistName: 'ignored',
      useModel: true,
      groups: [
        {key: 'g1', name: ' Night ', albumId: ''},
        {key: 'g2', name: 'Empty', albumId: ''},
      ],
      songs: [
        {importId: 'a', group: 'g1'},
        {importId: 'b', group: ''},
      ],
    })
    expect(req.name).toBe('Profile')
    expect(req.artistId).toBe('ar1')
    expect(req.artistName).toBe('')
    expect(req.groups).toEqual([{key: 'g1', name: 'Night', albumId: ''}])
    expect(req.songs).toEqual([
      {importId: 'a', group: 'g1'},
      {importId: 'b', group: ''},
    ])
    expect(req.useModel).toBe(true)
    expect(req.parentId).toBe('')
  })

  it('hands out group keys that are not taken', () => {
    expect(nextGroupKey([{key: 'new-2', name: '', albumId: ''}])).toBe('new-3')
    expect(nextGroupKey([])).toBe('new-1')
  })
})

describe('drafts and versions', () => {
  const profile = app.SoundProfile.createFrom({
    albums: [{key: 'g1'}, {key: 'g2'}],
    draft: {baseStyle: 'base', albums: [{key: 'g1', style: 'one'}]},
  })
  it('compares and rebuilds drafts album by album', () => {
    const t = draftText(profile.draft)
    expect(sameText(t, {baseStyle: 'base', albums: {g1: 'one', g2: ''}})).toBe(true)
    expect(sameText(t, {baseStyle: 'base', albums: {g1: 'two'}})).toBe(false)
    expect(toDraft({baseStyle: 'b', albums: {g2: 'x'}}, profile).albums).toEqual([
      {key: 'g1', style: ''},
      {key: 'g2', style: 'x'},
    ])
  })

  it('lists the latest version of each profile, and every version of one', () => {
    const s = (id: string, rootId: string, version: number, createdAt: string) =>
      app.SoundProfileSummary.createFrom({id, rootId, version, createdAt})
    const all = [s('p2', 'p1', 2, '2026-11-27T02'), s('p1', 'p1', 1, '2026-11-27T01'), s('q1', 'q1', 1, '2026-11-27T03')]
    expect(latestVersions(all).map((p) => p.id)).toEqual(['q1', 'p2'])
    expect(versionsOf(all, 'p1').map((p) => p.version)).toEqual([1, 2])
  })

  it('keeps measured, prompt and model lines apart', () => {
    const groups = byKind([
      {kind: 'interpretation', text: 'i', cites: []},
      {kind: 'measured', text: 'm', cites: []},
      {kind: 'prompt', text: 'p', cites: []},
    ] as app.Observation[])
    expect(groups.map((g) => g.kind)).toEqual(['measured', 'prompt', 'interpretation'])
  })
})
