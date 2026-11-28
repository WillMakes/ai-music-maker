import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react'
import {
  PlayerSession,
  PlayerSetVolume,
  PlayerVolume,
  Playlist,
  ReportNowPlaying,
  ReportPlayerSession,
  SetMediaKeys,
} from '../../wailsjs/go/app/App'
import {app} from '../../wailsjs/go/models'
import {EventsOn} from '../../wailsjs/runtime/runtime'
import {toMessage} from '../lib/errors'
import {NativeAudio} from './nativeAudio'

/**
 * The player (#45): one speaker for the whole app, and a queue.
 *
 * A provider rather than per-view state for the same reason the library tree
 * is one: the bar at the bottom, the Queue page and the Now Playing page are
 * three windows onto the same playback, and three copies of it would be three
 * songs at once. The speaker lives outside React entirely — it must survive
 * every navigation, and no view owns it.
 *
 * The speaker is the app's own process (#125, see nativeAudio.ts), not an
 * <audio> element: the webview's sound comes out of WebView2's processes,
 * which OBS's Application Audio Capture cannot hear. Gone with the element is
 * the Media Session overlay (#45), which only ever appeared while the webview
 * itself was playing; the media keys are the backend's already (#101).
 */

/** What a play button can name (#107 added playlists). */
export type PlayKind = 'track' | 'album' | 'artist' | 'playlist' | 'all'

export type PlayerState = {
  queue: app.PlayerTrack[]
  index: number
  playing: boolean
  position: number
  duration: number
  error: string
  /** Builds a queue on the backend and starts it from the top. */
  play: (kind: PlayKind, id: string, startTrackId?: string) => Promise<void>
  /** Appends to the queue instead of replacing it (#60); starts an idle player. */
  enqueue: (kind: PlayKind, id: string) => Promise<void>
  toggle: () => void
  next: () => void
  previous: () => void
  jumpTo: (index: number) => void
  seek: (seconds: number) => void
  clear: () => void
  /** Loop the queue when it ends (#66); off means play once and stop. */
  repeat: boolean
  toggleRepeat: () => void
  /** Pick the next song at random instead of in order (#66). */
  shuffle: boolean
  toggleShuffle: () => void
  /**
   * The speaker's level, 0 to 1 — the app's own output, never the system's.
   * It is the speaker's, not a song's: set while stopped it is what the next
   * song starts at, and it is kept across restarts.
   */
  volume: number
  setVolume: (level: number) => void
  /** Silence, or back to the level before it. */
  toggleMute: () => void
}

/** A level made safe to send: the backend clamps too, this keeps the slider honest at once. */
export function clampVolume(level: number): number {
  if (!(level > 0)) return 0
  return Math.min(level, 1)
}

const PlayerContext = createContext<PlayerState | null>(null)

export function PlayerProvider({children}: {children: React.ReactNode}) {
  const audioRef = useRef<NativeAudio | null>(null)
  const [queue, setQueue] = useState<app.PlayerTrack[]>([])
  const [index, setIndex] = useState(0)
  const [playing, setPlaying] = useState(false)
  const [position, setPosition] = useState(0)
  const [duration, setDuration] = useState(0)
  const [error, setError] = useState('')
  const [repeat, setRepeat] = useState(false)
  const [shuffle, setShuffle] = useState(false)

  const audio = () => {
    if (!audioRef.current) {
      audioRef.current = new NativeAudio()
    }
    return audioRef.current
  }

  const current = queue[index]

  // The session the app was closed on, restored once on launch: the queue as
  // it was, the song it was on, cued — not playing — at the place it was left.
  // Sound starting by itself when the app opens is not what anybody asked for;
  // Play carries on from exactly there. restoreRef tells the load effect
  // below that this entry is to be cued rather than started.
  const restoreRef = useRef<{fileId: string; position: number; duration: number} | null>(null)
  // Nothing is reported until the saved session has been read: the empty
  // queue of a player just mounted would otherwise be reported first and
  // forget the session it is about to restore.
  const [sessionRead, setSessionRead] = useState(false)
  useEffect(() => {
    let live = true
    PlayerSession()
      .then((s) => {
        // A song pressed while the session was still on its way wins.
        if (!live || queueRef.current.length > 0 || !s?.queue?.length) return
        const at = Math.min(Math.max(s.index, 0), s.queue.length - 1)
        restoreRef.current = {
          fileId: s.queue[at].fileId,
          position: s.positionSeconds,
          duration: s.durationSeconds,
        }
        setQueue(s.queue)
        setIndex(at)
        setRepeat(s.repeat)
        setShuffle(s.shuffle)
      })
      .catch(() => {})
      .finally(() => {
        if (live) setSessionRead(true)
      })
    return () => {
      live = false
    }
  }, [])

  // Load and start whenever the queue entry changes.
  useEffect(() => {
    const el = audio()
    if (!current) {
      el.stop()
      setPlaying(false)
      setPosition(0)
      setDuration(0)
      return
    }
    const restore = restoreRef.current
    restoreRef.current = null
    if (restore?.fileId === current.fileId) {
      el.cue(current.fileId, restore.position, restore.duration)
      return
    }
    void el.load(current.fileId)
    el.play().catch((err) => setError(toMessage(err)))
  }, [current?.fileId])

  // The speaker is the source of truth for time and play state; React only
  // mirrors it.
  useEffect(() => {
    const el = audio()
    const onTime = () => setPosition(el.currentTime)
    const onMeta = () => setDuration(el.duration || 0)
    const onPlay = () => setPlaying(true)
    const onPause = () => setPlaying(false)
    // What happens when a song runs out (#66): in order by default, at
    // random under shuffle, back to the top under repeat, and quiet at the
    // end otherwise. When the answer is "the same song again" — repeat with
    // one entry — the index does not change and the load effect will not
    // re-run, so the restart happens by hand on the element.
    const onEnded = () => {
      const len = queueRef.current.length
      const i = indexRef.current
      let next = i + 1
      if (shuffleRef.current && len > 1) {
        next = Math.floor(Math.random() * (len - 1))
        if (next >= i) next++
      } else if (next >= len) {
        next = repeatRef.current ? 0 : i
      }
      if (next === i) {
        if (repeatRef.current || shuffleRef.current) {
          el.currentTime = 0
          void el.play().catch(() => {})
        }
        return
      }
      setIndex(next)
    }
    const onError = () => setError('This take could not be played.')
    el.addEventListener('timeupdate', onTime)
    el.addEventListener('loadedmetadata', onMeta)
    el.addEventListener('play', onPlay)
    el.addEventListener('pause', onPause)
    el.addEventListener('ended', onEnded)
    el.addEventListener('error', onError)
    return () => {
      el.removeEventListener('timeupdate', onTime)
      el.removeEventListener('loadedmetadata', onMeta)
      el.removeEventListener('play', onPlay)
      el.removeEventListener('pause', onPause)
      el.removeEventListener('ended', onEnded)
      el.removeEventListener('error', onError)
    }
  }, [])

  // 'ended' fires from a listener registered once, so it reads the queue
  // through a ref rather than a stale closure; previous reads the index the
  // same way.
  const queueRef = useRef(queue)
  queueRef.current = queue
  const indexRef = useRef(index)
  indexRef.current = index
  const repeatRef = useRef(repeat)
  repeatRef.current = repeat
  const shuffleRef = useRef(shuffle)
  shuffleRef.current = shuffle

  const play = useCallback(async (kind: PlayKind, id: string, startTrackId?: string) => {
    setError('')
    try {
      const tracks = await Playlist(kind, id)
      if (!tracks?.length) {
        setError('Nothing here has a take to play yet.')
        return
      }
      // A track's own button plays that track alone (#106) — the backend
      // queues just it, so it is entry 0. A song pressed inside a playlist
      // (#107) plays the whole playlist from that song.
      let start = 0
      const startAt = kind === 'track' ? id : startTrackId
      if (startAt) {
        start = tracks.findIndex((t) => t.trackId === startAt)
        if (start < 0) {
          setError('This track has no take to play yet.')
          return
        }
      }
      setQueue(tracks)
      setIndex(start)
    } catch (err) {
      setError(toMessage(err))
    }
  }, [])

  // Add rather than replace (#60): the same backend queue-building as play,
  // appended behind what is already lined up. A track adds just that track,
  // the same as playing it does (#106). An idle player has nothing to add
  // behind, so enqueue starts it.
  const enqueue = useCallback(
    async (kind: PlayKind, id: string) => {
      setError('')
      try {
        let tracks = await Playlist(kind, id)
        if (kind === 'track') {
          tracks = (tracks ?? []).filter((t) => t.trackId === id)
        }
        if (!tracks?.length) {
          setError('Nothing here has a take to play yet.')
          return
        }
        if (queueRef.current.length === 0) {
          setQueue(tracks)
          setIndex(0)
          return
        }
        setQueue((current) => [...current, ...tracks])
      } catch (err) {
        setError(toMessage(err))
      }
    },
    [],
  )

  const toggle = useCallback(() => {
    const el = audio()
    if (el.paused) {
      el.play().catch((err) => setError(toMessage(err)))
    } else {
      el.pause()
    }
  }, [])

  const next = useCallback(
    () => setIndex((i) => Math.min(i + 1, Math.max(queueRef.current.length - 1, 0))),
    [],
  )
  const previous = useCallback(() => {
    // The universal convention: early in a song, previous means the previous
    // song; later, it means the top of this one. On the first song there is
    // no previous one, so early presses restart it too — a button that does
    // nothing at all reads as broken (#55).
    const el = audio()
    if (el.currentTime > 3 || indexRef.current === 0) {
      el.currentTime = 0
      return
    }
    setIndex((i) => Math.max(i - 1, 0))
  }, [])
  const jumpTo = useCallback((i: number) => setIndex(i), [])
  const seek = useCallback((seconds: number) => {
    audio().currentTime = seconds
  }, [])
  const clear = useCallback(() => {
    setQueue([])
    setIndex(0)
  }, [])
  // The volume. The slider moves at once; the speaker follows through one
  // call at a time — a drag fires an input event per pixel, and sending each
  // would queue up dozens of saves behind the producer's hand. While one call
  // is out, only the newest level waits; when it answers, that one goes.
  // The answer is the level the backend applied, and it is shown when no
  // newer one is waiting, so the slider ends on what the speaker plays at.
  const [volume, setVolumeState] = useState(1)
  const volumeTouchedRef = useRef(false)
  const volumeSendingRef = useRef(false)
  const volumePendingRef = useRef<number | null>(null)
  // The level to go back to after a mute; never 0, or unmute would be silent.
  const audibleRef = useRef(1)
  useEffect(() => {
    PlayerVolume()
      .then((v) => {
        // A level the producer already chose beats the saved one arriving late.
        if (volumeTouchedRef.current) return
        const level = clampVolume(v)
        setVolumeState(level)
        if (level > 0) audibleRef.current = level
      })
      .catch(() => {})
  }, [])
  const setVolume = useCallback((level: number) => {
    const v = clampVolume(level)
    volumeTouchedRef.current = true
    setVolumeState(v)
    if (v > 0) audibleRef.current = v
    volumePendingRef.current = v
    if (volumeSendingRef.current) return
    const flush = () => {
      const send = volumePendingRef.current
      volumePendingRef.current = null
      if (send === null) {
        volumeSendingRef.current = false
        return
      }
      volumeSendingRef.current = true
      PlayerSetVolume(send)
        .then(
          (applied) => {
            if (volumePendingRef.current === null) setVolumeState(clampVolume(applied))
          },
          (err) => setError(toMessage(err)),
        )
        .finally(flush)
    }
    flush()
  }, [])
  const volumeRef = useRef(volume)
  volumeRef.current = volume
  const toggleMute = useCallback(
    () => setVolume(volumeRef.current > 0 ? 0 : audibleRef.current),
    [setVolume],
  )

  const toggleRepeat = useCallback(() => setRepeat((on) => !on), [])
  const toggleShuffle = useCallback(() => setShuffle((on) => !on), [])

  // Tell the app what is playing (#111), so its now-playing API can answer
  // for anything outside the window. On change only — a track, play or pause,
  // a length learned, a seek, the queue emptied: the app moves the position on
  // by the time since, so a report every second would buy nothing. Read through
  // a ref so the seek listener, registered once, reports the current state.
  const nowPlayingRef = useRef({current, playing})
  nowPlayingRef.current = {current, playing}
  const reportNowPlaying = useCallback(() => {
    const el = audio()
    const {current: track, playing: on} = nowPlayingRef.current
    // Best effort and nothing to show: a missed report is an overlay a song
    // behind, not something the producer can act on in the window.
    ReportNowPlaying({
      state: track ? (on ? 'playing' : 'paused') : 'stopped',
      trackId: track?.trackId ?? '',
      albumId: track?.albumId ?? '',
      title: track?.name ?? '',
      artistName: track?.artistName ?? '',
      albumName: track?.albumName ?? '',
      positionSeconds: track ? el.currentTime : 0,
      durationSeconds: track && Number.isFinite(el.duration) ? el.duration : 0,
    }).catch(() => {})
  }, [])
  useEffect(reportNowPlaying, [current?.trackId, playing, duration, reportNowPlaying])
  useEffect(() => {
    const el = audio()
    el.addEventListener('seeked', reportNowPlaying)
    return () => el.removeEventListener('seeked', reportNowPlaying)
  }, [reportNowPlaying])

  // Keep the session for the next launch: the queue, the song it is on,
  // shuffle and repeat, and the place — on the same changes as above, since
  // at close the app takes the place from the speaker itself, to the moment.
  const sessionRef = useRef({queue, index, repeat, shuffle, sessionRead})
  sessionRef.current = {queue, index, repeat, shuffle, sessionRead}
  const reportSession = useCallback(() => {
    const s = sessionRef.current
    if (!s.sessionRead) return
    const el = audio()
    const on = s.queue.length > 0
    ReportPlayerSession(
      app.PlayerSessionReport.createFrom({
        queue: s.queue.map((t) => ({trackId: t.trackId, fileId: t.fileId})),
        index: s.index,
        positionSeconds: on ? el.currentTime : 0,
        durationSeconds: on && Number.isFinite(el.duration) ? el.duration : 0,
        repeat: s.repeat,
        shuffle: s.shuffle,
      }),
    ).catch(() => {})
  }, [])
  useEffect(reportSession, [queue, index, repeat, shuffle, playing, duration, sessionRead, reportSession])
  useEffect(() => {
    const el = audio()
    el.addEventListener('seeked', reportSession)
    return () => el.removeEventListener('seeked', reportSession)
  }, [reportSession])

  // The keyboard's media keys (#101) and the OS media controls. WebView2
  // under Wails never passed the keys to the webview, so the backend holds
  // them itself and sends each press back as an event. They are held for as
  // long as the window is open, so the app's player comes before every other
  // one, and asked for again whenever the window comes back to the front — a
  // key another program held when the window opened is picked up once it is
  // let go. With nothing queued a press does nothing.
  useEffect(() => {
    const take = () => {
      SetMediaKeys(true).catch((err) => setError(toMessage(err)))
    }
    take()
    window.addEventListener('focus', take)
    return () => {
      window.removeEventListener('focus', take)
      SetMediaKeys(false).catch(() => {})
    }
  }, [])
  useEffect(
    () =>
      EventsOn('player:media-key', (key: string) => {
        if (queueRef.current.length === 0) return
        const el = audio()
        if (key === 'playpause') toggle()
        // The OS controls say which they mean; a Play while playing is not
        // a pause.
        else if (key === 'play') {
          if (el.paused) toggle()
        } else if (key === 'pause' || key === 'stop') el.pause()
        else if (key === 'next') next()
        else if (key === 'previous') previous()
      }),
    [toggle, next, previous],
  )

  const value = useMemo(
    () => ({
      queue,
      index,
      playing,
      position,
      duration,
      error,
      play,
      enqueue,
      toggle,
      next,
      previous,
      jumpTo,
      seek,
      clear,
      repeat,
      toggleRepeat,
      shuffle,
      toggleShuffle,
      volume,
      setVolume,
      toggleMute,
    }),
    [queue, index, playing, position, duration, error, play, enqueue, toggle, next, previous, jumpTo, seek, clear, repeat, toggleRepeat, shuffle, toggleShuffle, volume, setVolume, toggleMute],
  )

  return <PlayerContext.Provider value={value}>{children}</PlayerContext.Provider>
}

export function usePlayer(): PlayerState {
  const state = useContext(PlayerContext)
  if (!state) throw new Error('usePlayer outside PlayerProvider')
  return state
}
