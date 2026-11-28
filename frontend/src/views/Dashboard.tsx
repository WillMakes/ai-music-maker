import {useCallback, useEffect, useState, type ReactNode} from 'react'
import {Download, FolderInput, ListMusic, ListPlus, Music4, Play, Plus, Sparkles} from 'lucide-react'
import {ListSunoImports} from '../../wailsjs/go/app/App'
import {usePlayer} from '../player/PlayerProvider'
import {useLibrary} from '../library/LibraryProvider'
import {usePlaylists} from '../playlists/PlaylistsProvider'
import {useRecent} from '../library/RecentProvider'
import {newPlaylist} from '../playlists/newPlaylist'
import {AlbumCard, ArtistCard, PlaylistCard} from '../components/LibraryCards'
import {recentArtists, recentPlaylists} from '../lib/recent'
import {useDataChanged} from '../lib/dataChanged'
import {toMessage} from '../lib/errors'
import type {Route} from '../App'

/** How many artists Home leads with before "All artists". */
const HOME_ARTISTS = 4
/** How many records to pick back up. */
const HOME_ALBUMS = 5
/** How many playlists Home shows before "All playlists". */
const HOME_PLAYLISTS = 5

/**
 * Home as a library rather than a launcher.
 *
 * Artists first, because the library is organised by them: each one a card
 * with their records as covers underneath, most recently used first, so the
 * way into an album is through the person who made it (and one click either
 * way). The hero carries the first step of the workflow, "Create an artist",
 * beside playing everything. The Suno import sits directly under the artists,
 * because what it brings in is put on them. Then the records touched last, as
 * covers, for picking work back up; then the playlists, which are the other
 * half of the rail.
 *
 * Real covers wherever the library has them; the lettered tile only where it
 * has none (components/Artwork.tsx). Nothing here makes a picture up.
 */
export function Dashboard({onGo}: {onGo: (route: Route) => void}) {
  const {tree} = useLibrary()
  const {playlists} = usePlaylists()
  const {recent} = useRecent()
  const player = usePlayer()
  const unassigned = useUnassignedImports()
  const [error, setError] = useState('')

  const artists = recentArtists(tree, recent)
  const albumCount = tree.reduce((total, artist) => total + artist.albums.length, 0)
  const shownPlaylists = recentPlaylists(playlists, recent).slice(0, HOME_PLAYLISTS)

  // The records to pick back up: every album, most recently touched first — a
  // way back into work, not a second library.
  const resume = tree
    .flatMap((artist) =>
      artist.albums.map((album) => ({artistId: artist.id, artistName: artist.name, album})),
    )
    .sort((a, b) => (b.album.updatedAt || '').localeCompare(a.album.updatedAt || ''))
    .slice(0, HOME_ALBUMS)

  const makePlaylist = async () => {
    setError('')
    try {
      onGo({view: 'playlist-details', playlistId: await newPlaylist()})
    } catch (err) {
      setError(toMessage(err))
    }
  }

  return (
    <div className="mx-auto flex max-w-5xl flex-col gap-8">
      <header className="flex flex-wrap items-end gap-3">
        <div className="min-w-0 flex-1">
          <h1 className="text-2xl font-semibold">{greeting()}.</h1>
          <p className="mt-1 text-sm text-fg-muted">
            {tree.length === 0
              ? 'Plan the record, make it in Suno, keep what comes back.'
              : [
                  plural(tree.length, 'artist'),
                  plural(albumCount, 'album'),
                  plural(playlists.length, 'playlist'),
                ].join(' · ')}
          </p>
          <p className="mt-1 text-xs text-fg-muted">
            Interview an artist → give them an album → write tracks → make them in Suno →
            bring the files back.
          </p>
        </div>
        <div className="flex flex-wrap gap-2" role="group" aria-label="Home actions">
          {/* The first step of the workflow, so it leads the hero. */}
          <button
            className="sm-button sm-button-primary"
            type="button"
            onClick={() => onGo({view: 'artist-new'})}
          >
            <Sparkles size={15} />
            Create an artist
          </button>
          {/* All the music in the system (#45), oldest artist to newest. */}
          {tree.length > 0 && (
            <>
              <button
                className="sm-button sm-button-quiet"
                type="button"
                onClick={() => void player.play('all', '')}
              >
                <Play size={15} />
                Play everything
              </button>
              {/* Behind what is already playing rather than over it (#60). */}
              <button
                className="sm-button sm-button-quiet"
                type="button"
                onClick={() => void player.enqueue('all', '')}
              >
                <ListPlus size={15} />
                Queue
              </button>
            </>
          )}
        </div>
      </header>

      {tree.length === 0 ? (
        <section className="sm-panel flex flex-col items-center gap-2 p-8 text-center">
          <Music4 size={22} className="text-fg-muted" aria-hidden />
          <p className="font-medium">The library is empty.</p>
          <p className="max-w-md text-sm text-fg-muted">
            Everything starts with an artist: a conversation settles on a name and writes
            the base technical style every record inherits.
          </p>
        </section>
      ) : (
        <Shelf
          title="Artists"
          count={tree.length}
          all={{label: 'All artists', onClick: () => onGo({view: 'artists'})}}
        >
          {/* Top-aligned, so a one-album artist's short card is not stretched
              to its neighbour's height (the empty space it exists to avoid). */}
          <div className="grid items-start gap-4 md:grid-cols-2">
            {artists.slice(0, HOME_ARTISTS).map((artist) => (
              <ArtistCard
                key={artist.id}
                artist={artist}
                onOpenArtist={(artistId) => onGo({view: 'artist-details', artistId})}
                onOpenAlbum={(albumId, artistId) =>
                  onGo({view: 'album-details', albumId, artistId})
                }
              />
            ))}
          </div>
        </Shelf>
      )}

      {/* Right under the artists: imports are put on artists and albums, so the
          way to bring songs in, and the count still waiting, sit beside them. */}
      <SunoImportCard unassigned={unassigned} onGo={onGo} />

      {resume.length > 0 && (
        <Shelf title="Pick up where you left off">
          <div className="grid grid-cols-3 gap-4 sm:grid-cols-4 lg:grid-cols-5">
            {resume.map(({artistId, artistName, album}) => (
              <AlbumCard
                key={album.id}
                album={album}
                artistName={artistName}
                onOpen={() => onGo({view: 'album-details', albumId: album.id, artistId})}
              />
            ))}
          </div>
        </Shelf>
      )}

      <Shelf
        title="Playlists"
        count={playlists.length}
        all={
          playlists.length > 0
            ? {label: 'All playlists', onClick: () => onGo({view: 'playlists'})}
            : undefined
        }
        action={
          <button
            className="sm-button sm-button-quiet"
            type="button"
            onClick={() => void makePlaylist()}
          >
            <Plus size={15} />
            New playlist
          </button>
        }
      >
        {error && <p className="text-sm text-danger">{error}</p>}
        {shownPlaylists.length === 0 ? (
          <div className="sm-panel flex items-center gap-3 p-4">
            <span
              className="flex size-11 shrink-0 items-center justify-center rounded bg-tile text-fg-muted"
              aria-hidden="true"
            >
              <ListMusic size={20} />
            </span>
            <p className="text-sm text-fg-muted">
              No playlists yet. Make one here, or add a track, an album or a whole artist
              from their page.
            </p>
          </div>
        ) : (
          <div className="grid grid-cols-3 gap-4 sm:grid-cols-4 lg:grid-cols-5">
            {shownPlaylists.map((playlist) => (
              <PlaylistCard
                key={playlist.id}
                playlist={playlist}
                onOpen={() => onGo({view: 'playlist-details', playlistId: playlist.id})}
              />
            ))}
          </div>
        )}
      </Shelf>
    </div>
  )
}

/**
 * One section of Home: a heading with its count, a way to the full list, and
 * the cards. A section rather than a panel round the cards, so the covers sit
 * on the page and the headings do the grouping.
 */
function Shelf({
  title,
  count,
  all,
  action,
  children,
}: {
  title: string
  count?: number
  all?: {label: string; onClick: () => void}
  action?: ReactNode
  children: ReactNode
}) {
  return (
    <section className="space-y-3" aria-label={title}>
      <div className="flex items-center gap-3">
        <h2 className="text-base font-semibold">
          {title}
          {count !== undefined && count > 0 && (
            <span className="ml-2 text-sm font-normal text-fg-muted">{count}</span>
          )}
        </h2>
        <span className="flex-1" />
        {action}
        {all && (
          <button
            className="text-sm font-medium text-accent hover:opacity-80"
            type="button"
            onClick={all.onClick}
          >
            {all.label} →
          </button>
        )}
      </div>
      {children}
    </section>
  )
}

const plural = (n: number, one: string) => `${n} ${n === 1 ? one : one + 's'}`

/**
 * The second way in: songs already made in Suno. Beside the workflow rather
 * than inside it, because importing skips the interview and the planning — it
 * starts from the finished song. When imports are waiting for an album, it says
 * how many and goes straight to them.
 */
export function SunoImportCard({unassigned, onGo}: {unassigned: number; onGo: (route: Route) => void}) {
  return (
    <section className="sm-panel flex flex-wrap items-center gap-3 p-3" aria-label="Import from Suno">
      <span
        className="flex size-11 shrink-0 items-center justify-center rounded bg-tile text-fg-muted"
        aria-hidden="true"
      >
        <Download size={20} />
      </span>
      <div className="min-w-0 flex-1">
        <p className="font-medium">Already made songs in Suno?</p>
        <p className="text-sm text-fg-muted">
          {unassigned > 0
            ? `${unassigned} imported ${unassigned === 1 ? 'song is' : 'songs are'} not on an album yet.`
            : 'Import them with their exact prompts and lyrics, then put them on artists and albums.'}
        </p>
      </div>
      {unassigned > 0 && (
        <button
          className="sm-button sm-button-primary shrink-0"
          type="button"
          onClick={() => onGo({view: 'suno-imports', tab: 'imported'})}
        >
          <FolderInput size={15} />
          Review and assign
        </button>
      )}
      <button
        className={'sm-button shrink-0 ' + (unassigned > 0 ? 'sm-button-quiet' : 'sm-button-primary')}
        type="button"
        onClick={() => onGo({view: 'suno-imports'})}
      >
        <Download size={15} />
        Import from Suno
      </button>
    </section>
  )
}

/** How many imported Suno songs are on no album; 0 when that cannot be read. */
function useUnassignedImports(): number {
  const [count, setCount] = useState(0)
  const reload = useCallback(() => {
    ListSunoImports()
      .then((rows) => setCount((rows ?? []).filter((imp) => imp.tracks.length === 0).length))
      .catch(() => setCount(0))
  }, [])
  useEffect(reload, [reload])
  useDataChanged(['suno_imports', 'tracks'], reload)
  return count
}

/** The hour's own greeting, the way the mockup opens. */
function greeting(): string {
  const hour = new Date().getHours()
  if (hour < 5) return 'Up late'
  if (hour < 12) return 'Good morning'
  if (hour < 18) return 'Good afternoon'
  return 'Good evening'
}
