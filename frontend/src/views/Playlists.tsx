import {useState} from 'react'
import {ListMusic, Plus} from 'lucide-react'
import {EmptyState} from '../components/EmptyState'
import {PageHeader} from '../components/PageHeader'
import {PlaylistCard} from '../components/LibraryCards'
import {usePlaylists} from '../playlists/PlaylistsProvider'
import {newPlaylist} from '../playlists/newPlaylist'
import {toMessage} from '../lib/errors'

/**
 * Every playlist — the "All playlists" the rail and Home point at, now that
 * both show only a handful.
 *
 * In the provider's own order, by name: this is the page a long list is
 * searched on, by eye or by the filter, and alphabetical is what both expect.
 */
export function Playlists({onOpen}: {onOpen: (playlistId: string) => void}) {
  const {playlists} = usePlaylists()
  const [query, setQuery] = useState('')
  const [error, setError] = useState('')

  const needle = query.trim().toLowerCase()
  const shown = needle
    ? playlists.filter((playlist) => playlist.name.toLowerCase().includes(needle))
    : playlists

  const create = async () => {
    setError('')
    try {
      onOpen(await newPlaylist())
    } catch (err) {
      setError(toMessage(err))
    }
  }

  const newButton = (
    <button className="sm-button sm-button-primary" type="button" onClick={() => void create()}>
      <Plus size={15} />
      New playlist
    </button>
  )

  return (
    <div className="space-y-5">
      <PageHeader
        title="Playlists"
        subtitle={
          playlists.length === 0
            ? 'Tracks from anywhere in the library, in the order you put them.'
            : `${playlists.length} playlist${playlists.length === 1 ? '' : 's'}`
        }
        icon={<ListMusic size={26} />}
        actions={newButton}
      />

      {error && <p className="text-sm text-danger">{error}</p>}

      {playlists.length === 0 ? (
        <EmptyState
          icon={ListMusic}
          title="No playlists yet"
          body="Make one here, or add a track, an album or a whole artist to a new playlist from their page."
          action={newButton}
        />
      ) : (
        <>
          <input
            className="sm-input w-full max-w-sm px-3 py-1.5 text-sm"
            value={query}
            placeholder="Find a playlist…"
            aria-label="Filter playlists"
            onChange={(event) => setQuery(event.target.value)}
          />
          {shown.length === 0 ? (
            <p className="text-sm text-fg-muted">No playlist matches.</p>
          ) : (
            <ul className="grid grid-cols-2 gap-4 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5">
              {shown.map((playlist) => (
                <li key={playlist.id}>
                  <PlaylistCard playlist={playlist} onOpen={() => onOpen(playlist.id)} />
                </li>
              ))}
            </ul>
          )}
        </>
      )}
    </div>
  )
}
