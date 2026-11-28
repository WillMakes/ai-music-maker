import {useState} from 'react'
import {Music4, Plus, Sparkles} from 'lucide-react'
import {SaveArtist} from '../../wailsjs/go/app/App'
import {app} from '../../wailsjs/go/models'
import {EmptyState} from '../components/EmptyState'
import {PageHeader} from '../components/PageHeader'
import {useArtists} from '../artists/ArtistsProvider'
import {useLibrary} from '../library/LibraryProvider'
import {CoverMosaic, artistCovers} from '../components/Artwork'
import {toMessage} from '../lib/errors'

/**
 * Every artist.
 *
 * Two ways in, and the interview is the recommended one: the app's whole model
 * hangs off an artist's base technical style, and a producer who types a name
 * into a form and presses Save has an artist with no sound. The blank one exists
 * anyway, because somebody importing a project they already have should not be
 * made to describe it to a model first.
 */
export function Artists({
  onOpen,
  onCreate,
}: {
  onOpen: (artistId: string) => void
  /** Opens the Create an artist page — a route of its own since #17. */
  onCreate: () => void
}) {
  const {artists, loading, error} = useArtists()
  const {tree} = useLibrary()
  const [creating, setCreating] = useState(false)
  const [query, setQuery] = useState('')
  const [problem, setProblem] = useState('')

  const createBlank = async () => {
    setCreating(true)
    setProblem('')
    try {
      const artist = await SaveArtist(
        app.Artist.createFrom({name: 'New artist', inspirations: []}),
      )
      onOpen(artist.id)
    } catch (err) {
      setProblem(toMessage(err))
    } finally {
      setCreating(false)
    }
  }

  // Covers come from the library tree, which has each artist's albums; the
  // artists list has the summaries. Joined by id rather than fetched again.
  const coversOf = new Map(tree.map((one) => [one.id, artistCovers(one)]))
  const needle = query.trim().toLowerCase()
  const shown = needle
    ? artists.filter(
        (artist) =>
          artist.name.toLowerCase().includes(needle) ||
          (artist.summary || '').toLowerCase().includes(needle),
      )
    : artists

  return (
    <div className="space-y-5">
      <PageHeader
        title="Artists"
        subtitle="Each artist has a base technical style that every album under them inherits."
        actions={
          <>
            <button
              className="sm-button sm-button-quiet"
              type="button"
              onClick={createBlank}
              disabled={creating}
            >
              <Plus size={15} />
              Blank artist
            </button>
            <button className="sm-button sm-button-primary" type="button" onClick={onCreate}>
              <Sparkles size={15} />
              Create an artist
            </button>
          </>
        }
      />

      {(error || problem) && <p className="text-sm text-danger">{error || problem}</p>}

      {loading ? (
        <p className="text-sm text-fg-muted">Loading…</p>
      ) : artists.length === 0 ? (
        <EmptyState
          icon={Music4}
          title="No artists yet"
          body="Start with a conversation about what the music is. The interview settles on a name and writes the base technical style from your answers."
          action={
            <button className="sm-button sm-button-primary" type="button" onClick={onCreate}>
              <Sparkles size={15} />
              Create an artist
            </button>
          }
        />
      ) : (
        <>
          <input
            className="sm-input w-full max-w-sm px-3 py-1.5 text-sm"
            value={query}
            placeholder="Find an artist…"
            aria-label="Filter artists"
            onChange={(event) => setQuery(event.target.value)}
          />
          {shown.length === 0 && <p className="text-sm text-fg-muted">No artist matches.</p>}
          <ul className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
            {shown.map((artist) => (
              <li key={artist.id}>
                <button
                  className="sm-panel flex w-full items-center gap-3 p-3 text-left hover:border-accent hover:bg-surface-hover"
                  type="button"
                  onClick={() => onOpen(artist.id)}
                >
                  <span className="block size-16 shrink-0 overflow-hidden rounded-md">
                    <CoverMosaic urls={coversOf.get(artist.id) ?? []} name={artist.name} />
                  </span>
                  <span className="flex min-w-0 flex-1 flex-col gap-1">
                    <span className="truncate font-medium">{artist.name}</span>
                    <span className="line-clamp-2 text-sm text-fg-muted">
                      {artist.summary || 'No description yet.'}
                    </span>
                    <span className="text-xs text-fg-muted">
                      {artist.albumCount === 1 ? '1 album' : artist.albumCount + ' albums'}
                      {artist.baseStyle ? '' : ' · no style written yet'}
                    </span>
                  </span>
                </button>
              </li>
            ))}
          </ul>
        </>
      )}

    </div>
  )
}
