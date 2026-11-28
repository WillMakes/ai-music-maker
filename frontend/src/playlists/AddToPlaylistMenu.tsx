import {useEffect, useRef, useState} from 'react'
import {Check, ListMusic, Loader2, Plus} from 'lucide-react'
import {
  AddCollectionToPlaylist,
  AddToPlaylist,
  NewPlaylistFromCollection,
  SavePlaylist,
} from '../../wailsjs/go/app/App'
import {app} from '../../wailsjs/go/models'
import {TextField} from '../components/Field'
import {toMessage} from '../lib/errors'
import {collectionAddMessage} from '../lib/playlistAdd'
import {usePlaylists} from './PlaylistsProvider'

/** A whole record or discography to add, from an album's or artist's page. */
export type PlaylistCollection = {
  kind: 'album' | 'artist'
  id: string
  name: string
  /** How many tracks it holds, as the page knows it: none disables the button. */
  trackCount: number
}

/**
 * The button that puts music into a playlist (#107): one track, beside the
 * track's play and queue buttons — where a song is being listened to when the
 * producer decides it belongs somewhere — or a whole album or artist, beside
 * the page's Play and Queue.
 *
 * A menu of the playlists, with a name field at the foot that makes a new one
 * with the music already in it: having to leave the track to make a playlist,
 * and then find the track again to fill it, is the friction that stops a
 * playlist being made at all.
 *
 * An album or artist goes in as every track it has, in playing order; songs
 * already in the playlist stay where they are, and the menu says how many went
 * in and how many were there already.
 */
export function AddToPlaylistMenu({
  trackId,
  collection,
  align = 'left',
}: {
  trackId?: string
  collection?: PlaylistCollection
  /** Which edge the menu hangs from: 'right' for a button at a row's end (#115). */
  align?: 'left' | 'right'
}) {
  const {playlists} = usePlaylists()
  const [open, setOpen] = useState(false)
  const [newName, setNewName] = useState('')
  const [added, setAdded] = useState('')
  const [notice, setNotice] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const rootRef = useRef<HTMLDivElement>(null)

  // Closes on a press anywhere else, the way a menu does.
  useEffect(() => {
    if (!open) return
    const onDown = (event: MouseEvent) => {
      if (!rootRef.current?.contains(event.target as Node)) setOpen(false)
    }
    document.addEventListener('mousedown', onDown)
    return () => document.removeEventListener('mousedown', onDown)
  }, [open])

  const empty = collection !== undefined && collection.trackCount === 0
  const subjectLabel = collection
    ? collection.kind === 'album'
      ? 'this album'
      : "this artist's tracks"
    : 'this song'

  const flash = (name: string) => {
    setAdded(name)
    setTimeout(() => setAdded((shown) => (shown === name ? '' : shown)), 1800)
  }

  const finishCollection = (result: app.PlaylistAddResult) => {
    setNotice(collectionAddMessage(result))
    setOpen(false)
    flash(result.playlist.name)
  }

  const addTo = async (playlistId: string, name: string) => {
    setError('')
    setNotice('')
    setBusy(true)
    try {
      if (collection) {
        finishCollection(await AddCollectionToPlaylist(playlistId, collection.kind, collection.id))
      } else if (trackId) {
        await AddToPlaylist(playlistId, trackId)
        setOpen(false)
        flash(name)
      }
    } catch (err) {
      setError(toMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const create = async () => {
    if (!newName.trim()) return
    setError('')
    setNotice('')
    setBusy(true)
    try {
      if (collection) {
        // One call, so a record with nothing in it leaves no empty playlist.
        finishCollection(await NewPlaylistFromCollection(newName, collection.kind, collection.id))
        setNewName('')
      } else if (trackId) {
        const made = await SavePlaylist(app.SavedPlaylist.createFrom({name: newName, entries: []}))
        setNewName('')
        await AddToPlaylist(made.id, trackId)
        setOpen(false)
        flash(made.name)
      }
    } catch (err) {
      setError(toMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const ariaLabel = collection
    ? `Add ${collection.kind === 'album' ? 'the album' : 'every track by'} ${collection.name} to a playlist`
    : 'Add this track to a playlist'

  return (
    <div ref={rootRef} className="relative">
      <button
        className={'sm-button sm-button-quiet' + (collection ? '' : ' px-2')}
        type="button"
        title={
          empty
            ? 'There are no tracks here to add yet'
            : added
              ? 'Added to ' + added
              : 'Add ' + subjectLabel + ' to a playlist'
        }
        aria-label={ariaLabel}
        aria-expanded={open}
        disabled={empty}
        onClick={() => {
          setError('')
          setNotice('')
          setOpen((shown) => !shown)
        }}
      >
        {added ? <Check size={15} className="text-accent" /> : <ListMusic size={15} />}
        {collection && 'Add to playlist'}
      </button>
      {notice && !open && (
        <p
          role="status"
          className={
            'absolute top-full z-10 mt-1 whitespace-nowrap text-xs text-fg-muted ' +
            (align === 'right' ? 'right-0' : 'left-0')
          }
        >
          {notice}
        </p>
      )}
      {open && (
        <div
          className={
            'sm-panel absolute top-full z-20 mt-1 w-64 space-y-2 p-2 shadow-lg ' +
            (align === 'right' ? 'right-0' : 'left-0')
          }
        >
          <p className="px-1 text-[11px] font-semibold uppercase tracking-wider text-fg-muted">
            {collection
              ? `Add ${collection.trackCount === 1 ? '1 track' : collection.trackCount + ' tracks'} to a playlist`
              : 'Add to a playlist'}
          </p>
          {playlists.length > 0 && (
            <ul className="max-h-56 overflow-y-auto">
              {playlists.map((playlist) => (
                <li key={playlist.id}>
                  <button
                    className="flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-sm hover:bg-surface-hover disabled:opacity-60"
                    type="button"
                    disabled={busy}
                    onClick={() => void addTo(playlist.id, playlist.name)}
                  >
                    <ListMusic size={13} className="shrink-0 text-fg-muted" aria-hidden />
                    <span className="min-w-0 flex-1 truncate">{playlist.name}</span>
                    <span className="text-[10px] text-fg-muted">{playlist.trackCount}</span>
                  </button>
                </li>
              ))}
            </ul>
          )}
          <form
            className="flex items-end gap-2 border-t border-edge pt-2"
            onSubmit={(event) => {
              event.preventDefault()
              void create()
            }}
          >
            <div className="min-w-0 flex-1">
              <TextField
                label="New playlist"
                value={newName}
                placeholder="Late drive"
                onChange={setNewName}
              />
            </div>
            <button
              className="sm-button sm-button-primary px-2"
              type="submit"
              disabled={!newName.trim() || busy}
              title={`Make the playlist with ${subjectLabel} in it`}
              aria-label={`Make the playlist with ${subjectLabel} in it`}
            >
              {busy ? <Loader2 size={15} className="animate-spin" /> : <Plus size={15} />}
            </button>
          </form>
          {error && (
            <p role="alert" className="px-1 text-xs text-danger">
              {error}
            </p>
          )}
        </div>
      )}
    </div>
  )
}
