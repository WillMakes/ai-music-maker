import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest'
import {act, cleanup, fireEvent, render, screen, waitFor} from '@testing-library/react'

const bindings = vi.hoisted(() => ({
  PlayerVolume: vi.fn(),
  PlayerSetVolume: vi.fn(),
  Playlist: vi.fn(),
  ReportNowPlaying: vi.fn(),
  SetMediaKeys: vi.fn(),
  PlayerLoad: vi.fn(),
  PlayerPlay: vi.fn(),
  PlayerPause: vi.fn(),
  PlayerSeek: vi.fn(),
  PlayerStop: vi.fn(),
  PlayerSession: vi.fn(),
  ReportPlayerSession: vi.fn(),
}))
// The backend's events, by name: a test sends "player:media-key" the way the
// app does when a key or an OS media button is pressed.
const events = vi.hoisted(() => new Map<string, Set<(...args: any[]) => void>>())
vi.mock('../../wailsjs/go/app/App', () => bindings)
vi.mock('../../wailsjs/runtime/runtime', () => ({
  EventsOn: (name: string, fn: (...args: any[]) => void) => {
    if (!events.has(name)) events.set(name, new Set())
    events.get(name)!.add(fn)
    return () => events.get(name)!.delete(fn)
  },
}))

import {PlayerProvider, usePlayer} from './PlayerProvider'

const tracks = [
  {trackId: 't1', fileId: 'f1', name: 'One', albumId: 'a', albumName: 'A', artistName: 'X', artworkUrl: ''},
  {trackId: 't2', fileId: 'f2', name: 'Two', albumId: 'a', albumName: 'A', artistName: 'X', artworkUrl: ''},
]

function Probe() {
  const player = usePlayer()
  return (
    <>
      <button type="button" onClick={() => void player.play('album', 'a')}>
        start
      </button>
      <button type="button" onClick={player.clear}>
        clear
      </button>
      <p>playing:{String(player.playing)}</p>
      <p>index:{player.index}</p>
      <p>queue:{player.queue.length}</p>
      {player.error && <p role="alert">{player.error}</p>}
    </>
  )
}

const renderPlayer = () =>
  render(
    <PlayerProvider>
      <Probe />
    </PlayerProvider>,
  )

const key = (k: string) =>
  act(() => {
    for (const fn of events.get('player:media-key') ?? []) fn(k)
  })

const startPlaying = async () => {
  fireEvent.click(screen.getByRole('button', {name: 'start'}))
  await screen.findByText('playing:true')
  bindings.PlayerPlay.mockClear()
}

beforeEach(() => {
  bindings.PlayerVolume.mockResolvedValue(1)
  bindings.PlayerSetVolume.mockImplementation(async (v: number) => v)
  bindings.Playlist.mockResolvedValue(tracks)
  bindings.ReportNowPlaying.mockResolvedValue(undefined)
  bindings.SetMediaKeys.mockResolvedValue(undefined)
  bindings.PlayerLoad.mockResolvedValue({generation: 1, duration: 180})
  bindings.PlayerPlay.mockResolvedValue(undefined)
  bindings.PlayerPause.mockResolvedValue(undefined)
  bindings.PlayerSeek.mockResolvedValue(undefined)
  bindings.PlayerStop.mockResolvedValue(undefined)
  bindings.PlayerSession.mockResolvedValue({queue: [], index: 0, positionSeconds: 0, durationSeconds: 0})
  bindings.ReportPlayerSession.mockResolvedValue(undefined)
})
afterEach(() => {
  cleanup()
  events.clear()
  vi.clearAllMocks()
})

describe('media keys', () => {
  it('are taken when the window opens, with nothing queued, and let go when it closes', async () => {
    const {unmount} = renderPlayer()
    await waitFor(() => expect(bindings.SetMediaKeys).toHaveBeenCalledWith(true))
    expect(bindings.SetMediaKeys).not.toHaveBeenCalledWith(false)

    // Queuing and clearing do not hand them back: the app keeps priority for
    // as long as it is open.
    await startPlaying()
    fireEvent.click(screen.getByRole('button', {name: 'clear'}))
    await screen.findByText('queue:0')
    expect(bindings.SetMediaKeys).not.toHaveBeenCalledWith(false)

    unmount()
    expect(bindings.SetMediaKeys).toHaveBeenLastCalledWith(false)
  })

  it('are asked for again when the window comes back to the front', async () => {
    renderPlayer()
    await waitFor(() => expect(bindings.SetMediaKeys).toHaveBeenCalledTimes(1))
    fireEvent.focus(window)
    expect(bindings.SetMediaKeys).toHaveBeenCalledTimes(2)
    expect(bindings.SetMediaKeys).toHaveBeenLastCalledWith(true)
  })

  it('says when another program holds a key', async () => {
    bindings.SetMediaKeys.mockRejectedValue(new Error('another program holds the Play/Pause media key'))
    renderPlayer()
    expect((await screen.findByRole('alert')).textContent).toMatch(/Play\/Pause/)
  })

  it('do nothing with nothing queued', async () => {
    renderPlayer()
    await waitFor(() => expect(bindings.SetMediaKeys).toHaveBeenCalled())
    await key('playpause')
    await key('play')
    await key('next')
    expect(bindings.PlayerPlay).not.toHaveBeenCalled()
    expect(bindings.PlayerLoad).not.toHaveBeenCalled()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('Play/Pause pauses and resumes the player', async () => {
    renderPlayer()
    await startPlaying()
    await key('playpause')
    await screen.findByText('playing:false')
    expect(bindings.PlayerPause).toHaveBeenCalledTimes(1)
    await key('playpause')
    await screen.findByText('playing:true')
    expect(bindings.PlayerPlay).toHaveBeenCalledTimes(1)
  })

  it("the OS controls' Play and Pause say which they mean", async () => {
    renderPlayer()
    await startPlaying()
    // Play while playing is not a pause.
    await key('play')
    expect(bindings.PlayerPause).not.toHaveBeenCalled()
    expect(screen.getByText('playing:true')).toBeTruthy()

    await key('pause')
    await screen.findByText('playing:false')
    // Pause while paused stays paused.
    await key('pause')
    expect(bindings.PlayerPause).toHaveBeenCalledTimes(1)

    await key('play')
    await screen.findByText('playing:true')
    expect(bindings.PlayerPlay).toHaveBeenCalledTimes(1)
  })

  it('Next and Previous move through the queue, and Stop pauses', async () => {
    renderPlayer()
    await startPlaying()
    await key('next')
    await screen.findByText('index:1')
    await key('previous')
    await screen.findByText('index:0')
    await key('stop')
    await screen.findByText('playing:false')
  })
})
