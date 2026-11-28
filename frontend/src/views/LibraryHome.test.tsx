import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest'
import {cleanup, fireEvent, render, screen, waitFor, within} from '@testing-library/react'
import type {ReactNode} from 'react'

// Home, the rail and the All playlists page, against a mocked library: real
// covers where the library has them, the lettered tile where it has none,
// artists with their albums underneath, a playlists section, and short rail
// lists led by what was opened lately, with the way to the full lists.

const bindings = vi.hoisted(() => ({
  LibraryTree: vi.fn(),
  ListPlaylists: vi.fn(),
  ListSunoImports: vi.fn(),
  GetSetting: vi.fn(),
  SetSetting: vi.fn(),
  SavePlaylist: vi.fn(),
}))
vi.mock('../../wailsjs/go/app/App', () => bindings)
vi.mock('../../wailsjs/runtime/runtime', () => ({EventsOn: () => () => {}}))
vi.mock('../player/PlayerProvider', () => ({
  usePlayer: () => ({play: vi.fn(), enqueue: vi.fn()}),
}))

import {Dashboard} from './Dashboard'
import {Playlists} from './Playlists'
import {Sidebar} from '../components/Sidebar'
import {LibraryProvider} from '../library/LibraryProvider'
import {PlaylistsProvider} from '../playlists/PlaylistsProvider'
import {RecentProvider} from '../library/RecentProvider'

const album = (id: string, name: string, updatedAt: string, artworkUrl = '', trackCount = 3) => ({
  id,
  name,
  trackCount,
  updatedAt,
  artworkUrl,
})

// Seven artists so the rail's handful (five) leaves two off; Cassette Motel
// has covers, Quiet Room has an album with none, Paper Lanterns has no albums.
const tree = [
  {id: 'ar1', name: 'Cassette Motel', albums: [
    album('al1', 'Night Drive', '2026-11-20', 'http://bridge/artwork/night.png'),
    album('al2', 'Overpass', '2026-11-10', 'http://bridge/artwork/over.png'),
  ]},
  {id: 'ar2', name: 'Quiet Room', albums: [album('al3', 'Bare Walls', '2026-11-25')]},
  {id: 'ar3', name: 'Paper Lanterns', albums: []},
  {id: 'ar4', name: 'Delta Nine', albums: [album('al4', 'Signal', '2026-01-04')]},
  {id: 'ar5', name: 'Echo Park', albums: [album('al5', 'Swim', '2026-01-03')]},
  {id: 'ar6', name: 'Fern Hollow', albums: [album('al6', 'Moss', '2026-01-02')]},
  {id: 'ar7', name: 'Glass Harbour', albums: [album('al7', 'Tide Pools', '2026-01-01')]},
]

const playlist = (id: string, name: string, updatedAt: string, artworkUrls: string[] = [], trackCount = 2) => ({
  id,
  name,
  trackCount,
  entries: [],
  artworkUrls,
  createdAt: updatedAt,
  updatedAt,
})
const playlists = [
  playlist('pl1', 'Ambient', '2026-01-01'),
  playlist('pl2', 'Drive mix', '2026-11-01', ['http://bridge/artwork/night.png', 'http://bridge/artwork/over.png']),
  playlist('pl3', 'Focus', '2026-02-01'),
  playlist('pl4', 'Gym', '2026-03-01'),
  playlist('pl5', 'Late', '2026-04-01'),
  playlist('pl6', 'Morning', '2026-05-01'),
  playlist('pl7', 'Zz Sleep', '2026-06-01'),
]

let stored: Record<string, string>

const wrap = (children: ReactNode) => (
  <LibraryProvider>
    <PlaylistsProvider>
      <RecentProvider>{children}</RecentProvider>
    </PlaylistsProvider>
  </LibraryProvider>
)

beforeEach(() => {
  stored = {}
  bindings.LibraryTree.mockResolvedValue(tree)
  bindings.ListPlaylists.mockResolvedValue(playlists)
  bindings.ListSunoImports.mockResolvedValue([])
  bindings.GetSetting.mockImplementation(async (key: string) => stored[key] ?? '')
  bindings.SetSetting.mockImplementation(async (key: string, value: string) => {
    stored[key] = value
  })
  bindings.SavePlaylist.mockResolvedValue({id: 'plNew', name: 'New playlist'})
})
afterEach(() => {
  cleanup()
  vi.clearAllMocks()
})

describe('Home', () => {
  it('leads with artists, their albums underneath with real covers', async () => {
    const onGo = vi.fn()
    render(wrap(<Dashboard onGo={onGo} />))

    const artists = await screen.findByRole('region', {name: 'Artists'})
    const motel = await within(artists).findByRole('article', {name: 'Cassette Motel'})
    // The artist picture is their covers, tiled.
    expect(within(motel).getByRole('img', {name: 'Covers from Cassette Motel'})).toBeTruthy()
    // Their albums are sub-cards inside the artist's card, newest first.
    const albums = within(motel).getByRole('list', {name: 'Albums by Cassette Motel'})
    const names = within(albums).getAllByRole('button').map((b) => b.textContent)
    expect(names).toEqual(['Night Drive', 'Overpass'])
    expect(within(albums).getByRole('img', {name: 'Cover of Night Drive'}).getAttribute('src')).toBe(
      'http://bridge/artwork/night.png',
    )

    fireEvent.click(within(albums).getByRole('button', {name: /Overpass/}))
    expect(onGo).toHaveBeenLastCalledWith({view: 'album-details', albumId: 'al2', artistId: 'ar1'})
    fireEvent.click(within(motel).getByRole('button', {name: 'Open Cassette Motel'}))
    expect(onGo).toHaveBeenLastCalledWith({view: 'artist-details', artistId: 'ar1'})
  })

  it('gives a one-album artist no album sub-cards, with the album still one click away', async () => {
    const onGo = vi.fn()
    render(wrap(<Dashboard onGo={onGo} />))
    const artists = await screen.findByRole('region', {name: 'Artists'})
    const quiet = await within(artists).findByRole('article', {name: 'Quiet Room'})
    expect(quiet.getAttribute('data-albums')).toBe('single')
    // No row of album covers under the card.
    expect(within(quiet).queryByRole('list')).toBeNull()
    expect(within(quiet).queryByRole('img', {name: 'Cover of Bare Walls'})).toBeNull()
    // The album is a link inside the artist card.
    fireEvent.click(within(quiet).getByRole('button', {name: 'Open album Bare Walls'}))
    expect(onGo).toHaveBeenLastCalledWith({view: 'album-details', albumId: 'al3', artistId: 'ar2'})
    fireEvent.click(within(quiet).getByRole('button', {name: 'Open Quiet Room'}))
    expect(onGo).toHaveBeenLastCalledWith({view: 'artist-details', artistId: 'ar2'})

    // Two albums keep their sub-cards and get no single-album link.
    const motel = within(artists).getByRole('article', {name: 'Cassette Motel'})
    expect(motel.getAttribute('data-albums')).toBe('many')
    expect(within(motel).getByRole('list', {name: 'Albums by Cassette Motel'})).toBeTruthy()
    expect(within(motel).queryByRole('button', {name: /^Open album/})).toBeNull()
  })

  it('leads the hero with Create an artist and puts the Suno import right under Artists', async () => {
    const onGo = vi.fn()
    render(wrap(<Dashboard onGo={onGo} />))
    await screen.findByRole('article', {name: 'Cassette Motel'})

    const actions = screen.getByRole('group', {name: 'Home actions'})
    const labels = within(actions).getAllByRole('button').map((b) => b.textContent)
    expect(labels).toEqual(['Create an artist', 'Play everything', 'Queue'])
    fireEvent.click(within(actions).getByRole('button', {name: 'Create an artist'}))
    expect(onGo).toHaveBeenLastCalledWith({view: 'artist-new'})
    // Only the hero has it: the old workflow callout is gone.
    expect(screen.getAllByRole('button', {name: /Create an artist/})).toHaveLength(1)
    expect(screen.queryByText('The workflow.')).toBeNull()

    // Section order on the page.
    const order = Array.from(document.querySelectorAll('section[aria-label]')).map((s) =>
      s.getAttribute('aria-label'),
    )
    expect(order).toEqual(['Artists', 'Import from Suno', 'Pick up where you left off', 'Playlists'])
    // The hero comes before all of them.
    const header = document.querySelector('header')!
    const artists = screen.getByRole('region', {name: 'Artists'})
    expect(header.compareDocumentPosition(artists) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('offers Create an artist in the hero on an empty library too', async () => {
    bindings.LibraryTree.mockResolvedValue([])
    render(wrap(<Dashboard onGo={() => {}} />))
    await screen.findByText('The library is empty.')
    const actions = screen.getByRole('group', {name: 'Home actions'})
    expect(within(actions).getAllByRole('button').map((b) => b.textContent)).toEqual(['Create an artist'])
    expect(screen.getByRole('region', {name: 'Import from Suno'})).toBeTruthy()
  })

  it('uses the lettered tile only where there is no artwork', async () => {
    render(wrap(<Dashboard onGo={() => {}} />))
    const artists = await screen.findByRole('region', {name: 'Artists'})
    const quiet = await within(artists).findByRole('article', {name: 'Quiet Room'})
    expect(within(quiet).getAllByRole('img', {name: /no artwork yet/}).length).toBeGreaterThan(0)
    expect(within(quiet).queryByRole('img', {name: /^Cover of/})).toBeNull()
    // No stock disc tiles anywhere on Home.
    expect(document.querySelector('.lucide-disc-3')).toBeNull()
  })

  it('shows recent work as covers and links to all artists', async () => {
    const onGo = vi.fn()
    render(wrap(<Dashboard onGo={onGo} />))
    const resume = await screen.findByRole('region', {name: 'Pick up where you left off'})
    await waitFor(() => expect(within(resume).getAllByRole('button')).toHaveLength(5))
    // Newest first: Bare Walls (11-25) then Night Drive (11-20).
    expect(within(resume).getAllByRole('button')[0].textContent).toContain('Bare Walls')
    fireEvent.click(screen.getByRole('button', {name: /All artists/}))
    expect(onGo).toHaveBeenLastCalledWith({view: 'artists'})
  })

  it('has a playlists section that opens playlists and the full list', async () => {
    const onGo = vi.fn()
    render(wrap(<Dashboard onGo={onGo} />))
    const section = await screen.findByRole('region', {name: 'Playlists'})
    const drive = await within(section).findByRole('button', {name: /Drive mix/})
    expect(within(drive).getByRole('img', {name: 'Covers from Drive mix'})).toBeTruthy()
    // A playlist with no covers gets the fallback tile.
    expect(within(section).getByRole('button', {name: /Zz Sleep/}).querySelector('[data-artwork="fallback"]')).toBeTruthy()
    // Five on Home, most recently changed first.
    expect(within(section).getAllByRole('button', {name: /tracks?|Empty/})).toHaveLength(5)
    fireEvent.click(drive)
    expect(onGo).toHaveBeenLastCalledWith({view: 'playlist-details', playlistId: 'pl2'})
    fireEvent.click(within(section).getByRole('button', {name: /All playlists/}))
    expect(onGo).toHaveBeenLastCalledWith({view: 'playlists'})
  })
})

describe('the rail', () => {
  const renderRail = (onGo = vi.fn()) =>
    render(wrap(<Sidebar current={{view: 'dashboard'}} onGo={onGo} />))

  it('shows a handful of recent artists and playlists, opened ones first', async () => {
    stored.recent_library = JSON.stringify([
      {kind: 'artist', id: 'ar7'},
      {kind: 'playlist', id: 'pl1'},
    ])
    renderRail()
    const artists = screen.getByRole('region', {name: 'Artists'})
    await within(artists).findByRole('button', {name: /Glass Harbour/})
    const artistRows = within(artists)
      .getAllByRole('button')
      .map((b) => b.textContent ?? '')
      .filter((t) => !/All artists|Artist$/.test(t))
    expect(artistRows).toHaveLength(5)
    // Opened first, then by latest album change.
    expect(artistRows[0]).toContain('Glass Harbour')
    expect(artistRows[1]).toContain('Quiet Room')
    expect(artistRows[2]).toContain('Cassette Motel')
    // Counts are kept on the rows.
    expect(artistRows[2]).toContain('2')

    const pls = screen.getByRole('region', {name: 'Playlists'})
    await within(pls).findByRole('button', {name: /Ambient/})
    const playlistRows = within(pls)
      .getAllByRole('button')
      .map((b) => b.textContent ?? '')
      .filter((t) => !/All playlists|Playlist$/.test(t))
    expect(playlistRows).toHaveLength(5)
    expect(playlistRows[0]).toContain('Ambient')
    expect(playlistRows[1]).toContain('Drive mix')
  })

  it('links to all artists and all playlists, with their counts', async () => {
    const onGo = vi.fn()
    renderRail(onGo)
    const allArtists = await screen.findByRole('button', {name: /All artists\s*7/})
    fireEvent.click(allArtists)
    expect(onGo).toHaveBeenLastCalledWith({view: 'artists'})
    fireEvent.click(await screen.findByRole('button', {name: /All playlists\s*7/}))
    expect(onGo).toHaveBeenLastCalledWith({view: 'playlists'})
  })

  it('searches the whole library, not just the handful', async () => {
    renderRail()
    await screen.findByRole('button', {name: /Cassette Motel/})
    // Fern Hollow and Glass Harbour are off the handful until searched for.
    expect(screen.queryByRole('button', {name: /Glass Harbour/})).toBeNull()
    fireEvent.change(screen.getByLabelText('Filter the library'), {target: {value: 'tide'}})
    expect(screen.getByRole('button', {name: /Glass Harbour/})).toBeTruthy()
    fireEvent.change(screen.getByLabelText('Filter the library'), {target: {value: 'sleep'}})
    expect(screen.getByRole('button', {name: /Zz Sleep/})).toBeTruthy()
    expect(screen.getByText('No artist matches.')).toBeTruthy()
  })

  it('shows a cover thumbnail where the record has one', async () => {
    renderRail()
    const row = await screen.findByRole('button', {name: /Cassette Motel/})
    expect(row.querySelector('img')?.getAttribute('src')).toBe('http://bridge/artwork/night.png')
    // Quiet Room's only album has no cover: the row keeps its kind's icon.
    const bare = screen.getByRole('button', {name: /Quiet Room/})
    expect(bare.querySelector('img')).toBeNull()
  })
})

describe('All playlists', () => {
  it('lists every playlist and filters them', async () => {
    const onOpen = vi.fn()
    render(wrap(<Playlists onOpen={onOpen} />))
    await screen.findByRole('button', {name: /Zz Sleep/})
    expect(screen.getAllByRole('listitem')).toHaveLength(7)
    fireEvent.change(screen.getByLabelText('Filter playlists'), {target: {value: 'mix'}})
    expect(screen.getAllByRole('listitem')).toHaveLength(1)
    fireEvent.click(screen.getByRole('button', {name: /Drive mix/}))
    expect(onOpen).toHaveBeenCalledWith('pl2')
  })

  it('makes a new playlist and opens it', async () => {
    const onOpen = vi.fn()
    render(wrap(<Playlists onOpen={onOpen} />))
    await screen.findByRole('button', {name: /Zz Sleep/})
    fireEvent.click(screen.getByRole('button', {name: /New playlist/}))
    await waitFor(() => expect(onOpen).toHaveBeenCalledWith('plNew'))
  })
})
