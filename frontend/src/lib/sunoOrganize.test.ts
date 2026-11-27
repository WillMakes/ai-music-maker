import {describe, expect, it} from 'vitest'
import {app} from '../../wailsjs/go/models'
import {buildPlan, checkDraft, editedFields, initialRows, suggestAlbumName, summarize, type DestinationDraft} from './sunoOrganize'

const imp = (id: string, title: string, extra: Partial<app.SunoImport> = {}) =>
  app.SunoImport.createFrom({
    id,
    clipId: id + '-clip',
    title,
    style: 'style of ' + title,
    lyrics: 'words of ' + title,
    coverFile: '',
    tracks: [],
    madeFrom: [],
    ...extra,
  })

const tree = [
  app.LibraryArtist.createFrom({
    id: 'ar1',
    name: 'Lake House',
    albums: [{id: 'al1', name: 'Back Catalogue', trackCount: 1, updatedAt: '', artworkUrl: ''}],
  }),
]

const dest = (patch: Partial<DestinationDraft>): DestinationDraft => ({
  key: 'd1',
  kind: 'new',
  artistId: '',
  artistName: '',
  albumId: '',
  albumName: '',
  ...patch,
})

describe('suggestAlbumName', () => {
  it('uses the Suno collection, then a single, then the day', () => {
    expect(suggestAlbumName([imp('a', 'One'), imp('b', 'Two')], 'Deep Vibes').name).toBe('Deep Vibes')
    expect(suggestAlbumName([imp('a', 'One')]).name).toBe('One')
    const day = suggestAlbumName([imp('a', 'One'), imp('b', 'Two')], '', new Date(2026, 10, 27))
    expect(day.name).toMatch(/^From Suno, /)
    expect(day.name).toMatch(/2026/)
    expect(day.why).toMatch(/day/)
  })
})

describe('buildPlan', () => {
  it('sends only edits that change Suno’s words, and only used destinations', () => {
    const a = imp('a', 'Sauna Smok', {coverFile: 'a.jpg'})
    const b = imp('b', 'Long Day')
    const byId = new Map([
      ['a', a],
      ['b', b],
    ])
    const rows = initialRows([a, b], 'd1')
    rows[0].title = 'Sauna Smoke'
    rows[1].destination = ''
    const plan = buildPlan(
      [dest({artistName: ' New Artist ', albumName: ' Album '}), dest({key: 'd2', kind: 'existing', albumId: 'al1'})],
      rows,
      byId,
      true,
    )
    expect(plan.keepInSource).toBe(true)
    expect(plan.destinations).toHaveLength(1)
    expect(plan.destinations[0]).toMatchObject({key: 'd1', artistName: 'New Artist', albumName: 'Album', coverImportId: 'a'})
    expect(plan.assignments[0].edits).toEqual({title: 'Sauna Smoke'})
    expect(plan.assignments[1]).toMatchObject({importId: 'b', destination: '', edits: {}})
  })

  it('marks the holding destination as the source', () => {
    const a = imp('a', 'One')
    const plan = buildPlan([dest({kind: 'source'})], initialRows([a], 'd1'), new Map([['a', a]]), false)
    expect(plan.destinations[0]).toMatchObject({key: 'd1', source: true})
  })
})

describe('checkDraft', () => {
  it('asks for missing names and says when a name is taken', () => {
    const a = imp('a', 'One')
    const byId = new Map([['a', a]])
    const rows = initialRows([a], 'd1')
    expect(checkDraft([dest({})], rows, byId, tree).problems).toEqual([
      'Name each new album.',
      'Choose or name the artist for each new album.',
    ])
    const taken = checkDraft([dest({artistName: 'lake house', albumName: 'BACK CATALOGUE'})], rows, byId, tree)
    expect(taken.problems).toEqual([])
    expect(taken.notes.join(' ')).toMatch(/artist called “Lake House” exists/)
    expect(taken.notes.join(' ')).toMatch(/already has an album called “Back Catalogue”/)
  })

  it('says how many songs are on the chosen album already', () => {
    const a = imp('a', 'One', {tracks: [app.SunoImportTrack.createFrom({albumId: 'al1'})]})
    const check = checkDraft([dest({kind: 'existing', albumId: 'al1'})], initialRows([a], 'd1'), new Map([['a', a]]), tree)
    expect(check.notes).toContain('1 song is on the chosen album already and will be skipped, not added twice.')
  })

  it('needs at least one song sent somewhere', () => {
    const a = imp('a', 'One')
    expect(checkDraft([dest({})], initialRows([a], ''), new Map([['a', a]]), tree).problems).toEqual([
      'Send at least one song somewhere.',
    ])
  })
})

describe('editedFields and summarize', () => {
  it('names what differs, ignoring whitespace around a title', () => {
    const a = imp('a', 'One')
    const [row] = initialRows([a])
    expect(editedFields({...row, title: ' One '}, a)).toEqual([])
    expect(editedFields({...row, lyrics: 'x', prompt: 'y'}, a)).toEqual(['prompt', 'lyrics'])
  })

  it('counts songs per destination and the unassigned', () => {
    const rows = initialRows([imp('a', 'One'), imp('b', 'Two'), imp('c', 'Three')], 'd1')
    rows[2].destination = ''
    expect(summarize([dest({artistId: 'ar1', albumName: 'Next'})], rows, tree)).toEqual([
      '2 → Lake House — Next (new)',
      '1 left unassigned',
    ])
  })
})
