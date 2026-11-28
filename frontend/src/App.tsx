import {useCallback, useEffect, useRef, useState} from 'react'
import {Sidebar} from './components/Sidebar'
import {StatusBar} from './components/StatusBar'
import {TopBar} from './components/TopBar'
import {OnboardingHelper} from './onboarding/OnboardingHelper'
import {useLibrary} from './library/LibraryProvider'
import {usePlaylists} from './playlists/PlaylistsProvider'
import {useRecent} from './library/RecentProvider'
import {SETTING_KEYS, loadSetting, saveSetting} from './lib/settings'
import {
  RETIRED_ROUTES,
  ROUTE_TITLES,
  SETTINGS_TABS,
  isSettingsView,
  routeTrail,
  type ViewId,
} from './navigation'
import {app} from '../wailsjs/go/models'
import {GetAIServices} from '../wailsjs/go/app/App'
import {AIServiceDetail} from './settings/AIServiceDetail'
import {AlbumDetails} from './views/AlbumDetails'
import {ArtistDetails} from './views/ArtistDetails'
import {Artists} from './views/Artists'
import {Dashboard} from './views/Dashboard'
import {NowPlaying} from './views/NowPlaying'
import {PlayerBar} from './components/PlayerBar'
import {Queue} from './views/Queue'
import {NewArtist} from './views/NewArtist'
import {PlaylistDetails} from './views/PlaylistDetails'
import {Playlists} from './views/Playlists'
import {Settings} from './views/Settings'
import {SkillDetails} from './views/SkillDetails'
import {Skills} from './views/Skills'
import {SunoImports} from './views/SunoImports'

/**
 * A place in the app: the view, plus whatever that view needs to know which
 * record it is showing.
 *
 * Details pages carry an id rather than the record, so a route stays valid while
 * the record behind it is edited — and so the history stack holds no stale
 * copies of data that has since moved.
 */
export interface Route {
  view: ViewId
  artistId?: string
  albumId?: string
  trackId?: string
  playlistId?: string
  skillId?: string
  serviceId?: string
  /** A page's tab, for the pages that have tabs worth linking to. */
  tab?: string
}

const HOME: Route = {view: 'dashboard'}

/** One step of the top bar's trail (#34). No route means "you are here". */
interface Crumb {
  label: string
  route?: Route
}

/**
 * Where the producer is, as the trail the redesign's header draws: Home, then
 * the records by name down to the open one. Names come from the library tree —
 * the same names the rail shows — and a tree that has not loaded yet falls
 * back to the view's title rather than an empty bar.
 */
function buildCrumbs(
  current: Route,
  tree: app.LibraryArtist[],
  playlists: app.SavedPlaylist[],
): Crumb[] {
  const home: Crumb = {label: 'Home', route: HOME}
  const artist = tree.find((one) => one.id === current.artistId)
  const albumOf = (albumId?: string) => {
    for (const one of tree) {
      const album = one.albums.find((a) => a.id === albumId)
      if (album) return {artist: one, album}
    }
    return null
  }

  switch (current.view) {
    case 'dashboard':
      return [{label: 'Home'}]
    case 'artist-details':
      return [home, {label: artist?.name ?? 'Artist'}]
    case 'album-details': {
      const found = albumOf(current.albumId)
      return [
        home,
        found
          ? {label: found.artist.name, route: {view: 'artist-details', artistId: found.artist.id}}
          : {label: 'Artist'},
        {label: found?.album.name ?? 'Album'},
      ]
    }
    case 'playlist-details':
      return [
        home,
        {label: 'Playlists', route: {view: 'playlists'}},
        {label: playlists.find((one) => one.id === current.playlistId)?.name ?? 'Playlist'},
      ]
    case 'skill-details':
      return [home, {label: 'Skills', route: {view: 'skills'}}, {label: 'Skill'}]
    default: {
      // Everything else reads its trail off the titles: "Settings — AI" is
      // already the section and the tab in one string (#20).
      const steps = routeTrail(current.view)
      return [
        home,
        ...steps.map((label, i) =>
          i === steps.length - 1
            ? {label}
            : {label, route: {view: 'settings-ai'} as Route},
        ),
      ]
    }
  }
}

/**
 * The route written down as the last one open, read back — or null when there is
 * none, or what is there names no view this build has.
 *
 * Only the fields a Route carries are kept, and only when they are strings: the
 * setting is this app's own writing, but a build that renamed a field would
 * otherwise restore a route with an id under the wrong name.
 */
function readLastRoute(raw: string | null): Route | null {
  if (!raw) return null
  try {
    const parsed: unknown = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object') return null
    const candidate = parsed as Record<string, unknown>
    // A route written by a build that still had the view lands where its
    // content lives now (#25), not on a blank content region.
    const view =
      typeof candidate.view === 'string'
        ? (RETIRED_ROUTES[candidate.view] ?? candidate.view)
        : candidate.view
    if (typeof view !== 'string' || !(view in ROUTE_TITLES)) return null
    const pick = (key: keyof Route) =>
      typeof candidate[key] === 'string' ? (candidate[key] as string) : undefined
    return {
      view: view as ViewId,
      artistId: pick('artistId'),
      albumId: pick('albumId'),
      trackId: pick('trackId'),
      playlistId: pick('playlistId'),
      skillId: pick('skillId'),
      serviceId: pick('serviceId'),
      tab: pick('tab'),
    }
  } catch {
    return null
  }
}

/**
 * The application shell: navigation rail, top bar, and the routed content
 * region.
 *
 * Routing is a history stack rather than a URL. A desktop window has no address
 * bar to type into and nothing to deep-link from, so the only thing a router
 * would add here is a dependency — but back and forward still have to work,
 * which an array and an index give.
 */
export default function App() {
  // The stack and the position in it are one piece of state, not two. Split
  // across separate useStates, a push has to update both from the same starting
  // point — and the second updater would read the first one's stale closure, so
  // a fast double navigation could land on the wrong entry.
  const [nav, setNav] = useState<{stack: Route[]; index: number}>({
    stack: [HOME],
    index: 0,
  })
  const [onboarding, setOnboarding] = useState(false)

  // The setup guide (#127), decided once at launch. "on" and "off" are the
  // producer's own answer; unset is a fresh install, and a fresh install is one
  // with no AI connected yet. Without that check, everyone already set up would
  // get the guide once on the release that added it. Settled into "off" so
  // Preferences shows the real state from then on.
  useEffect(() => {
    void (async () => {
      const value = await loadSetting(SETTING_KEYS.onboardingHelper)
      if (value === 'on') {
        setOnboarding(true)
        return
      }
      if (value === 'off') return
      try {
        const services = (await GetAIServices()) ?? []
        if (services.some((one) => one.connected)) {
          void saveSetting(SETTING_KEYS.onboardingHelper, 'off')
        } else {
          setOnboarding(true)
        }
      } catch {
        // No backend (a plain browser): nothing to set up against.
      }
    })()
  }, [])

  const current = nav.stack[nav.index]
  const {tree} = useLibrary()
  const {playlists} = usePlaylists()
  const crumbs = buildCrumbs(current, tree, playlists)
  const canBack = nav.index > 0
  const canForward = nav.index < nav.stack.length - 1

  const go = useCallback((route: Route) => {
    setNav(({stack, index}) => {
      // Everything after the current position is dropped, which is what makes
      // this a history stack rather than a list: navigating from the middle of
      // one abandons the forward entries, the same way a browser does.
      const trimmed = stack.slice(0, index + 1)
      return {stack: [...trimmed, route], index: trimmed.length}
    })
  }, [])

  const back = useCallback(
    () => setNav((state) => ({...state, index: Math.max(0, state.index - 1)})),
    [],
  )
  const forward = useCallback(
    () =>
      setNav((state) => ({
        ...state,
        index: Math.min(state.stack.length - 1, state.index + 1),
      })),
    [],
  )

  // The thumb buttons (#59): mouse 4 and 5 are back and forward in every
  // browser and file manager on the machine, so they are here too. mouseup
  // rather than click, because browsers do not deliver click for the
  // auxiliary buttons; the default is suppressed so the webview cannot try a
  // navigation of its own — this app's history is the stack above. back and
  // forward already clamp at the ends, so no can-checks are needed.
  useEffect(() => {
    const onMouseUp = (event: MouseEvent) => {
      if (event.button === 3) {
        event.preventDefault()
        back()
      } else if (event.button === 4) {
        event.preventDefault()
        forward()
      }
    }
    document.addEventListener('mouseup', onMouseUp)
    return () => document.removeEventListener('mouseup', onMouseUp)
  }, [back, forward])

  // Where the app was when it was last closed, put back on opening.
  //
  // Two things gate it. The setting is read once, before anything is written, or
  // the dashboard this shell opens on would overwrite the route being restored.
  // And nothing is restored over a navigation already made: a producer who
  // clicked before the setting arrived has said where they want to be.
  const restored = useRef(false)
  useEffect(() => {
    if (restored.current) return
    loadSetting(SETTING_KEYS.lastRoute).then((raw) => {
      if (restored.current) return
      restored.current = true
      const route = readLastRoute(raw)
      if (!route || route.view === HOME.view) return
      // As a second entry above Home rather than in its place, so Back still has
      // somewhere to go.
      setNav((state) => (state.index === 0 ? {stack: [HOME, route], index: 1} : state))
    })
  }, [])

  useEffect(() => {
    // Only once the restore has run, or the dashboard's first render would be
    // written down as the route to come back to.
    if (!restored.current) return
    void saveSetting(SETTING_KEYS.lastRoute, JSON.stringify(current))
  }, [current])

  // What the rail and Home lead with (lib/recent.ts): every artist or playlist
  // opened, an album counting for its artist. An album route without its
  // artist (restored from an old build) is matched through the tree.
  const {touch} = useRecent()
  useEffect(() => {
    if (current.view === 'playlist-details' && current.playlistId) {
      touch({kind: 'playlist', id: current.playlistId})
      return
    }
    let artistId = current.view === 'artist-details' ? current.artistId : undefined
    if (current.view === 'album-details') {
      artistId =
        current.artistId ??
        tree.find((one) => one.albums.some((album) => album.id === current.albumId))?.id
    }
    if (artistId) touch({kind: 'artist', id: artistId})
  }, [current, tree, touch])

  return (
    <div className="flex h-full flex-col">
    <div className="flex min-h-0 flex-1">
      <Sidebar current={current} onGo={go} />

      <div className="flex min-w-0 flex-1 flex-col">
        <TopBar
          crumbs={crumbs}
          onCrumb={go}
          canBack={canBack}
          canForward={canForward}
          onBack={back}
          onForward={forward}
        />

        <main className="min-h-0 flex-1 overflow-y-auto">
          <div
            // Keyed on the route so the fade replays on every navigation. Without
            // the key React reuses the element and the animation runs once, on
            // the first view the app happens to open.
            key={JSON.stringify(current)}
            className="content-fade-in mx-auto max-w-6xl px-6 py-6"
          >
            {current.view === 'dashboard' && <Dashboard onGo={go} />}

            {current.view === 'queue' && <Queue />}

            {current.view === 'now-playing' && (
              <NowPlaying onOpenQueue={() => go({view: 'queue'})} />
            )}

            {current.view === 'artists' && (
              <Artists
                onOpen={(artistId) => go({view: 'artist-details', artistId})}
                onCreate={() => go({view: 'artist-new'})}
              />
            )}

            {current.view === 'artist-new' && (
              <NewArtist
                onCreated={(artistId) => go({view: 'artist-details', artistId})}
                onCancel={back}
              />
            )}

            {current.view === 'artist-details' && current.artistId && (
              <ArtistDetails
                artistId={current.artistId}
                onOpenAlbum={(albumId) =>
                  go({view: 'album-details', albumId, artistId: current.artistId})
                }
                onDeleted={() => go({view: 'artists'})}
              />
            )}

            {current.view === 'album-details' && current.albumId && (
              <AlbumDetails
                albumId={current.albumId}
                trackId={current.trackId}
                onOpenAlbum={(albumId) =>
                  go({view: 'album-details', albumId, artistId: current.artistId})
                }
                onOpenArtist={(artistId) => go({view: 'artist-details', artistId})}
                onDeleted={(artistId) => go({view: 'artist-details', artistId})}
              />
            )}

            {current.view === 'playlists' && (
              <Playlists onOpen={(playlistId) => go({view: 'playlist-details', playlistId})} />
            )}

            {current.view === 'playlist-details' && current.playlistId && (
              <PlaylistDetails
                playlistId={current.playlistId}
                onOpenAlbum={(albumId, trackId) =>
                  go({view: 'album-details', albumId, trackId})
                }
                onDeleted={() => go(HOME)}
              />
            )}

            {current.view === 'suno-imports' && (
              <SunoImports
                initialTab={current.tab}
                onOpenAlbum={(albumId, artistId) => go({view: 'album-details', albumId, artistId})}
                onOpenArtist={(artistId) => go({view: 'artist-details', artistId})}
              />
            )}

            {current.view === 'skills' && (
              <Skills onOpen={(skillId) => go({view: 'skill-details', skillId})} />
            )}

            {current.view === 'skill-details' && current.skillId && (
              <SkillDetails skillId={current.skillId} onBack={() => go({view: 'skills'})} />
            )}

            {isSettingsView(current.view) && current.view !== 'settings-ai-service' && (
              <Settings
                view={current.view}
                onOpenService={(serviceId) => go({view: 'settings-ai-service', serviceId})}
              />
            )}

            {current.view === 'settings-ai-service' && current.serviceId && (
              <ServiceDetailRoute
                serviceId={current.serviceId}
                onBack={() => go({view: SETTINGS_TABS[0].id})}
              />
            )}
          </div>
        </main>

        {/* Along the bottom of the content, not the window: the rail is its own
            column and already ends in its own collapse control, and a bar
            running under it would have to say something about a rail that has
            nothing to report. */}
        <StatusBar
          onNavigate={(view) => go({view})}
          onOpenAlbum={(albumId, artistId) => go({view: 'album-details', albumId, artistId})}
        />
      </div>

      {onboarding && <OnboardingHelper onClose={() => setOnboarding(false)} />}

    </div>

    {/* Anchored to the bottom of the application (#45), under the sidebar
        and the content alike; renders nothing while the queue is empty. */}
    <PlayerBar
      onOpenNowPlaying={() => go({view: 'now-playing'})}
      onOpenQueue={() => go({view: 'queue'})}
    />
    </div>
  )
}

/**
 * The AI service page, with its way back.
 *
 * Its own small component rather than inline, because it is the one settings
 * route that is not a tab and so needs a Back that the tab strip does not
 * provide.
 */
function ServiceDetailRoute({
  serviceId,
  onBack,
}: {
  serviceId: string
  onBack: () => void
}) {
  return (
    <div className="space-y-4">
      <button className="sm-button sm-button-quiet" type="button" onClick={onBack}>
        Back to AI
      </button>
      <AIServiceDetail serviceId={serviceId} />
    </div>
  )
}
