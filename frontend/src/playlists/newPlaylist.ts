import {SavePlaylist} from '../../wailsjs/go/app/App'
import {app} from '../../wailsjs/go/models'

/**
 * Makes an empty playlist and answers its id. It opens straight away under a
 * placeholder name and is renamed in place on its page — the same pencil every
 * record's title has (#79). One function for the rail, Home and the All
 * playlists page, so the three "New playlist" buttons cannot drift apart.
 */
export async function newPlaylist(): Promise<string> {
  const made = await SavePlaylist(app.SavedPlaylist.createFrom({name: 'New playlist', entries: []}))
  return made.id
}
