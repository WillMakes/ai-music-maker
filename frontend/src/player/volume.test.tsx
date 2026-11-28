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
import {PlayerBar} from '../components/PlayerBar'
import {Queue} from '../views/Queue'

const track = {
  trackId: 't1',
  fileId: 'f1',
  name: 'Threshold',
  albumId: 'al1',
  albumName: 'Night Drive',
  artistName: 'Cassette Motel',
  artworkUrl: '',
}

function Starter() {
  const player = usePlayer()
  // The error line stands in for Now Playing's, which renders player.error.
  return (
    <>
      <button type="button" onClick={() => void player.play('track', 't1')}>
        start
      </button>
      {player.error && <p>{player.error}</p>}
    </>
  )
}

const renderPlayer = () =>
  render(
    <PlayerProvider>
      <Starter />
      <Queue />
      <PlayerBar onOpenNowPlaying={() => {}} onOpenQueue={() => {}} />
    </PlayerProvider>,
  )

// Every volume slider on screen: the Queue page's, and the bar's once there
// is a queue. They are one control in two places and must always agree.
const sliders = () => screen.getAllByRole('slider', {name: 'Volume'}) as HTMLInputElement[]
const expectLevel = (percent: number) => {
  for (const s of sliders()) expect(s.value).toBe(String(percent))
}
const setLevel = (percent: number) =>
  fireEvent.change(sliders()[0], {target: {value: String(percent)}})

const startPlaying = async () => {
  fireEvent.click(screen.getByRole('button', {name: 'start'}))
  await waitFor(() => expect(bindings.PlayerPlay).toHaveBeenCalled())
  await screen.findByRole('button', {name: 'Pause'})
}

beforeEach(() => {
  bindings.PlayerVolume.mockResolvedValue(1)
  bindings.PlayerSetVolume.mockImplementation(async (v: number) => v)
  bindings.Playlist.mockResolvedValue([track])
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
  vi.clearAllMocks()
})

describe('volume', () => {
  it('restores the saved level on start, before anything plays', async () => {
    bindings.PlayerVolume.mockResolvedValue(0.3)
    renderPlayer()
    await waitFor(() => expectLevel(30))
    expect(screen.getByText('30%')).toBeTruthy()
    // Restoring is a read: it does not write the level back or load a take.
    expect(bindings.PlayerSetVolume).not.toHaveBeenCalled()
    expect(bindings.PlayerLoad).not.toHaveBeenCalled()
  })

  it('can be set while stopped, and the next play keeps it', async () => {
    renderPlayer()
    // Nothing lined up: no bar, but the Queue page still has the control.
    expect(screen.queryByRole('button', {name: 'Previous'})).toBeNull()
    expect(sliders()).toHaveLength(1)
    setLevel(45)
    await waitFor(() => expect(bindings.PlayerSetVolume).toHaveBeenCalledWith(0.45))
    expectLevel(45)

    await startPlaying()
    // The bar's slider shows the same level, and playing did not reset it.
    expect(sliders()).toHaveLength(2)
    expectLevel(45)
    expect(bindings.PlayerSetVolume).toHaveBeenCalledTimes(1)
  })

  it('changes the playing take without pausing it', async () => {
    renderPlayer()
    await startPlaying()
    setLevel(70)
    await waitFor(() => expect(bindings.PlayerSetVolume).toHaveBeenLastCalledWith(0.7))
    expectLevel(70)
    expect(bindings.PlayerPause).not.toHaveBeenCalled()
    expect(screen.getByRole('button', {name: 'Pause'})).toBeTruthy()
  })

  it('can be set while paused, and resuming keeps it', async () => {
    renderPlayer()
    await startPlaying()
    fireEvent.click(screen.getByRole('button', {name: 'Pause'}))
    await screen.findByRole('button', {name: 'Play'})
    setLevel(20)
    await waitFor(() => expect(bindings.PlayerSetVolume).toHaveBeenLastCalledWith(0.2))
    // Setting the level does not resume playback.
    expect(bindings.PlayerPlay).toHaveBeenCalledTimes(1)
    fireEvent.click(screen.getByRole('button', {name: 'Play'}))
    await screen.findByRole('button', {name: 'Pause'})
    expectLevel(20)
    expect(bindings.PlayerSetVolume).toHaveBeenCalledTimes(1)
  })

  it('stays put when the queue is cleared', async () => {
    renderPlayer()
    await startPlaying()
    setLevel(60)
    await waitFor(() => expect(bindings.PlayerSetVolume).toHaveBeenCalledWith(0.6))
    fireEvent.click(screen.getByRole('button', {name: /Clear the queue/}))
    await waitFor(() => expect(bindings.PlayerStop).toHaveBeenCalled())
    expect(sliders()).toHaveLength(1)
    expectLevel(60)
  })

  it('sends only the newest level while a change is still on its way', async () => {
    let answer!: (v: number) => void
    bindings.PlayerSetVolume.mockImplementationOnce(
      (v: number) => new Promise<number>((resolve) => (answer = () => resolve(v))),
    )
    renderPlayer()
    setLevel(10)
    setLevel(20)
    setLevel(30)
    expectLevel(30)
    expect(bindings.PlayerSetVolume).toHaveBeenCalledTimes(1)
    await act(async () => answer(0.1))
    await waitFor(() => expect(bindings.PlayerSetVolume).toHaveBeenCalledTimes(2))
    expect(bindings.PlayerSetVolume).toHaveBeenLastCalledWith(0.3)
    // The first answer (10%) arrived with a newer level waiting, so the
    // slider never jumped back to it.
    expectLevel(30)
  })

  it('follows the level the speaker actually applied', async () => {
    bindings.PlayerSetVolume.mockResolvedValue(0.5)
    renderPlayer()
    setLevel(80)
    await waitFor(() => expectLevel(50))
  })

  it('mutes and unmutes back to the level before', async () => {
    renderPlayer()
    setLevel(40)
    await waitFor(() => expect(bindings.PlayerSetVolume).toHaveBeenCalledWith(0.4))
    fireEvent.click(screen.getByRole('button', {name: 'Mute'}))
    await waitFor(() => expect(bindings.PlayerSetVolume).toHaveBeenLastCalledWith(0))
    expectLevel(0)
    fireEvent.click(screen.getByRole('button', {name: 'Unmute'}))
    await waitFor(() => expect(bindings.PlayerSetVolume).toHaveBeenLastCalledWith(0.4))
    expectLevel(40)
  })

  it('a saved level arriving late does not undo one already chosen', async () => {
    let restore!: (v: number) => void
    bindings.PlayerVolume.mockReturnValue(new Promise<number>((r) => (restore = r)))
    renderPlayer()
    setLevel(25)
    await act(async () => restore(0.9))
    expectLevel(25)
  })

  it('shows an error when the level could not be kept', async () => {
    bindings.PlayerSetVolume.mockRejectedValue(new Error('the library database is not open'))
    renderPlayer()
    await startPlaying()
    setLevel(35)
    await screen.findByText(/database is not open/)
  })
})
