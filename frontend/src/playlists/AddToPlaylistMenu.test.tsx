import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest'
import {cleanup, fireEvent, render, screen, waitFor} from '@testing-library/react'

const bindings = vi.hoisted(() => ({
  ListPlaylists: vi.fn(),
  AddToPlaylist: vi.fn(),
  SavePlaylist: vi.fn(),
  AddCollectionToPlaylist: vi.fn(),
  NewPlaylistFromCollection: vi.fn(),
}))
vi.mock('../../wailsjs/go/app/App', () => bindings)
vi.mock('../../wailsjs/runtime/runtime', () => ({EventsOn: () => () => {}}))

import {PlaylistsProvider} from './PlaylistsProvider'
import {AddToPlaylistMenu, type PlaylistCollection} from './AddToPlaylistMenu'
import {collectionAddMessage} from '../lib/playlistAdd'

const playlists = [
  {id: 'pl1', name: 'Late drive', trackCount: 2, entries: [], createdAt: '', updatedAt: ''},
  {id: 'pl2', name: 'Ambient', trackCount: 0, entries: [], createdAt: '', updatedAt: ''},
]
const album: PlaylistCollection = {kind: 'album', id: 'al1', name: 'Night Drive', trackCount: 3}
const artist: PlaylistCollection = {kind: 'artist', id: 'ar1', name: 'Cassette Motel', trackCount: 5}

const result = (name: string, added: number, alreadyThere: number, subject = 'Night Drive') => ({
  playlist: {id: 'plX', name, trackCount: added + alreadyThere, entries: [], createdAt: '', updatedAt: ''},
  added,
  alreadyThere,
  subject,
})

const renderMenu = (props: Parameters<typeof AddToPlaylistMenu>[0]) =>
  render(
    <PlaylistsProvider>
      <AddToPlaylistMenu {...props} />
    </PlaylistsProvider>,
  )

const openMenu = async (label: RegExp) => {
  fireEvent.click(screen.getByRole('button', {name: label}))
  // The provider's list arrives after the first render.
  await screen.findByRole('button', {name: /Late drive/})
}

beforeEach(() => {
  bindings.ListPlaylists.mockResolvedValue(playlists)
})
afterEach(() => {
  cleanup()
  vi.clearAllMocks()
})

describe('collectionAddMessage', () => {
  it('says how many went in and how many were there already', () => {
    expect(collectionAddMessage(result('Mix', 3, 0))).toBe('Added 3 tracks to Mix.')
    expect(collectionAddMessage(result('Mix', 1, 0))).toBe('Added 1 track to Mix.')
    expect(collectionAddMessage(result('Mix', 2, 1))).toBe('Added 2 tracks to Mix (1 already there).')
  })
  it('says a repeated add changed nothing', () => {
    expect(collectionAddMessage(result('Mix', 0, 3))).toBe('All 3 tracks are already in Mix.')
    expect(collectionAddMessage(result('Mix', 0, 1))).toBe('Its track is already in Mix.')
  })
})

describe('AddToPlaylistMenu for an album or artist', () => {
  it('adds an album to an existing playlist and reports the counts', async () => {
    bindings.AddCollectionToPlaylist.mockResolvedValue(result('Late drive', 2, 1))
    renderMenu({collection: album})
    await openMenu(/Add the album Night Drive to a playlist/)
    expect(screen.getByText('Add 3 tracks to a playlist')).toBeTruthy()

    fireEvent.click(screen.getByRole('button', {name: /Late drive/}))
    await waitFor(() => expect(bindings.AddCollectionToPlaylist).toHaveBeenCalledWith('pl1', 'album', 'al1'))
    expect((await screen.findByRole('status')).textContent).toBe(
      'Added 2 tracks to Late drive (1 already there).',
    )
    // The single-track route is not taken.
    expect(bindings.AddToPlaylist).not.toHaveBeenCalled()
    expect(screen.queryByRole('button', {name: /Ambient/})).toBeNull()
  })

  it('reports a duplicate add as nothing new', async () => {
    bindings.AddCollectionToPlaylist.mockResolvedValue(result('Late drive', 0, 3))
    renderMenu({collection: album})
    await openMenu(/Add the album/)
    fireEvent.click(screen.getByRole('button', {name: /Late drive/}))
    expect((await screen.findByRole('status')).textContent).toBe('All 3 tracks are already in Late drive.')
  })

  it('makes a new playlist from an artist in one call', async () => {
    bindings.NewPlaylistFromCollection.mockResolvedValue(result('Everything', 5, 0, 'Cassette Motel'))
    renderMenu({collection: artist})
    await openMenu(/Add every track by Cassette Motel to a playlist/)
    fireEvent.change(screen.getByLabelText('New playlist'), {target: {value: 'Everything'}})
    fireEvent.click(screen.getByRole('button', {name: "Make the playlist with this artist's tracks in it"}))
    await waitFor(() =>
      expect(bindings.NewPlaylistFromCollection).toHaveBeenCalledWith('Everything', 'artist', 'ar1'),
    )
    // Not SavePlaylist then add: a failing add must not leave an empty playlist.
    expect(bindings.SavePlaylist).not.toHaveBeenCalled()
    expect((await screen.findByRole('status')).textContent).toBe('Added 5 tracks to Everything.')
  })

  it('shows the error and keeps the menu open when the add fails', async () => {
    bindings.AddCollectionToPlaylist.mockRejectedValue(new Error('that album is no longer in the library'))
    renderMenu({collection: album})
    await openMenu(/Add the album/)
    fireEvent.click(screen.getByRole('button', {name: /Late drive/}))
    expect((await screen.findByRole('alert')).textContent).toBe('that album is no longer in the library')
    expect(screen.getByRole('button', {name: /Late drive/})).toBeTruthy()
    expect(screen.queryByRole('status')).toBeNull()
  })

  it('cannot be opened for an album with no tracks', () => {
    renderMenu({collection: {...album, trackCount: 0}})
    const button = screen.getByRole('button', {name: /Add the album/}) as HTMLButtonElement
    expect(button.disabled).toBe(true)
    expect(button.title).toBe('There are no tracks here to add yet')
  })

  it('offers only the new-playlist field when there are no playlists', async () => {
    bindings.ListPlaylists.mockResolvedValue([])
    renderMenu({collection: album})
    fireEvent.click(screen.getByRole('button', {name: /Add the album/}))
    await waitFor(() => expect(bindings.ListPlaylists).toHaveBeenCalled())
    expect(screen.getByLabelText('New playlist')).toBeTruthy()
    expect(screen.queryByRole('list')).toBeNull()
  })
})

describe('AddToPlaylistMenu for one track (unchanged)', () => {
  it('adds the track to an existing playlist', async () => {
    bindings.AddToPlaylist.mockResolvedValue(playlists[0])
    renderMenu({trackId: 'trk1'})
    await openMenu(/Add this track to a playlist/)
    fireEvent.click(screen.getByRole('button', {name: /Late drive/}))
    await waitFor(() => expect(bindings.AddToPlaylist).toHaveBeenCalledWith('pl1', 'trk1'))
    expect(bindings.AddCollectionToPlaylist).not.toHaveBeenCalled()
  })

  it('makes a new playlist and puts the song in it', async () => {
    bindings.SavePlaylist.mockResolvedValue({...playlists[1], id: 'plNew', name: 'Fresh'})
    bindings.AddToPlaylist.mockResolvedValue(playlists[1])
    renderMenu({trackId: 'trk1'})
    await openMenu(/Add this track/)
    fireEvent.change(screen.getByLabelText('New playlist'), {target: {value: 'Fresh'}})
    fireEvent.click(screen.getByRole('button', {name: 'Make the playlist with this song in it'}))
    await waitFor(() => expect(bindings.AddToPlaylist).toHaveBeenCalledWith('plNew', 'trk1'))
    expect(bindings.NewPlaylistFromCollection).not.toHaveBeenCalled()
  })
})
