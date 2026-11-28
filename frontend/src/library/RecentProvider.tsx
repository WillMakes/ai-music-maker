import {createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode} from 'react'
import {SETTING_KEYS, loadSetting, saveSetting} from '../lib/settings'
import {parseRecent, touchRecent, type RecentItem} from '../lib/recent'

/**
 * The artists and playlists opened lately (see lib/recent.ts). A provider
 * because the rail and Home both order by it, and the shell is what writes it.
 *
 * Kept in the settings table rather than the library's own rows: it is about
 * how this window is used, not about the music, and an agent editing the
 * library over MCP should neither bump it nor have to know it exists.
 */
interface RecentValue {
  recent: RecentItem[]
  touch: (item: RecentItem) => void
}

const RecentContext = createContext<RecentValue>({recent: [], touch: () => {}})

export function RecentProvider({children}: {children: ReactNode}) {
  const [recent, setRecent] = useState<RecentItem[]>([])
  // A touch that lands before the stored list has been read must not write
  // over it with a list of one, so touches wait for the read and are applied
  // on top of it.
  const loaded = useRef(false)
  const pending = useRef<RecentItem[]>([])

  useEffect(() => {
    loadSetting(SETTING_KEYS.recentLibrary).then((raw) => {
      let list = parseRecent(raw)
      for (const item of pending.current) list = touchRecent(list, item)
      const changed = pending.current.length > 0
      pending.current = []
      loaded.current = true
      setRecent(list)
      if (changed) void saveSetting(SETTING_KEYS.recentLibrary, JSON.stringify(list))
    })
  }, [])

  const touch = useCallback((item: RecentItem) => {
    if (!loaded.current) {
      pending.current.push(item)
      return
    }
    setRecent((was) => {
      // Already at the front: nothing to write, which keeps re-renders of an
      // open page from rewriting the setting.
      if (was[0]?.kind === item.kind && was[0]?.id === item.id) return was
      const next = touchRecent(was, item)
      void saveSetting(SETTING_KEYS.recentLibrary, JSON.stringify(next))
      return next
    })
  }, [])

  return <RecentContext.Provider value={{recent, touch}}>{children}</RecentContext.Provider>
}

export const useRecent = () => useContext(RecentContext)
