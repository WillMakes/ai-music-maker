import {describe, expect, it} from 'vitest'
import {app} from '../../wailsjs/go/models'
import {countSongs, importPlan, resolved, selectNew, shownBy, songState} from './sunoLibrary'

const track = (id: string, name: string, why: string[] = []) =>
  app.SunoMatchTrack.createFrom({trackId: id, trackName: name, albumId: 'al', albumName: 'Album', artistId: 'ar', artistName: 'Artist', hasTake: false, why})

const song = (clipId: string, state: string, extra: Partial<app.SunoLibraryMatch> = {}, importId = '') =>
  app.SunoSong.createFrom({
    clipId,
    title: clipId,
    importId,
    library: {state, by: '', note: '', tracks: [], candidates: [], hasAudio: false, imported: false, ...extra},
  })

const songs = [
  song('saved-take', 'in_library', {by: 'take', hasAudio: true}),
  song('made-here', 'in_library', {by: 'run'}),
  song('imported', 'in_library', {by: 'import'}, 'imp1'),
  song('new-1', 'new'),
  song('new-2', 'new'),
  song('maybe', 'review', {candidates: [track('t1', 'Static', ['title'])]}),
]

describe('Suno library filters', () => {
  it('counts each filter, review included in not imported', () => {
    expect(countSongs(songs)).toEqual({not_imported: 3, review: 1, in_library: 3, all: 6})
    expect(songs.filter((s) => shownBy(s, 'not_imported')).map((s) => s.clipId)).toEqual(['new-1', 'new-2', 'maybe'])
    expect(songs.filter((s) => shownBy(s, 'in_library')).length).toBe(3)
    expect(songs.filter((s) => shownBy(s, 'all')).length).toBe(6)
  })

  it('reads an older answer with only an import id as in the library', () => {
    const old = app.SunoSong.createFrom({clipId: 'x', title: 'x', importId: 'imp'})
    expect(songState(old)).toBe('in_library')
    expect(songState(app.SunoSong.createFrom({clipId: 'y', title: 'y', importId: ''}))).toBe('new')
  })
})

describe('Suno library selection', () => {
  it('never imports a song already in the library, even when it is selected', () => {
    const plan = importPlan(songs, new Set(['saved-take', 'imported', 'new-1']), 'all')
    expect(plan.chosen.map((s) => s.clipId)).toEqual(['new-1'])
    expect(plan.hidden).toBe(0)
  })

  it('keeps a selection the filter hides, but leaves it out of the import and says so', () => {
    const selected = new Set(['new-1', 'maybe'])
    const reviewOnly = importPlan(songs, selected, 'review')
    expect(reviewOnly.chosen.map((s) => s.clipId)).toEqual(['maybe'])
    expect(reviewOnly.hidden).toBe(1)
    expect(reviewOnly.review).toBe(1)
    // Back on the wider filter, both are there again.
    expect(importPlan(songs, selected, 'not_imported').chosen.map((s) => s.clipId)).toEqual(['new-1', 'maybe'])
    // Showing only the library hides both, and imports nothing.
    expect(importPlan(songs, selected, 'in_library')).toEqual({chosen: [], hidden: 2, review: 0})
  })

  it('selects all new adds the shown new songs to what is selected, never the ones to review', () => {
    const next = selectNew(songs, new Set(['maybe']), 'not_imported')
    expect([...next].sort()).toEqual(['maybe', 'new-1', 'new-2'])
    expect([...selectNew(songs, new Set(), 'review')]).toEqual([])
  })
})

describe('answering a review', () => {
  it('links, rejects down to the one that matches, and undoes', () => {
    const two = song('two', 'review', {candidates: [track('a', 'Afterimage', ['title', 'style']), track('b', 'Afterimage', ['title', 'style'])]})
    const linked = resolved(two, two.library.candidates[1], 'link')
    expect(linked.library.state).toBe('in_library')
    expect(linked.library.by).toBe('linked')
    expect(linked.library.tracks.map((t) => t.trackId)).toEqual(['b'])
    expect(songState(linked)).toBe('in_library')

    const one = resolved(two, two.library.candidates[0], 'reject')
    expect(one.library.state).toBe('in_library')
    expect(one.library.by).toBe('title_style')
    expect(one.library.tracks.map((t) => t.trackId)).toEqual(['b'])

    const weak = song('w', 'review', {candidates: [track('a', 'Static', ['title'])]})
    expect(resolved(weak, weak.library.candidates[0], 'reject').library.state).toBe('new')

    const undone = resolved(linked, linked.library.tracks[0], 'clear')
    expect(undone.library.state).toBe('review')
    expect(undone.library.candidates.map((t) => t.trackId)).toEqual(['b'])
  })
})
