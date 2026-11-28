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
vi.mock('../../wailsjs/go/app/App', () => bindings)
vi.mock('../../wailsjs/runtime/runtime', () => ({EventsOn: () => () => {}}))

import {PlayerProvider, usePlayer} from './PlayerProvider'

const song = (n: number) => ({
  trackId: `t${n}`,
  fileId: `f${n}`,
  name: `Song ${n}`,
  albumId: 'a',
  albumName: 'A',
  artistName: 'X',
  artworkUrl: '',
})
const saved = (over: Record<string, unknown> = {}) => ({
  queue: [song(3), song(1), song(2)],
  index: 1,
  positionSeconds: 42.5,
  durationSeconds: 180,
  repeat: true,
  shuffle: false,
  dropped: 0,
  ...over,
})

function Probe() {
  const player = usePlayer()
  return (
    <>
      <button type="button" onClick={() => void player.play('album', 'other')}>
        start
      </button>
      <button type="button" onClick={player.toggle}>
        toggle
      </button>
      <button type="button" onClick={() => player.seek(90)}>
        seek
      </button>
      <button type="button" onClick={player.clear}>
        clear
      </button>
      <p>queue:{player.queue.map((t) => t.name).join(',')}</p>
      <p>index:{player.index}</p>
      <p>position:{player.position}</p>
      <p>duration:{player.duration}</p>
      <p>playing:{String(player.playing)}</p>
      <p>repeat:{String(player.repeat)}</p>
    </>
  )
}

const renderPlayer = () =>
  render(
    <PlayerProvider>
      <Probe />
    </PlayerProvider>,
  )

const lastReport = () => bindings.ReportPlayerSession.mock.calls.at(-1)?.[0]

beforeEach(() => {
  bindings.PlayerVolume.mockResolvedValue(1)
  bindings.PlayerSetVolume.mockImplementation(async (v: number) => v)
  bindings.Playlist.mockResolvedValue([song(7), song(8)])
  bindings.ReportNowPlaying.mockResolvedValue(undefined)
  bindings.SetMediaKeys.mockResolvedValue(undefined)
  bindings.PlayerLoad.mockResolvedValue({generation: 1, duration: 180})
  bindings.PlayerPlay.mockResolvedValue(undefined)
  bindings.PlayerPause.mockResolvedValue(undefined)
  bindings.PlayerSeek.mockResolvedValue(undefined)
  bindings.PlayerStop.mockResolvedValue(undefined)
  bindings.PlayerSession.mockResolvedValue(saved())
  bindings.ReportPlayerSession.mockResolvedValue(undefined)
})
afterEach(() => {
  cleanup()
  vi.clearAllMocks()
})

describe('the listening session', () => {
  it('comes back as it was left: the queue in order, the song, the place, repeat', async () => {
    renderPlayer()
    await screen.findByText('queue:Song 3,Song 1,Song 2')
    expect(screen.getByText('index:1')).toBeTruthy()
    expect(screen.getByText('position:42.5')).toBeTruthy()
    expect(screen.getByText('duration:180')).toBeTruthy()
    expect(screen.getByText('repeat:true')).toBeTruthy()
    // Cued, not playing, and the take not opened: the app opening makes no
    // sound and does not take the audio device.
    expect(screen.getByText('playing:false')).toBeTruthy()
    expect(bindings.PlayerLoad).not.toHaveBeenCalled()
    expect(bindings.PlayerPlay).not.toHaveBeenCalled()
  })

  it('resumes from exactly the saved place on Play', async () => {
    renderPlayer()
    await screen.findByText('queue:Song 3,Song 1,Song 2')
    fireEvent.click(screen.getByRole('button', {name: 'toggle'}))
    await screen.findByText('playing:true')
    expect(bindings.PlayerLoad).toHaveBeenCalledTimes(1)
    expect(bindings.PlayerLoad).toHaveBeenCalledWith('f1')
    expect(bindings.PlayerSeek).toHaveBeenCalledWith(42.5)
    // Seeked before it played, so not a moment of the song's start is heard.
    expect(bindings.PlayerSeek.mock.invocationCallOrder[0]).toBeLessThan(
      bindings.PlayerPlay.mock.invocationCallOrder[0],
    )
  })

  it('a seek before Play moves where Play starts', async () => {
    renderPlayer()
    await screen.findByText('queue:Song 3,Song 1,Song 2')
    fireEvent.click(screen.getByRole('button', {name: 'seek'}))
    await screen.findByText('position:90')
    expect(bindings.PlayerSeek).not.toHaveBeenCalled()
    await waitFor(() => expect(lastReport()?.positionSeconds).toBe(90))
    fireEvent.click(screen.getByRole('button', {name: 'toggle'}))
    await screen.findByText('playing:true')
    expect(bindings.PlayerSeek).toHaveBeenCalledTimes(1)
    expect(bindings.PlayerSeek).toHaveBeenCalledWith(90)
  })

  it('a place past the end of the take starts it from the top', async () => {
    bindings.PlayerSession.mockResolvedValue(saved({positionSeconds: 500}))
    renderPlayer()
    await screen.findByText('queue:Song 3,Song 1,Song 2')
    fireEvent.click(screen.getByRole('button', {name: 'toggle'}))
    await screen.findByText('playing:true')
    expect(bindings.PlayerSeek).not.toHaveBeenCalled()
    expect(screen.getByText('position:0')).toBeTruthy()
  })

  it('nothing saved: an empty player, and nothing loaded', async () => {
    bindings.PlayerSession.mockResolvedValue({queue: [], index: 0, positionSeconds: 0, durationSeconds: 0})
    renderPlayer()
    await waitFor(() => expect(bindings.ReportPlayerSession).toHaveBeenCalled())
    expect(screen.getByText('queue:')).toBeTruthy()
    expect(bindings.PlayerLoad).not.toHaveBeenCalled()
    expect(lastReport().queue).toEqual([])
  })

  it('reports nothing until the saved session has been read', async () => {
    let answer!: (s: unknown) => void
    bindings.PlayerSession.mockReturnValue(new Promise((r) => (answer = r)))
    renderPlayer()
    // The empty player just mounted must not be reported over the session.
    await act(async () => {})
    expect(bindings.ReportPlayerSession).not.toHaveBeenCalled()
    await act(async () => answer(saved()))
    await screen.findByText('queue:Song 3,Song 1,Song 2')
    await waitFor(() => expect(bindings.ReportPlayerSession).toHaveBeenCalled())
    for (const [r] of bindings.ReportPlayerSession.mock.calls) {
      expect(r.queue.map((e: {trackId: string}) => e.trackId)).toEqual(['t3', 't1', 't2'])
    }
  })

  it('a song pressed before the session arrived is not replaced by it', async () => {
    let answer!: (s: unknown) => void
    bindings.PlayerSession.mockReturnValue(new Promise((r) => (answer = r)))
    renderPlayer()
    fireEvent.click(screen.getByRole('button', {name: 'start'}))
    await screen.findByText('queue:Song 7,Song 8')
    await act(async () => answer(saved()))
    expect(screen.getByText('queue:Song 7,Song 8')).toBeTruthy()
    expect(screen.getByText('repeat:false')).toBeTruthy()
  })

  it('reports the queue, the song and the place as they change, and a cleared queue', async () => {
    bindings.PlayerSession.mockResolvedValue({queue: [], index: 0, positionSeconds: 0, durationSeconds: 0})
    renderPlayer()
    fireEvent.click(screen.getByRole('button', {name: 'start'}))
    await screen.findByText('playing:true')
    await waitFor(() =>
      expect(lastReport()).toMatchObject({
        queue: [
          {trackId: 't7', fileId: 'f7'},
          {trackId: 't8', fileId: 'f8'},
        ],
        index: 0,
        repeat: false,
        shuffle: false,
      }),
    )
    fireEvent.click(screen.getByRole('button', {name: 'clear'}))
    await waitFor(() => expect(lastReport()).toMatchObject({queue: [], positionSeconds: 0}))
  })
})
