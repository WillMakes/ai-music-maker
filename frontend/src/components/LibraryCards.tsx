import {ListMusic} from 'lucide-react'
import {app} from '../../wailsjs/go/models'
import {CoverArt, CoverMosaic, artistCovers} from './Artwork'

const plural = (n: number, one: string, many = one + 's') => `${n} ${n === 1 ? one : many}`

/** How many of an artist's albums the card shows before "+N more". */
const ALBUMS_ON_CARD = 4

/**
 * An artist as Home leads with them: their discography as the picture, the
 * name, and their albums underneath as small covers of their own.
 *
 * The artist is the card and the albums are a row inside it, rather than two
 * separate grids, so the hierarchy is the one the library has — a record
 * belongs to somebody. Two kinds of button side by side rather than nested
 * (a button inside a button is not valid, and a screen reader announces it as
 * one): the top half opens the artist, each album opens itself.
 *
 * An artist with exactly one album gets no row of sub-cards: a single small
 * cover under a cover mosaic made of that same cover is the same picture twice
 * and a strip of empty space. Their album is a line in the card instead,
 * under the name. The artist's name is a stretched button covering the top
 * half, so the album link can sit inside it as a sibling rather than a nested
 * button.
 */
export function ArtistCard({
  artist,
  onOpenArtist,
  onOpenAlbum,
}: {
  artist: app.LibraryArtist
  onOpenArtist: (artistId: string) => void
  onOpenAlbum: (albumId: string, artistId: string) => void
}) {
  const albums = [...artist.albums].sort((a, b) =>
    (b.updatedAt || '').localeCompare(a.updatedAt || ''),
  )
  const tracks = artist.albums.reduce((total, album) => total + album.trackCount, 0)
  const shown = albums.slice(0, ALBUMS_ON_CARD)
  const more = albums.length - shown.length
  const only = albums.length === 1 ? albums[0] : undefined

  return (
    <article
      className="sm-panel flex flex-col overflow-hidden transition-colors hover:border-accent"
      aria-label={artist.name}
      data-albums={only ? 'single' : albums.length === 0 ? 'none' : 'many'}
    >
      <div className="group relative flex items-center gap-4 p-3 hover:bg-surface-hover">
        <span className="block size-24 shrink-0 overflow-hidden rounded-md shadow-sm">
          <CoverMosaic urls={artistCovers(artist)} name={artist.name} />
        </span>
        <div className="min-w-0 flex-1">
          <span className="block text-[11px] font-semibold uppercase tracking-wider text-fg-muted">
            Artist
          </span>
          <button
            className="mt-0.5 block max-w-full truncate text-left text-lg font-semibold leading-tight outline-none group-hover:text-accent after:absolute after:inset-0 focus-visible:after:rounded-t-lg focus-visible:after:ring-2 focus-visible:after:ring-accent"
            type="button"
            onClick={() => onOpenArtist(artist.id)}
            aria-label={`Open ${artist.name}`}
          >
            {artist.name}
          </button>
          <span className="mt-1 block text-xs text-fg-muted">
            {plural(artist.albums.length, 'album')}
            {tracks > 0 && ' · ' + plural(tracks, 'track')}
          </span>
          {only && (
            <button
              className="relative z-10 mt-1.5 block max-w-full truncate text-left text-xs font-medium text-accent hover:opacity-80"
              type="button"
              title={only.name}
              aria-label={`Open album ${only.name}`}
              onClick={() => onOpenAlbum(only.id, artist.id)}
            >
              {only.name} →
            </button>
          )}
        </div>
      </div>

      {!only && (
      <div className="border-t border-edge px-3 pb-3 pt-2.5">
        {shown.length === 0 ? (
          <p className="text-xs text-fg-muted">No albums yet — open the artist to plan one.</p>
        ) : (
          <ul className="grid grid-cols-4 gap-2" aria-label={`Albums by ${artist.name}`}>
            {shown.map((album) => (
              <li key={album.id} className="min-w-0">
                <button
                  className="group/album block w-full text-left"
                  type="button"
                  title={album.name}
                  onClick={() => onOpenAlbum(album.id, artist.id)}
                >
                  <span className="block overflow-hidden rounded ring-accent group-hover/album:ring-2">
                    <CoverArt url={album.artworkUrl} name={album.name} />
                  </span>
                  <span className="mt-1 block truncate text-[11px] font-medium leading-tight">
                    {album.name}
                  </span>
                </button>
              </li>
            ))}
          </ul>
        )}
        {more > 0 && (
          <button
            className="mt-2 text-xs font-medium text-accent hover:opacity-80"
            type="button"
            onClick={() => onOpenArtist(artist.id)}
          >
            +{more} more {more === 1 ? 'album' : 'albums'} →
          </button>
        )}
      </div>
      )}
    </article>
  )
}

/** A record to pick back up: its cover, its name, whose it is, how far along. */
export function AlbumCard({
  album,
  artistName,
  onOpen,
}: {
  album: app.LibraryAlbum
  artistName: string
  onOpen: () => void
}) {
  return (
    <button className="group block w-full min-w-0 text-left" type="button" onClick={onOpen}>
      <span className="block overflow-hidden rounded-md shadow-sm ring-accent transition group-hover:ring-2">
        <CoverArt url={album.artworkUrl} name={album.name} />
      </span>
      <span className="mt-2 block truncate text-sm font-semibold group-hover:text-accent">
        {album.name}
      </span>
      <span className="block truncate text-xs text-fg-muted">
        {artistName} ·{' '}
        {album.trackCount === 0 ? 'no tracks yet' : plural(album.trackCount, 'track')}
      </span>
    </button>
  )
}

/** A playlist: the covers of what is in it, its name and its length. */
export function PlaylistCard({
  playlist,
  onOpen,
}: {
  playlist: app.SavedPlaylist
  onOpen: () => void
}) {
  return (
    <button className="group block w-full min-w-0 text-left" type="button" onClick={onOpen}>
      <span className="block overflow-hidden rounded-md shadow-sm ring-accent transition group-hover:ring-2">
        <CoverMosaic
          urls={playlist.artworkUrls ?? []}
          name={playlist.name}
          fallback={<ListMusic size={28} aria-hidden />}
        />
      </span>
      <span className="mt-2 block truncate text-sm font-semibold group-hover:text-accent">
        {playlist.name}
      </span>
      <span className="block text-xs text-fg-muted">
        {playlist.trackCount === 0 ? 'Empty' : plural(playlist.trackCount, 'track')}
      </span>
    </button>
  )
}
