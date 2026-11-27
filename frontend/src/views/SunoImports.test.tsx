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
