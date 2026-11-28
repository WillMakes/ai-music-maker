import {useState, type ReactNode} from 'react'
import {
  ChevronRight,
  Download,
  ListMusic,
  Music4,
  Plus,
  Settings as SettingsIcon,
  Sparkles,
} from 'lucide-react'
import logoMark from '../assets/logo-mark.png'
import type {Route} from '../App'
import {useLibrary} from '../library/LibraryProvider'
import {usePlaylists} from '../playlists/PlaylistsProvider'
import {useRecent} from '../library/RecentProvider'
import {newPlaylist} from '../playlists/newPlaylist'
import {toMessage} from '../lib/errors'
import {RAIL_HANDFUL, recentArtists, recentPlaylists} from '../lib/recent'
import {artistCovers} from './Artwork'
import {SECTION_OF} from './../navigation'

/**
 * The navigation rail as the library itself (#34).
 *
 * The redesign's central move: instead of a Dashboard/Artists pair that opens
 * lists, the rail *is* the list — searchable, always one click from anywhere.
 * The two pages that are not records, Skills and Settings, keep their place at
 * the foot below a rule.
 *
 * Two lists since #107: the artists, and the playlists directly beneath them
 * (#108). An artist is one row that opens the artist's page, which lists their
 * records.
 *
 * A handful of each, not all of them: the ones opened most lately, topped up
 * from the ones changed most lately (lib/recent.ts), with "All artists" and
 * "All playlists" under each for the rest. A rail that lists everything is a
 * wall once the library has grown. Typing in the filter searches the whole
 * library, not the handful — a name that is not on show must still be found.
 *
 * Not collapsible (#64): the rail earned its width by being the library, and
 * a tree squeezed to 56px was a column of truncated mysteries nobody used —
 * the option cost a persistent setting and a foot-row to answer a question no
 * one was asking.
 */
export function Sidebar({
  current,
  onGo,
}: {
  /** The whole route, so the row for the open record is the lit one. */
  current: Route
  onGo: (route: Route) => void
}) {
  const {tree} = useLibrary()
  const {playlists} = usePlaylists()
  const {recent} = useRecent()
  const [query, setQuery] = useState('')
  const [error, setError] = useState('')

  // An album's name still finds its artist, now that the album has no row of
  // its own (#108): typing a record's name should lead to it, not to nothing.
  const needle = query.trim().toLowerCase()
  const shownArtists = needle
    ? tree.filter(
        (artist) =>
          artist.name.toLowerCase().includes(needle) ||
          artist.albums.some((album) => album.name.toLowerCase().includes(needle)),
      )
    : recentArtists(tree, recent).slice(0, RAIL_HANDFUL)
  const shownPlaylists = needle
    ? playlists.filter((playlist) => playlist.name.toLowerCase().includes(needle))
    : recentPlaylists(playlists, recent).slice(0, RAIL_HANDFUL)

  const makePlaylist = async () => {
    setError('')
    try {
      onGo({view: 'playlist-details', playlistId: await newPlaylist()})
    } catch (err) {
      setError(toMessage(err))
    }
  }

  const section = SECTION_OF[current.view]

  return (
    <nav
      className="flex w-60 shrink-0 flex-col border-r border-edge bg-surface"
      aria-label="Library"
    >
      <button
        className="flex items-center gap-2 px-3 py-3 transition-opacity hover:opacity-80"
        type="button"
        title="Home"
        aria-label="Go home"
        onClick={() => onGo({view: 'dashboard'})}
      >
        <img src={logoMark} alt="" className="size-8 shrink-0" aria-hidden="true" />
        <span className="truncate font-semibold">AIMusicMaker</span>
      </button>

      <div className="px-3 pb-2">
        <input
          className="sm-input w-full px-2.5 py-1.5 text-xs"
          value={query}
          placeholder="Find an artist or playlist…"
          aria-label="Filter the library"
          onChange={(event) => setQuery(event.target.value)}
        />
      </div>

      <div className="flex min-h-0 flex-1 flex-col">
        <section className="flex min-h-0 shrink flex-col" aria-label="Artists">
          <SectionHead
            label={needle ? 'Artists' : 'Recent artists'}
            add="Artist"
            addTitle="Create an artist"
            onAdd={() => onGo({view: 'artist-new'})}
          />
          <div className="flex min-h-0 flex-col gap-px overflow-y-auto px-2">
            {shownArtists.length === 0 && (
              <p className="px-2 py-1 text-xs text-fg-muted">
                {needle ? 'No artist matches.' : 'No artists yet.'}
              </p>
            )}
            {shownArtists.map((artist) => (
              <TreeRow
                key={artist.id}
                icon={
                  <Thumb
                    url={artistCovers(artist)[0] ?? ''}
                    fallback={<Music4 size={14} aria-hidden />}
                  />
                }
                label={artist.name}
                badge={String(artist.albums.length)}
                // Lit on one of the artist's records too, matched by the album
                // ids as well as the route's artistId: an album route restored
                // from an old build may not carry the artist (#41), and with
                // no album rows (#108) this is the only row left to say where
                // the producer is.
                active={
                  (current.view === 'artist-details' && current.artistId === artist.id) ||
                  (current.view === 'album-details' &&
                    (current.artistId === artist.id ||
                      artist.albums.some((album) => album.id === current.albumId)))
                }
                onClick={() => onGo({view: 'artist-details', artistId: artist.id})}
              />
            ))}
          </div>
          <AllLink
            label="All artists"
            count={tree.length}
            active={current.view === 'artists'}
            onClick={() => onGo({view: 'artists'})}
          />
        </section>

        <section
          className="flex max-h-[45%] min-h-0 shrink-0 flex-col border-t border-edge pt-1"
          aria-label="Playlists"
        >
          <SectionHead
            label={needle ? 'Playlists' : 'Recent playlists'}
            add="Playlist"
            addTitle="Create a playlist"
            onAdd={() => void makePlaylist()}
          />
          <div className="flex min-h-0 flex-col gap-px overflow-y-auto px-2">
            {error && <p className="px-2 py-1 text-xs text-danger">{error}</p>}
            {shownPlaylists.length === 0 && (
              <p className="px-2 py-1 text-xs text-fg-muted">
                {needle ? 'No playlist matches.' : 'No playlists yet.'}
              </p>
            )}
            {shownPlaylists.map((playlist) => (
              <TreeRow
                key={playlist.id}
                icon={
                  <Thumb
                    url={playlist.artworkUrls?.[0] ?? ''}
                    fallback={<ListMusic size={14} aria-hidden />}
                  />
                }
                label={playlist.name}
                badge={playlist.trackCount > 0 ? String(playlist.trackCount) : ''}
                active={
                  current.view === 'playlist-details' && current.playlistId === playlist.id
                }
                onClick={() => onGo({view: 'playlist-details', playlistId: playlist.id})}
              />
            ))}
          </div>
          <AllLink
            label="All playlists"
            count={playlists.length}
            active={current.view === 'playlists'}
            onClick={() => onGo({view: 'playlists'})}
          />
        </section>
      </div>

      <div className="flex flex-col gap-0.5 border-t border-edge p-2">
        {/* Songs made in Suno rather than here arrive on this page first and
            go onto albums from it, so it is a place of its own, not a panel
            of one album's. */}
        <FootRow
          icon={<Download size={14} aria-hidden />}
          label="Suno imports"
          active={section === 'suno-imports'}
          onClick={() => onGo({view: 'suno-imports'})}
        />
        <FootRow
          icon={<Sparkles size={14} aria-hidden />}
          label="Skills"
          active={section === 'skills'}
          onClick={() => onGo({view: 'skills'})}
        />
        <FootRow
          icon={<SettingsIcon size={14} aria-hidden />}
          label="Settings"
          active={section === 'settings-ai'}
          onClick={() => onGo({view: 'settings-ai'})}
        />
      </div>
    </nav>
  )
}

function SectionHead({
  label,
  add,
  addTitle,
  onAdd,
}: {
  label: string
  add: string
  addTitle: string
  onAdd: () => void
}) {
  return (
    <div className="flex shrink-0 items-center gap-2 px-4 pb-1.5 pt-1">
      <span className="flex-1 text-[11px] font-semibold uppercase tracking-wider text-fg-muted">
        {label}
      </span>
      <button
        className="inline-flex items-center gap-1 rounded px-1 py-0.5 text-[11px] font-semibold text-accent hover:opacity-80"
        type="button"
        title={addTitle}
        onClick={onAdd}
      >
        <Plus size={11} aria-hidden />
        {add}
      </button>
    </div>
  )
}

/** "All artists 42 ›" under a short list: the way to the whole of it. */
function AllLink({
  label,
  count,
  active,
  onClick,
}: {
  label: string
  count: number
  active: boolean
  onClick: () => void
}) {
  return (
    <div className="shrink-0 px-2 pb-2 pt-0.5">
      <button
        className={
          'flex w-full items-center gap-2 rounded px-2 py-1 text-left text-xs font-medium transition-colors ' +
          (active ? 'bg-active text-active-fg' : 'text-accent hover:bg-surface-hover')
        }
        type="button"
        aria-current={active ? 'page' : undefined}
        onClick={onClick}
      >
        <span className="flex-1">{label}</span>
        <span className={'tabular-nums ' + (active ? '' : 'text-fg-muted')}>{count}</span>
        <ChevronRight size={12} aria-hidden />
      </button>
    </div>
  )
}

/** A row's picture: the record's cover at rail size, or its kind's icon. */
function Thumb({url, fallback}: {url: string; fallback: ReactNode}) {
  const [broken, setBroken] = useState(false)
  if (!url || broken) return <>{fallback}</>
  return (
    <img
      className="block size-5 rounded-sm object-cover"
      src={url}
      alt=""
      loading="lazy"
      onError={() => setBroken(true)}
    />
  )
}

function TreeRow({
  icon,
  label,
  badge,
  active,
  onClick,
}: {
  icon: ReactNode
  label: string
  badge: string
  active: boolean
  onClick: () => void
}) {
  return (
    <button
      className={
        'flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-sm transition-colors ' +
        (active
          ? 'bg-active text-active-fg'
          : 'text-fg hover:bg-surface-hover')
      }
      type="button"
      aria-current={active ? 'page' : undefined}
      onClick={onClick}
    >
      <span
        className={
          'flex size-5 shrink-0 items-center justify-center ' +
          (active ? 'text-nav-icon' : 'text-fg-muted')
        }
      >
        {icon}
      </span>
      <span className="min-w-0 flex-1 truncate">{label}</span>
      {badge && (
        <span
          className={
            'rounded-full px-1.5 text-[10px] font-semibold ' +
            (active ? 'text-active-fg' : 'text-fg-muted')
          }
        >
          {badge}
        </span>
      )}
    </button>
  )
}

function FootRow({
  icon,
  label,
  active,
  onClick,
}: {
  icon: ReactNode
  label: string
  active: boolean
  onClick: () => void
}) {
  return (
    <button
      className={
        'flex items-center gap-2 rounded px-2 py-1.5 text-sm transition-colors ' +
        (active ? 'bg-active text-active-fg' : 'text-fg hover:bg-surface-hover')
      }
      type="button"
      title={label}
      aria-current={active ? 'page' : undefined}
      onClick={onClick}
    >
      <span className={active ? 'text-nav-icon' : 'text-fg-muted'}>{icon}</span>
      {label}
    </button>
  )
}
