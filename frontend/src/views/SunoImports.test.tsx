import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest'
import {cleanup, fireEvent, render, screen, waitFor, within} from '@testing-library/react'
import {app} from '../../wailsjs/go/models'

const bindings = vi.hoisted(() => ({
  GetMCPServer: vi.fn(),
  ListSunoCollections: vi.fn(),
  BrowseSunoLibrary: vi.fn(),
  GetSunoAccount: vi.fn(),
  ImportSunoSongs: vi.fn(),
  CancelSunoImport: vi.fn(),
  ListSunoImports: vi.fn(),
  AssignSunoImport: vi.fn(),
  OrganizeSunoImports: vi.fn(),
  LibraryTree: vi.fn(),
  OpenURL: vi.fn(),
  ResolveSunoSongMatch: vi.fn(),
}))
vi.mock('../../wailsjs/go/app/App', () => bindings)
vi.mock('../../wailsjs/runtime/runtime', () => ({EventsOn: () => () => {}}))

import {LibraryProvider} from '../library/LibraryProvider'
import {SunoImports} from './SunoImports'
import {SunoImportCard} from './Dashboard'

const song = (clipId: string, title: string, importId = '') =>
  app.SunoSong.createFrom({clipId, title, style: 'style ' + title, seconds: 60, createdAt: '', songUrl: '', coverUrl: '', importId})

const imp = (id: string, title: string, onAlbum = false) =>
  app.SunoImport.createFrom({
    id,
    clipId: id + '-clip',
    title,
    style: 'style ' + title,
    lyrics: '',
    madeFrom: [],
    audioState: 'none',
    songUrl: '',
    tracks: onAlbum ? [{trackId: 't', albumId: 'al1', albumName: 'Back Catalogue', artistId: 'ar1', artistName: 'Lake House'}] : [],
  })

function page(initialTab?: string) {
  render(
    <LibraryProvider>
      <SunoImports initialTab={initialTab} onOpenAlbum={vi.fn()} onOpenArtist={vi.fn()} />
    </LibraryProvider>,
  )
}

beforeEach(() => {
  Object.values(bindings).forEach((fn) => fn.mockReset())
  bindings.GetMCPServer.mockResolvedValue({state: 'connected'})
  bindings.ListSunoCollections.mockResolvedValue({
    workspaces: [],
    playlists: [{id: 'pl-1', name: 'Deep Vibes Vol 1.', count: 2}],
  })
  bindings.BrowseSunoLibrary.mockResolvedValue({songs: [song('c1', 'One'), song('c2', 'Two')], nextCursor: '', tool: 'library-list'})
  bindings.GetSunoAccount.mockResolvedValue({reported: true, downloadCreditsRemaining: 7, plan: 'Pro'})
  bindings.LibraryTree.mockResolvedValue([])
  bindings.ListSunoImports.mockResolvedValue([])
})
afterEach(cleanup)

describe('Suno imports page', () => {
  it('imports, then goes straight to review with the songs that came in, named for the playlist', async () => {
    let finish: (r: app.SunoImportReport) => void = () => {}
    bindings.ImportSunoSongs.mockReturnValue(new Promise((resolve) => (finish = resolve)))
    bindings.ListSunoImports.mockResolvedValue([imp('i1', 'One')])
    page()

    await screen.findByRole('option', {name: 'Playlist: Deep Vibes Vol 1. (2)'})
    fireEvent.change(screen.getByLabelText('From'), {target: {value: 'pl:pl-1'}})
    await waitFor(() => expect(bindings.BrowseSunoLibrary).toHaveBeenCalledTimes(2))
    fireEvent.click(await screen.findByLabelText('Select One'))
    fireEvent.click(screen.getByLabelText('Select Two'))
    fireEvent.click(screen.getByRole('button', {name: 'Import 2 songs'}))
    const dialog = screen.getByRole('dialog')
    fireEvent.click(within(dialog).getByRole('button', {name: 'Import'}))

    // While it runs, it can be stopped.
    fireEvent.click(await within(dialog).findByRole('button', {name: 'Stop'}))
    expect(bindings.CancelSunoImport).toHaveBeenCalled()
    expect(within(dialog).getByRole('button', {name: 'Stopping…'})).toHaveProperty('disabled', true)

    finish(
      app.SunoImportReport.createFrom({
        items: [
          {clipId: 'c1', importId: 'i1', title: 'One', outcome: 'imported', message: 'Imported.'},
          {clipId: 'c2', importId: '', title: 'Two', outcome: 'stopped', message: 'Stopped before this song was imported.'},
        ],
        imported: 1,
        stopped: 1,
      }),
    )
    expect(await within(dialog).findByText(/1 stopped before import/)).toBeTruthy()
    expect(within(dialog).getByText('Stopped')).toBeTruthy()
    // No album was chosen in the import itself any more.
    expect(bindings.ImportSunoSongs.mock.calls[0][1].albumId).toBe('')

    fireEvent.click(within(dialog).getByRole('button', {name: 'Review and assign 1 song'}))
    expect(await screen.findByText('Review and assign 1 song')).toBeTruthy()
    expect(screen.getByLabelText("New album's name")).toHaveProperty('value', 'Deep Vibes Vol 1.')
  })

  it('cancels an import before it starts without importing', async () => {
    page()
    fireEvent.click(await screen.findByLabelText('Select One'))
    fireEvent.click(screen.getByRole('button', {name: 'Import 1 song'}))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', {name: 'Cancel'}))
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(bindings.ImportSunoSongs).not.toHaveBeenCalled()
  })

  it('selects the imported songs not on an album and reviews them', async () => {
    bindings.ListSunoImports.mockResolvedValue([imp('i1', 'One'), imp('i2', 'Two', true), imp('i3', 'Three')])
    page('imported')

    fireEvent.click(await screen.findByRole('button', {name: 'Select all not on an album (2)'}))
    fireEvent.change(screen.getByLabelText('Show'), {target: {value: 'unassigned'}})
    expect(screen.queryByLabelText('Select Two')).toBeNull()
    fireEvent.click(screen.getByRole('button', {name: 'Review and assign 2 songs'}))
    expect(await screen.findByText('Review and assign 2 songs', {selector: 'h2'})).toBeTruthy()
    expect(screen.getByLabelText('Song One')).toBeTruthy()
    expect(screen.getByLabelText('Song Three')).toBeTruthy()

    // Back returns to the list, with nothing written.
    fireEvent.click(screen.getByRole('button', {name: 'Back'}))
    expect(await screen.findByRole('button', {name: /Select all not on an album/})).toBeTruthy()
    expect(bindings.OrganizeSunoImports).not.toHaveBeenCalled()
  })

  it('says what to do when nothing is imported or Suno is not connected', async () => {
    page('imported')
    expect(await screen.findByText('Nothing imported yet')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', {name: 'Browse your Suno library'}))
    expect(await screen.findByLabelText('Search titles and styles')).toBeTruthy()
    cleanup()

    bindings.GetMCPServer.mockResolvedValue({state: 'disconnected'})
    page()
    expect(await screen.findByText('Suno is not connected')).toBeTruthy()
    cleanup()

    bindings.GetMCPServer.mockResolvedValue({state: 'connected'})
    bindings.BrowseSunoLibrary.mockResolvedValue({songs: [], nextCursor: '', tool: 'library-list'})
    page()
    expect(await screen.findByText(/Your Suno library has no songs yet/)).toBeTruthy()
  })
})

const onTrack = (id: string, name: string, why: string[] = []) => ({
  trackId: id,
  trackName: name,
  albumId: 'al1',
  albumName: 'Season 3',
  artistId: 'ar1',
  artistName: 'Cassette Motel',
  hasTake: false,
  why,
})

const matched = (clipId: string, title: string, library: Record<string, unknown>, importId = '') =>
  app.SunoSong.createFrom({
    clipId,
    title,
    style: 'style ' + title,
    seconds: 60,
    createdAt: '',
    songUrl: '',
    coverUrl: '',
    importId,
    library: {by: '', note: '', tracks: [], candidates: [], hasAudio: false, imported: false, ...library},
  })

describe('Suno library: what is here already', () => {
  beforeEach(() => {
    bindings.BrowseSunoLibrary.mockResolvedValue({
      songs: [
        matched('c-take', 'Made Here', {state: 'in_library', by: 'take', hasAudio: true, note: 'Saved as a take on Made Here — Season 3.', tracks: [onTrack('t1', 'Made Here')]}),
        matched('c-imp', 'Imported Before', {state: 'in_library', by: 'import', imported: true, note: 'Imported, not on an album yet. Its audio is not downloaded here.'}, 'imp1'),
        matched('c-new1', 'Fresh One', {state: 'new'}),
        matched('c-new2', 'Fresh Two', {state: 'new'}),
        matched('c-rev', 'Static', {state: 'review', note: 'A track has this title, but neither its style prompt nor a take’s length matches this song.', candidates: [onTrack('t2', 'Static', ['title'])]}),
      ],
      nextCursor: '',
      tool: 'library-list',
    })
    bindings.ResolveSunoSongMatch.mockResolvedValue(undefined)
  })

  it('starts on the songs not imported yet, with counts for every filter', async () => {
    page()
    expect(await screen.findByLabelText('Select Fresh One')).toBeTruthy()
    expect(screen.getByRole('option', {name: 'Not imported yet (3)'})).toBeTruthy()
    expect(screen.getByRole('option', {name: 'Needs review (1)'})).toBeTruthy()
    expect(screen.getByRole('option', {name: 'Already in library (2)'})).toBeTruthy()
    expect(screen.getByRole('option', {name: 'All (5)'})).toBeTruthy()
    expect(screen.queryByLabelText('Select Made Here')).toBeNull()
    expect(screen.getByText('Needs review')).toBeTruthy()

    // Under All, a song already here says so and cannot be chosen.
    fireEvent.change(screen.getByLabelText('Show'), {target: {value: 'all'}})
    const saved = screen.getByLabelText('Select Made Here')
    expect(saved).toHaveProperty('disabled', true)
    expect(screen.getByLabelText('Select Imported Before')).toHaveProperty('disabled', true)
    expect(screen.getAllByText('In library')).toHaveLength(1)
    // The import is named as one; the tab of that name is the other match.
    expect(screen.getAllByText('Imported')).toHaveLength(2)
    expect(screen.getByText('Saved as a take on Made Here — Season 3.')).toBeTruthy()
    expect(screen.getByText('Audio not downloaded')).toBeTruthy()
    fireEvent.click(saved)
    expect(screen.getByRole('button', {name: 'Import'})).toHaveProperty('disabled', true)
  })

  it('keeps selections across filters, imports only what is shown, and never what is here', async () => {
    page()
    fireEvent.click(await screen.findByLabelText('Select Fresh One'))
    fireEvent.click(screen.getByLabelText('Select Static'))
    expect(screen.getByText(/1 of the songs to import needs review/)).toBeTruthy()

    fireEvent.change(screen.getByLabelText('Show'), {target: {value: 'in_library'}})
    expect(screen.getByRole('button', {name: 'Import'})).toHaveProperty('disabled', true)
    expect(screen.getByText(/2 selected songs are hidden by this filter/)).toBeTruthy()

    fireEvent.change(screen.getByLabelText('Show'), {target: {value: 'review'}})
    expect(screen.getByRole('button', {name: 'Import 1 song'})).toBeTruthy()
    expect(screen.getByText(/1 selected song is hidden/)).toBeTruthy()

    fireEvent.change(screen.getByLabelText('Show'), {target: {value: 'not_imported'}})
    expect(screen.getByLabelText('Select Fresh One')).toHaveProperty('checked', true)
    expect(screen.getByLabelText('Select Static')).toHaveProperty('checked', true)
    fireEvent.click(screen.getByRole('button', {name: 'Select all new'}))
    fireEvent.click(screen.getByRole('button', {name: 'Import 3 songs'}))
    bindings.ImportSunoSongs.mockResolvedValue(app.SunoImportReport.createFrom({items: []}))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', {name: 'Import'}))
    await waitFor(() => expect(bindings.ImportSunoSongs).toHaveBeenCalled())
    expect(bindings.ImportSunoSongs.mock.calls[0][0]).toEqual(['c-new1', 'c-new2', 'c-rev'])
  })

  it('settles a review by naming the track, which takes it out of the import', async () => {
    page()
    fireEvent.click(await screen.findByLabelText('Select Static'))
    expect(screen.getByRole('button', {name: 'Import 1 song'})).toBeTruthy()
    fireEvent.click(screen.getByRole('button', {name: 'Static is Cassette Motel — Season 3 — Static'}))
    await waitFor(() => expect(bindings.ResolveSunoSongMatch).toHaveBeenCalledWith('c-rev', 't2', 'link'))
    // It is in the library now, so the filter of what is left drops it.
    await waitFor(() => expect(screen.queryByLabelText('Select Static')).toBeNull())
    expect(screen.getByRole('option', {name: 'Already in library (3)'})).toBeTruthy()
    expect(screen.getByRole('button', {name: 'Import'})).toHaveProperty('disabled', true)

    // Undone from the library view, it is back to review.
    fireEvent.change(screen.getByLabelText('Show'), {target: {value: 'in_library'}})
    fireEvent.click(screen.getByRole('button', {name: 'Undo match to Static'}))
    await waitFor(() => expect(bindings.ResolveSunoSongMatch).toHaveBeenLastCalledWith('c-rev', 't2', 'clear'))
    expect(await screen.findByRole('option', {name: 'Needs review (1)'})).toBeTruthy()
  })
})

describe('Home page Suno card', () => {
  it('is always there, and goes to the waiting songs when there are any', () => {
    const onGo = vi.fn()
    render(<SunoImportCard unassigned={0} onGo={onGo} />)
    expect(screen.queryByRole('button', {name: 'Review and assign'})).toBeNull()
    fireEvent.click(screen.getByRole('button', {name: 'Import from Suno'}))
    expect(onGo).toHaveBeenCalledWith({view: 'suno-imports'})
    cleanup()

    render(<SunoImportCard unassigned={3} onGo={onGo} />)
    expect(screen.getByText('3 imported songs are not on an album yet.')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', {name: 'Review and assign'}))
    expect(onGo).toHaveBeenLastCalledWith({view: 'suno-imports', tab: 'imported'})
  })
})

describe('Suno library: the whole library, never one page of it', () => {
  // The producer's library on 2026-11-27: the first page Suno answers is all
  // songs already here (24 of 24), and the songs left to import come later.
  const here = (n: number) =>
    Array.from({length: n}, (_, i) =>
      matched(`c-here-${i}`, `Here ${i}`, {state: 'in_library', by: 'take', hasAudio: true, tracks: [onTrack('t' + i, `Here ${i}`)]}),
    )

  it('reads on past a first page of songs already here, and counts all of them', async () => {
    bindings.BrowseSunoLibrary.mockImplementation(async (q: app.SunoBrowseQuery) =>
      q.cursor === ''
        ? {songs: here(24), nextCursor: 'p2', tool: 'library-list'}
        : q.cursor === 'p2'
          ? {
              songs: [
                matched('c-late', 'Made On Suno', {state: 'new'}),
                matched('c-wait', 'Still Making', {state: 'unavailable', note: 'Suno has not finished this song yet (it is streaming) — it can be imported once it is.'}),
              ],
              nextCursor: '',
              tool: 'library-list',
            }
          : Promise.reject(new Error('unexpected cursor ' + q.cursor)),
    )
    page()
    expect(await screen.findByLabelText('Select Made On Suno')).toBeTruthy()
    expect(await screen.findByText('All 26 songs in your Suno library read.')).toBeTruthy()
    expect(bindings.BrowseSunoLibrary).toHaveBeenCalledTimes(2)
    expect(bindings.BrowseSunoLibrary.mock.calls[0][0].limit).toBe(50)
    expect(screen.queryByText(/in your library already/)).toBeNull()
    expect(screen.getByRole('option', {name: 'Ready to import (1)'})).toBeTruthy()
    expect(screen.getByRole('option', {name: 'Already in library (24)'})).toBeTruthy()
    expect(screen.getByRole('option', {name: 'Unavailable (no audio yet) (1)'})).toBeTruthy()

    // A song Suno has not finished is shown, said why, and cannot be chosen.
    fireEvent.change(screen.getByLabelText('Show'), {target: {value: 'unavailable'}})
    expect(screen.getByLabelText('Select Still Making')).toHaveProperty('disabled', true)
    expect(screen.getByText('Unavailable')).toBeTruthy()
    expect(screen.getByText(/it is streaming/)).toBeTruthy()
  })

  it('says a read that failed part way is incomplete, and carries on from where it stopped', async () => {
    let fail = true
    bindings.BrowseSunoLibrary.mockImplementation(async (q: app.SunoBrowseQuery) => {
      if (q.cursor === '') return {songs: here(24), nextCursor: 'p2', tool: 'library-list'}
      if (fail) throw new Error('Suno is rate limiting this account.')
      return {songs: [matched('c-late', 'Made On Suno', {state: 'new'})], nextCursor: '', tool: 'library-list'}
    })
    page()
    const alert = await screen.findByRole('alert')
    expect(alert.textContent).toMatch(/Suno stopped answering after 24 songs: Suno is rate limiting this account\..*incomplete/)
    // Never "everything is here": the counts are floors, and say so.
    expect(screen.queryByText(/in your library already/)).toBeNull()
    expect(screen.getByText(/None of the 24 songs read so far/)).toBeTruthy()
    expect(screen.getByRole('option', {name: 'Not imported yet (0+)'})).toBeTruthy()

    fail = false
    fireEvent.click(within(alert).getByRole('button', {name: 'Try the rest again'}))
    expect(await screen.findByLabelText('Select Made On Suno')).toBeTruthy()
    expect(bindings.BrowseSunoLibrary.mock.lastCall?.[0].cursor).toBe('p2')
    expect(await screen.findByText('All 25 songs in your Suno library read.')).toBeTruthy()
  })

  it('says when the library could not be read at all, rather than that it is empty', async () => {
    bindings.BrowseSunoLibrary.mockRejectedValue(new Error("Suno's library-list answer had no song list in it"))
    page()
    expect((await screen.findByRole('alert')).textContent).toMatch(/could not be read: Suno's library-list answer had no song list/)
    expect(screen.queryByText(/has no songs yet/)).toBeNull()
  })

  it('tells the imported list apart from the Suno library', async () => {
    bindings.ListSunoImports.mockResolvedValue([imp('i1', 'One'), imp('i2', 'Two')])
    page('imported')
    expect(await screen.findByText(/Songs made here, or recorded off Suno onto a track, are already on their tracks/)).toBeTruthy()
    fireEvent.click(screen.getByRole('button', {name: 'See every song in your Suno library'}))
    expect(await screen.findByLabelText('Search titles and styles')).toBeTruthy()
  })
})
